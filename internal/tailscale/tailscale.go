package tailscale

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"cloudvault/internal/config"
	"tailscale.com/envknob"
	"tailscale.com/tsnet"
)

// LiveInfo represents the live state of the embedded Tailscale node.
type LiveInfo struct {
	Connected        bool     `json:"connected"`
	IP               string   `json:"ip"`
	MagicDNS         string   `json:"magic_dns"`
	ServeURL         string   `json:"serve_url"`
	ServeActive      bool     `json:"serve_active"`
	AuthURL          string   `json:"auth_url"`
	PeersCount       int      `json:"peers_count"`
	PeersList        []string `json:"peers_list"`
	ActivePeersCount int      `json:"active_peers_count"`
	ActivePeersList  []string `json:"active_peers_list"`
	BackendState     string   `json:"backend_state"`
	LoginName        string   `json:"login_name"`
	Tailnet          string   `json:"tailnet"`
	// RatesReady is false until two successful UserMetrics samples exist.
	RatesReady bool    `json:"rates_ready"`
	RxRate     float64 `json:"rx_rate"` // inbound bytes per second from peers
	TxRate     float64 `json:"tx_rate"` // outbound bytes per second to peers
}

const (
	StateRunning          = "Running"
	StateNeedsLogin       = "NeedsLogin"
	StateNeedsMachineAuth = "NeedsMachineAuth"
	StateStarting         = "Starting"
	StateStopped          = "Stopped"

	DefaultHostnamePrefix = "cloudvault"
)

var (
	forceLoginEnvMu sync.Mutex
	ErrNoLoginURL   = errors.New("no login link offered by Tailscale")
)

type LogFunc func(format string, args ...any)

type Manager struct {
	mu           sync.RWMutex
	server       *tsnet.Server
	listenerTLS  net.Listener
	listenerHTTP net.Listener
	status       LiveInfo
	authURL      string
	running      bool
	stateDir     string
	cancel       context.CancelFunc
	forceLogin   bool
	keyLogin     bool
	started      chan struct{}
	handler      http.Handler
	cfg          *config.Config

	trafficAt                    time.Time
	trafficIn, trafficOut        uint64
	trafficRxRate, trafficTxRate float64
	trafficReady                 bool

	login loginController

	logInfo  LogFunc
	logWarn  LogFunc
	logError func(err error, format string, args ...any)
	logDebug LogFunc
}

type ManagerOptions struct {
	StateDir string
	LogInfo  LogFunc
	LogWarn  LogFunc
	LogError func(err error, format string, args ...any)
	LogDebug LogFunc
}

// DefaultStateDir is where the embedded node keeps its login and keys for
// the user running CloudVault (honors $XDG_CONFIG_HOME, fallback ~/.config).
func DefaultStateDir() string {
	if cfgDir := config.ConfigDir(); cfgDir != "" {
		return filepath.Join(cfgDir, "cloudvault-tsnet")
	}
	return filepath.Join(config.GetUserHome(), ".config", "cloudvault-tsnet")
}

func NewManager(opts ManagerOptions) *Manager {
	stateDir := opts.StateDir
	if stateDir == "" {
		stateDir = DefaultStateDir()
	}
	return &Manager{
		stateDir: stateDir,
		logInfo:  opts.LogInfo,
		logWarn:  opts.LogWarn,
		logError: opts.LogError,
		logDebug: opts.LogDebug,
		status: LiveInfo{
			IP:              "Disabled",
			MagicDNS:        "Not enabled",
			BackendState:    StateStopped,
			PeersList:       []string{},
			ActivePeersList: []string{},
		},
	}
}

func (m *Manager) IsRunning() bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.running
}

