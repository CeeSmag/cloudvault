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
	"tailscale.com/ipn/ipnstate"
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
	mu          sync.RWMutex
	server      *tsnet.Server
	listeners   []net.Listener
	status      LiveInfo
	authURL     string
	running     bool
	stateDir    string
	controlURL  string // "" is Tailscale's own; tests have none
	cancel      context.CancelFunc
	forceLogin  bool
	started     chan struct{} // closed once the server has started, or could not
	startedOnce sync.Once
	handler     http.Handler
	cfg         *config.Config
	wg          sync.WaitGroup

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
		status:   stopped(),
	}
}

// stopped is what there is to say of a node that does not run.
func stopped() LiveInfo {
	return LiveInfo{IP: "Disabled", MagicDNS: "Not enabled", BackendState: StateStopped, PeersList: []string{}, ActivePeersList: []string{}}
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
		return stopped()
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status
}

func (m *Manager) Start(handler http.Handler, cfg *config.Config, forceLogin bool) error {
	if m == nil {
		return errors.New("tailscale manager is not configured")
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.running {
		return nil
	}

	if err := os.MkdirAll(m.stateDir, 0o700); err != nil {
		return fmt.Errorf("failed to create tailscale state directory: %w", err)
	}
	_ = os.Chmod(m.stateDir, 0o700) // best effort: tighten permissions on pre-existing stateDir

	hostname, err := config.NormalizeHostname(cfg.TailscaleHostname)
	if err != nil {
		hostname = DefaultHostnamePrefix
	}

	cfgCopy := *cfg
	ctx, cancel := context.WithCancel(context.Background())
	m.handler = handler
	m.cfg = &cfgCopy
	m.cancel = cancel
	m.forceLogin = forceLogin
	m.started = make(chan struct{})
	m.startedOnce = sync.Once{}
	m.status = LiveInfo{
		IP:              "Connecting...",
		MagicDNS:        hostname,
		BackendState:    StateStarting,
		PeersList:       []string{},
		ActivePeersList: []string{},
	}

	s := &tsnet.Server{
		Dir:        m.stateDir,
		ControlURL: m.controlURL,
		Hostname:   hostname,
		AuthKey:    cfg.TailscaleAuthKey,
		Ephemeral:  false,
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

	m.wg.Add(1)
	go m.run(ctx, s, handler, &cfgCopy, forceLogin, m.started)
	return nil
}

func (m *Manager) closeStarted(ch chan struct{}) {
	m.startedOnce.Do(func() {
		if ch != nil {
			close(ch)
		}
	})
}

func (m *Manager) run(ctx context.Context, srv *tsnet.Server, handler http.Handler, cfg *config.Config, forceLogin bool, started chan struct{}) {
	defer m.wg.Done()
	if m.logInfo != nil {
		m.logInfo("Starting embedded Tailscale node (Hostname: '%s', StateDir: '%s', ForceLogin: %v)", srv.Hostname, m.stateDir, forceLogin)
	}

	var err error
	if forceLogin {
		forceLoginEnvMu.Lock()
		envknob.Setenv("TSNET_FORCE_LOGIN", "1")
		err = srv.Start()
		envknob.Setenv("TSNET_FORCE_LOGIN", "")
		forceLoginEnvMu.Unlock()
	} else {
		err = srv.Start()
	}

	if err != nil {
		if m.logError != nil {
			m.logError(err, "Failed to start tsnet server")
		}
		m.mu.Lock()
		m.running = false
		m.status.IP = "Error starting"
		m.status.Connected = false
		m.status.BackendState = StateStopped
		m.mu.Unlock()
		m.closeStarted(started)
		return
	}
	m.closeStarted(started)

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.monitorStatus(ctx, srv)
	}()

	if cfg.TailscaleHTTPS {
		m.wg.Add(2)
		go m.listenTLS(ctx, srv, handler)
		go m.listenHTTPRedirect(ctx, srv)
	} else {
		m.wg.Add(1)
		go m.listenHTTP(ctx, srv, handler)
	}
}

func newTSHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

func (m *Manager) listenTLS(ctx context.Context, srv *tsnet.Server, handler http.Handler) {
	defer m.wg.Done()
	var lnTLS net.Listener
	_, err := srv.Up(ctx) // ListenTLS waits for the login too, but a Stop does not end that
	if err == nil {
		lnTLS, err = srv.ListenTLS("tcp", ":443")
	}
	if err != nil {
		if m.logError != nil && ctx.Err() == nil {
			m.logError(err, "Failed to bind Tailscale TLS listener on :443 (refusing silent cleartext downgrade)")
		}
		return
	}
	lnTLS = m.keep(srv, lnTLS)

	if m.logInfo != nil {
		m.logInfo("Tailscale TLS listener active on :443 with auto-managed certificates")
	}
	httpSrv := newTSHTTPServer(handler)
	if err := httpSrv.Serve(lnTLS); err != nil && !errors.Is(err, http.ErrServerClosed) && m.IsRunning() {
		if m.logWarn != nil {
			m.logWarn("Tailscale TLS listener exited: %v", err)
		}
	}
}

// keep has Stop close ln. After a Stop it is closed at once.
func (m *Manager) keep(srv *tsnet.Server, ln net.Listener) net.Listener {
	ln = NewKeepAliveListener(ln, 15*time.Second)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.server != srv {
		_ = ln.Close()
		return ln
	}
	m.listeners = append(m.listeners, ln)
	return ln
}

func safeRedirectPath(rawURI string) string {
	if rawURI == "" || !strings.HasPrefix(rawURI, "/") || strings.HasPrefix(rawURI, "//") || strings.ContainsAny(rawURI, "\r\n\\") {
		return "/"
	}
	return rawURI
}

func (m *Manager) listenHTTPRedirect(ctx context.Context, srv *tsnet.Server) {
	defer m.wg.Done()
	lnHTTP, err := srv.Listen("tcp", ":80")
	if err != nil {
		if m.logWarn != nil {
			m.logWarn("Could not bind HTTP redirect listener on :80: %v", err)
		}
		return
	}
	lnHTTP = m.keep(srv, lnHTTP)

	redirectHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st := m.Status()
		host := strings.TrimSuffix(st.MagicDNS, ".")
		if host == "" || host == "Not enabled" || strings.ContainsAny(host, " /\r\n") {
			host = st.IP
		}
		if host == "" || host == "Disabled" || strings.ContainsAny(host, " /\r\n") {
			http.Error(w, "HTTPS redirect target unavailable", http.StatusServiceUnavailable)
			return
		}
		target := "https://" + host + safeRedirectPath(r.URL.RequestURI())
		http.Redirect(w, r, target, http.StatusMovedPermanently)
	})

	httpSrv := newTSHTTPServer(redirectHandler)
	_ = httpSrv.Serve(lnHTTP)
}

