package tailscale

import (
	"cmp"
	"context"
	"crypto/tls"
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
	// op is held for the whole of what starts or stops the node, or changes the settings it
	// follows: a stop waits for the goroutines of one node, and not for those of the next.
	op sync.Mutex

	mu          sync.RWMutex
	server      *tsnet.Server
	listeners   []net.Listener
	scheme      string // "https" or "http" while the cloud is served to the tailnet, else ""
	status      LiveInfo
	authURL     string
	running     bool
	stateDir    string
	controlURL  string // "" is Tailscale's own; tests have none
	cancel      context.CancelFunc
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

func (m *Manager) Start(handler http.Handler, cfg *config.Config) error {
	m.op.Lock()
	defer m.op.Unlock()
	return m.start(handler, cfg, false)
}

// Stop stops the node, and ends a login that waits: its link would start it again.
func (m *Manager) Stop() {
	if m == nil {
		return
	}
	m.op.Lock()
	defer m.op.Unlock()
	m.cancelLogin()
	m.stop()
}

// Update makes a change to the settings, which returns them as they are then, and has the
// node follow them. reset throws its login away.
func (m *Manager) Update(handler http.Handler, reset bool, change func() (*config.Config, error)) error {
	if m == nil { // a server without remote access
		_, err := change()
		return err
	}
	m.op.Lock()
	defer m.op.Unlock()
	cfg, err := change()
	if err != nil {
		return err
	}
	if reset || !cfg.TailscaleEnabled {
		m.cancelLogin()
	}
	m.stop()
	if reset {
		err = os.RemoveAll(m.stateDir)
	}
	if err == nil && cfg.TailscaleEnabled {
		err = m.start(handler, cfg, false)
	}
	return err
}

func (m *Manager) start(handler http.Handler, cfg *config.Config, forceLogin bool) error {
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
	m.started = make(chan struct{})
	m.startedOnce = sync.Once{}
	m.status = LiveInfo{
		IP:              "Connecting...",
		MagicDNS:        hostname,
		BackendState:    StateStarting,
		PeersList:       []string{},
		ActivePeersList: []string{},
	}

	var s *tsnet.Server
	s = &tsnet.Server{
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
					if m.server == s && m.status.BackendState != StateRunning {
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

	if !cfg.TailscaleHTTPS {
		m.serve(srv, ":80", "http", handler)
	}
	m.wg.Go(func() { m.monitorStatus(ctx, srv, handler, !cfg.TailscaleHTTPS) })
}

func newTSHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

// serve opens a port of the node, and serves handler there until the node stops. scheme is
// how the cloud is reached then, "" for a port that only leads to another.
func (m *Manager) serve(srv *tsnet.Server, port, scheme string, handler http.Handler) {
	ln, err := srv.Listen("tcp", port)
	if err != nil {
		if m.logError != nil {
			m.logError(err, "Could not open port %s of the Tailscale node", port)
		}
		return
	}
	if scheme == "https" { // srv.ListenTLS may wait for a login, and longer than there is a node
		lc, _ := srv.LocalClient() // it has started
		ln = tls.NewListener(ln, &tls.Config{GetCertificate: lc.GetCertificate})
	}
	ln = m.keep(srv, ln, scheme)
	m.wg.Go(func() {
		err := newTSHTTPServer(handler).Serve(ln)
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.server != srv {
			return // stopped
		}
		if scheme != "" {
			m.scheme = ""
		}
		if m.logError != nil {
			m.logError(err, "Port %s of the Tailscale node is no longer served", port)
		}
	})
}

// keep has Stop close ln. After a Stop it is closed at once.
func (m *Manager) keep(srv *tsnet.Server, ln net.Listener, scheme string) net.Listener {
	ln = NewKeepAliveListener(ln, 15*time.Second)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.server != srv {
		_ = ln.Close()
		return ln
	}
	m.listeners, m.scheme = append(m.listeners, ln), cmp.Or(scheme, m.scheme)
	return ln
}

func safeRedirectPath(rawURI string) string {
	if rawURI == "" || !strings.HasPrefix(rawURI, "/") || strings.HasPrefix(rawURI, "//") || strings.ContainsAny(rawURI, "\r\n\\") {
		return "/"
	}
	return rawURI
}

// redirectToHTTPS leads who comes with http to the address with a certificate.
func (m *Manager) redirectToHTTPS(w http.ResponseWriter, r *http.Request) {
	st := m.Status()
	host := strings.TrimSuffix(st.MagicDNS, ".")
	if host == "" || host == "Not enabled" || strings.ContainsAny(host, " /\r\n") {
		host = st.IP
	}
	if host == "" || host == "Disabled" || strings.ContainsAny(host, " /\r\n") {
		http.Error(w, "HTTPS redirect target unavailable", http.StatusServiceUnavailable)
		return
	}
	http.Redirect(w, r, "https://"+host+safeRedirectPath(r.URL.RequestURI()), http.StatusMovedPermanently)
}

// monitorStatus looks at the node every second. served says that the cloud is served already.
func (m *Manager) monitorStatus(ctx context.Context, srv *tsnet.Server, handler http.Handler, served bool) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	lc, _ := srv.LocalClient() // it has started
	announced := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		st, err := lc.Status(ctx)
		if err != nil {
			continue
		}
		// Tailscale gives certificates only when that is switched on in the account. Until then
		// nothing is served: nobody has said that http will do.
		if !served && st.BackendState == StateRunning && len(st.CertDomains) > 0 {
			served = true
			m.serve(srv, ":443", "https", handler)
			m.serve(srv, ":80", "", http.HandlerFunc(m.redirectToHTTPS))
		}
		metrics, metricsErr := lc.UserMetrics(ctx)
		m.noteStatus(srv, st, metrics, metricsErr == nil, &announced)
	}
}

func (m *Manager) noteStatus(srv *tsnet.Server, st *ipnstate.Status, metrics []byte, measured bool, announced *bool) {
	activeList, onlineList := collectPeerLists(st)

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.server != srv { // stopped meanwhile
		return
	}
	m.applyLiveStatusLocked(st, activeList, onlineList)
	if measured {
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
	m.status.ServeURL = ""
	if host := cmp.Or(append(st.CertDomains, m.status.MagicDNS)...); m.status.Connected && m.scheme != "" {
		m.status.ServeURL = m.scheme + "://" + host
	}
	if m.status.Connected {
		m.status.AuthURL = ""
		m.authURL = ""
	} else if st.AuthURL != "" {
		m.status.AuthURL = st.AuthURL
		m.authURL = st.AuthURL
	}
	m.status.ServeActive = m.status.ServeURL != ""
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

func (m *Manager) stop() {
	m.mu.Lock()
	cancel, listeners, s, started := m.cancel, m.listeners, m.server, m.started
	m.running, m.cancel, m.listeners, m.server, m.scheme = false, nil, nil, nil, ""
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