func (m *Manager) Status() LiveInfo {
	if m == nil {
		return LiveInfo{
			IP:           "Disabled",
			MagicDNS:     "Not enabled",
			BackendState: StateStopped,
			PeersList:    []string{},
		}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status
}

func (m *Manager) Start(handler http.Handler, cfg *config.Config, forceLogin bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.running {
		return nil
	}

	if err := os.MkdirAll(m.stateDir, 0700); err != nil {
		return fmt.Errorf("failed to create tailscale state directory: %w", err)
	}

	hostname, err := config.NormalizeHostname(cfg.TailscaleHostname)
	if err != nil {
		hostname = DefaultHostnamePrefix
	}

	_, stateErr := os.Stat(filepath.Join(m.stateDir, "tailscaled.state"))
	keyLogin := cfg.TailscaleAuthKey != "" && !forceLogin && os.IsNotExist(stateErr)

	ctx, cancel := context.WithCancel(context.Background())
	m.handler = handler
	m.cfg = cfg
	m.cancel = cancel
	m.forceLogin = forceLogin
	m.keyLogin = keyLogin
	m.started = make(chan struct{})
	m.status = LiveInfo{
		IP:              "Connecting...",
		MagicDNS:        hostname,
		BackendState:    StateStarting,
		PeersList:       []string{},
		ActivePeersList: []string{},
	}

	s := &tsnet.Server{
		Dir:       m.stateDir,
		Hostname:  hostname,
		AuthKey:   cfg.TailscaleAuthKey,
		Ephemeral: false,
		Logf: func(format string, args ...any) {
			if m.logDebug != nil {
				m.logDebug(format, args...)
			}
		},
		UserLogf: func(format string, args ...any) {
			msg := fmt.Sprintf(format, args...)
			if m.logInfo != nil {
				m.logInfo("%s", msg)
			}
			if !strings.Contains(msg, "https://login.tailscale.com/") {
				return
			}
			for _, f := range strings.Fields(msg) {
				if strings.HasPrefix(f, "https://login.tailscale.com/") {
					m.mu.Lock()
					if m.status.BackendState != StateRunning {
						m.authURL = f
						m.status.AuthURL = f
					}
					m.mu.Unlock()
					break
				}
			}
		},
	}

	m.server = s
	m.running = true

	go m.run(ctx)
	return nil
}

func (m *Manager) run(ctx context.Context) {
	if m.logInfo != nil {
		m.logInfo("Starting embedded Tailscale node (Hostname: '%s', StateDir: '%s', ForceLogin: %v)", m.server.Hostname, m.stateDir, m.forceLogin)
	}

	var err error
	if m.forceLogin {
		forceLoginEnvMu.Lock()
		envknob.Setenv("TSNET_FORCE_LOGIN", "1")
		err = m.server.Start()
		envknob.Setenv("TSNET_FORCE_LOGIN", "")
		forceLoginEnvMu.Unlock()
	} else {
		err = m.server.Start()
	}

	if err != nil {
		if m.logError != nil {
			m.logError(err, "Failed to start tsnet server")
		}
		m.mu.Lock()
		m.status.IP = "Error starting"
		m.status.Connected = false
		m.status.BackendState = StateStopped
		m.mu.Unlock()
		return
	}
	close(m.started)

	go m.monitorStatus(ctx)

	if m.cfg.TailscaleHTTPS {
		go m.listenTLS(ctx)
		go m.listenHTTPRedirect(ctx)
	} else {
		go m.listenHTTP(ctx)
	}
}

func (m *Manager) listenTLS(ctx context.Context) {
	lnTLS, err := m.server.ListenTLS("tcp", ":443")
	if err != nil {
		if m.logError != nil {
			m.logError(err, "Failed to bind Tailscale TLS listener on :443")
		}
		go m.listenHTTP(ctx)
		return
	}
	lnTLS = NewKeepAliveListener(lnTLS, 15*time.Second)

	m.mu.Lock()
	m.listenerTLS = lnTLS
	m.mu.Unlock()

	if m.logInfo != nil {
		m.logInfo("Tailscale TLS listener active on :443 with auto-managed certificates")
	}
	if err := http.Serve(lnTLS, m.handler); err != nil && m.IsRunning() {
		if m.logWarn != nil {
			m.logWarn("Tailscale TLS listener exited: %v", err)
		}
	}
}

func (m *Manager) listenHTTPRedirect(ctx context.Context) {
	lnHTTP, err := m.server.Listen("tcp", ":80")
	if err != nil {
		if m.logWarn != nil {
			m.logWarn("Could not bind HTTP redirect listener on :80: %v", err)
		}
		return
	}
	lnHTTP = NewKeepAliveListener(lnHTTP, 15*time.Second)

	m.mu.Lock()
	m.listenerHTTP = lnHTTP
	m.mu.Unlock()

	redirectHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if strings.Contains(host, ":") {
			h, _, err := net.SplitHostPort(host)
			if err == nil {
				host = h
			}
		}
		target := "https://" + host + r.URL.RequestURI()
		http.Redirect(w, r, target, http.StatusMovedPermanently)
	})

	_ = http.Serve(lnHTTP, redirectHandler)
}