func (m *Manager) listenHTTP(ctx context.Context, srv *tsnet.Server, handler http.Handler) {
	defer m.wg.Done()
	lnHTTP, err := srv.Listen("tcp", ":80")
	if err != nil {
		if m.logError != nil {
			m.logError(err, "Failed to bind Tailscale HTTP listener on :80")
		}
		return
	}
	lnHTTP = m.keep(srv, lnHTTP)

	if m.logInfo != nil {
		m.logInfo("Tailscale HTTP listener active on :80")
	}
	httpSrv := newTSHTTPServer(handler)
	if err := httpSrv.Serve(lnHTTP); err != nil && !errors.Is(err, http.ErrServerClosed) && m.IsRunning() {
		if m.logWarn != nil {
			m.logWarn("Tailscale HTTP listener exited: %v", err)
		}
	}
}

func (m *Manager) monitorStatus(ctx context.Context, srv *tsnet.Server) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	announced := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if m.pollStatusOnce(ctx, srv, &announced) {
				continue
			}
		}
	}
}

func (m *Manager) pollStatusOnce(ctx context.Context, srv *tsnet.Server, announced *bool) bool {
	lc, err := srv.LocalClient()
	if err != nil {
		return false
	}
	st, err := lc.Status(ctx)
	if err != nil {
		return false
	}
	metrics, metricsErr := lc.UserMetrics(ctx)
	activeList, onlineList := collectPeerLists(st)

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.server != srv { // stopped meanwhile
		return false
	}
	m.applyLiveStatusLocked(st, activeList, onlineList)
	if metricsErr == nil {
		m.sampleTraffic(metrics)
	}
	m.status.RatesReady = m.trafficReady
	m.status.RxRate = m.trafficRxRate
	m.status.TxRate = m.trafficTxRate
	if m.status.Connected && !*announced && m.status.ServeURL != "" {
		*announced = true
		if m.logInfo != nil {
			m.logInfo("★ CloudVault is ONLINE on Tailscale! Address: %s (IP: %s)", m.status.ServeURL, m.status.IP)
		}
	}
	return true
}