func (m *Manager) listenHTTP(ctx context.Context) {
	lnHTTP, err := m.server.Listen("tcp", ":80")
	if err != nil {
		if m.logError != nil {
			m.logError(err, "Failed to bind Tailscale HTTP listener on :80")
		}
		return
	}
	lnHTTP = NewKeepAliveListener(lnHTTP, 15*time.Second)

	m.mu.Lock()
	m.listenerHTTP = lnHTTP
	m.mu.Unlock()

	if m.logInfo != nil {
		m.logInfo("Tailscale HTTP listener active on :80")
	}
	if err := http.Serve(lnHTTP, m.handler); err != nil && m.IsRunning() {
		if m.logWarn != nil {
			m.logWarn("Tailscale HTTP listener exited: %v", err)
		}
	}
}

func (m *Manager) monitorStatus(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	announced := false

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			lc, err := m.server.LocalClient()
			if err != nil {
				continue
			}

			st, err := lc.Status(ctx)
			if err != nil {
				continue
			}
			metrics, metricsErr := lc.UserMetrics(ctx)

			var activeList, onlineList []string
			if st.Peer != nil {
				for _, p := range st.Peer {
					if p == nil {
						continue
					}
					name := p.HostName
					if name == "" || name == "localhost" {
						dns := strings.TrimSuffix(p.DNSName, ".")
						parts := strings.Split(dns, ".")
						if len(parts) > 0 && parts[0] != "" {
							name = parts[0]
						}
					}
					if name == "" {
						name = "unknown"
					}
					if p.Active {
						activeList = append(activeList, name)
					}
					if p.Online {
						onlineList = append(onlineList, name)
					}
				}
				sort.Strings(activeList)
				sort.Strings(onlineList)
			}

			m.mu.Lock()
			m.status.ActivePeersCount = len(activeList)
			m.status.ActivePeersList = activeList
			m.status.PeersCount = len(onlineList)
			m.status.PeersList = onlineList
			m.status.BackendState = st.BackendState
			m.status.Connected = st.BackendState == StateRunning
			if len(st.TailscaleIPs) > 0 {
				m.status.IP = st.TailscaleIPs[0].String()
			}
			if st.Self != nil && st.Self.DNSName != "" {
				m.status.MagicDNS = strings.TrimSuffix(st.Self.DNSName, ".")
			}
			if st.Self != nil {
				if u, ok := st.User[st.Self.UserID]; ok {
					m.status.LoginName = u.LoginName
				}
			}
			if st.CurrentTailnet != nil {
				m.status.Tailnet = st.CurrentTailnet.Name
			}
			if len(st.CertDomains) > 0 && st.CertDomains[0] != "" {
				m.status.ServeURL = "https://" + st.CertDomains[0]
			} else if m.status.MagicDNS != "" {
				if m.cfg.TailscaleHTTPS {
					m.status.ServeURL = "https://" + m.status.MagicDNS
				} else {
					m.status.ServeURL = "http://" + m.status.MagicDNS
				}
			}
			if m.status.Connected {
				m.status.AuthURL = ""
				m.authURL = ""
			} else if st.AuthURL != "" {
				m.status.AuthURL = st.AuthURL
				m.authURL = st.AuthURL
			}
			m.status.ServeActive = m.status.Connected && m.status.ServeURL != ""

			if metricsErr == nil {
				m.sampleTraffic(metrics)
			}
			m.status.RatesReady = m.trafficReady
			m.status.RxRate = m.trafficRxRate
			m.status.TxRate = m.trafficTxRate

			if m.status.Connected && !announced && m.status.ServeURL != "" {
				announced = true
				if m.logInfo != nil {
					m.logInfo("★ CloudVault is ONLINE on Tailscale! Address: %s (IP: %s)", m.status.ServeURL, m.status.IP)
				}
			}
			m.mu.Unlock()
		}
	}
}

// sampleTraffic updates peer traffic rates from a UserMetrics Prometheus dump.
// Caller must hold m.mu.
func (m *Manager) sampleTraffic(metrics []byte) {
	in, out, ok := parseUserMetricBytes(string(metrics))
	if !ok {
		return
	}
	now := time.Now()
	if !m.trafficAt.IsZero() {
		if dur := now.Sub(m.trafficAt).Seconds(); dur > 0 {
			if in >= m.trafficIn {
				m.trafficRxRate = float64(in-m.trafficIn) / dur
			}
			if out >= m.trafficOut {
				m.trafficTxRate = float64(out-m.trafficOut) / dur
			}
		}
		m.trafficReady = true
	}
	m.trafficIn, m.trafficOut, m.trafficAt = in, out, now
}

func (m *Manager) Stop() {
	m.mu.Lock()
	m.running = false
	if m.cancel != nil {
		m.cancel()
	}
	if m.listenerTLS != nil {
		_ = m.listenerTLS.Close()
	}
	if m.listenerHTTP != nil {
		_ = m.listenerHTTP.Close()
	}
	s := m.server
	m.trafficAt = time.Time{}
	m.trafficIn, m.trafficOut = 0, 0
	m.trafficRxRate, m.trafficTxRate = 0, 0
	m.trafficReady = false
	m.status.RatesReady = false
	m.status.RxRate, m.status.TxRate = 0, 0
	m.mu.Unlock()

	if s != nil {
		_ = s.Close()
	}
}

func (m *Manager) Restart(handler http.Handler, cfg *config.Config) error {
	m.Stop()
	return m.Start(handler, cfg, false)
}

func (m *Manager) ResetState() error {
	m.Stop()
	return os.RemoveAll(m.stateDir)
}

func (m *Manager) LoginStatus() (string, string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status.BackendState, m.authURL
}

func (m *Manager) StartLoginInteractive(ctx context.Context) error {
	m.mu.RLock()
	srv := m.server
	started := m.started
	m.mu.RUnlock()

	if srv == nil {
		return errors.New("the Tailscale node is not running")
	}
	if started != nil {
		select {
		case <-started:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	lc, err := srv.LocalClient()
	if err != nil {
		return err
	}
	return lc.StartLoginInteractive(ctx)
}

func (m *Manager) RestartForceLogin() error {
	m.mu.RLock()
	h := m.handler
	cfg := m.cfg
	m.mu.RUnlock()

	m.Stop()
	if cfg == nil {
		return errors.New("missing configuration")
	}
	cfgCopy := *cfg
	return m.Start(h, &cfgCopy, true)
}

type LoginNode interface {
	LoginStatus() (string, string)
	StartLoginInteractive(ctx context.Context) error
	RestartForceLogin() error
}

type LoginTimings struct {
	CallTimeout time.Duration
	URLWait     time.Duration
	ForcedWait  time.Duration
	Poll        time.Duration
}

var DefaultLoginTimings = LoginTimings{
	CallTimeout: 5 * time.Second,
	URLWait:     6 * time.Second,
	ForcedWait:  15 * time.Second,
	Poll:        500 * time.Millisecond,
}

func RunLoginFlow(ctx context.Context, node LoginNode, t LoginTimings, onRunning func() error) error {
	callCtx, cancel := context.WithTimeout(ctx, t.CallTimeout)
	_ = node.StartLoginInteractive(callCtx)
	cancel()

	urlDeadline := time.Now().Add(t.URLWait)
	forced, haveURL := false, false
	for {
		state, u := node.LoginStatus()
		if state == StateRunning {
			return onRunning()
		}
		if u != "" || state == StateNeedsMachineAuth {
			haveURL = true
		}
		if !haveURL && time.Now().After(urlDeadline) {
			if forced {
				return ErrNoLoginURL
			}
			forced = true
			if err := node.RestartForceLogin(); err != nil {
				return fmt.Errorf("could not restart Tailscale for a new login: %w", err)
			}
			urlDeadline = time.Now().Add(t.ForcedWait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(t.Poll):
		}
	}
}