func collectPeerLists(st *ipnstate.Status) (activeList, onlineList []string) {
	if st.Peer == nil {
		return nil, nil
	}
	for _, p := range st.Peer {
		if p == nil {
			continue
		}
		name := peerDisplayName(p.HostName, p.DNSName)
		if p.Active {
			activeList = append(activeList, name)
		}
		if p.Online {
			onlineList = append(onlineList, name)
		}
	}
	sort.Strings(activeList)
	sort.Strings(onlineList)
	return activeList, onlineList
}

func peerDisplayName(hostName, dnsName string) string {
	if hostName != "" && hostName != "localhost" {
		return hostName
	}
	dns := strings.TrimSuffix(dnsName, ".")
	if first, _, _ := strings.Cut(dns, "."); first != "" {
		return first
	}
	return "unknown"
}

func (m *Manager) applyLiveStatusLocked(st *ipnstate.Status, activeList, onlineList []string) {
	m.status.ActivePeersCount = len(activeList)
	m.status.ActivePeersList = activeList
	m.status.PeersCount = len(onlineList)
	m.status.PeersList = onlineList
	m.status.BackendState = st.BackendState
	m.status.Connected = st.BackendState == StateRunning
	if len(st.TailscaleIPs) > 0 {
		m.status.IP = st.TailscaleIPs[0].String()
	}
	if st.Self != nil {
		if st.Self.DNSName != "" {
			m.status.MagicDNS = strings.TrimSuffix(st.Self.DNSName, ".")
		}
		if u, ok := st.User[st.Self.UserID]; ok {
			m.status.LoginName = u.LoginName
		}
	}
	if st.CurrentTailnet != nil {
		m.status.Tailnet = st.CurrentTailnet.Name
	}
	m.status.ServeURL = resolveServeURL(st.CertDomains, m.status.MagicDNS, m.cfg.TailscaleHTTPS)
	if m.status.Connected {
		m.status.AuthURL = ""
		m.authURL = ""
	} else if st.AuthURL != "" {
		m.status.AuthURL = st.AuthURL
		m.authURL = st.AuthURL
	}
	m.status.ServeActive = m.status.Connected && m.status.ServeURL != ""
}

func resolveServeURL(certDomains []string, magicDNS string, useHTTPS bool) string {
	if len(certDomains) > 0 && certDomains[0] != "" {
		return "https://" + certDomains[0]
	}
	if magicDNS == "" {
		return ""
	}
	if useHTTPS {
		return "https://" + magicDNS
	}
	return "http://" + magicDNS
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
	if m == nil {
		return
	}
	m.mu.Lock()
	cancel, listeners, s, started := m.cancel, m.listeners, m.server, m.started
	m.running, m.cancel, m.listeners, m.server = false, nil, nil, nil
	m.trafficAt = time.Time{}
	m.trafficIn, m.trafficOut = 0, 0
	m.trafficRxRate, m.trafficTxRate = 0, 0
	m.trafficReady = false
	m.authURL = ""
	m.status = stopped()
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	for _, ln := range listeners {
		_ = ln.Close()
	}
	if s != nil {
		<-started // one that is closed before that starts all the same
		_ = s.Close()
	}
	m.wg.Wait()
}

func (m *Manager) Restart(handler http.Handler, cfg *config.Config) error {
	if m == nil {
		return errors.New("tailscale manager is not configured")
	}
	m.Stop()
	return m.Start(handler, cfg, false)
}

func (m *Manager) ResetState() error {
	if m == nil {
		return nil
	}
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

	ticker := time.NewTicker(t.Poll)
	defer ticker.Stop()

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
			// It may have been approved since the last look.
			if state, _ = node.LoginStatus(); state != StateRunning || errors.Is(ctx.Err(), context.Canceled) {
				return ctx.Err()
			}
		case <-ticker.C:
		}
	}
}
