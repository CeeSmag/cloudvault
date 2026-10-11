package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"tailscale.com/envknob"
	"tailscale.com/tsnet"
)

// EmbeddedTailscale manages an in-process, user-space Tailscale node.
type EmbeddedTailscale struct {
	server       *tsnet.Server
	listenerTLS  net.Listener
	listenerHTTP net.Listener
	mu           sync.RWMutex
	status       TailscaleLiveInfo
	authURL      string
	running      bool
	handler      http.Handler
	cfg          *Config
	cancel       context.CancelFunc
	forceLogin   bool          // start with TSNET_FORCE_LOGIN=1 (see startEmbeddedTailscaleOpts)
	keyLogin     bool          // this start may register with the stored auth key
	started      chan struct{} // closed once tsnet.Server.Start has returned successfully
}

var (
	globalEmbeddedTailscale *EmbeddedTailscale
	globalTailscaleMu       sync.Mutex
	globalServerHandler     http.Handler

	// envknob.Setenv is process-wide: only one node may start with the
	// TSNET_FORCE_LOGIN switch at a time.
	forceLoginEnvMu sync.Mutex
)

// Backend states reported by the node (ipn.State names) plus "Stopped" when
// no node is running.
const (
	tsStateRunning          = "Running"
	tsStateNeedsLogin       = "NeedsLogin"
	tsStateNeedsMachineAuth = "NeedsMachineAuth"
	tsStateStarting         = "Starting"
	tsStateStopped          = "Stopped"
)

// setGlobalServerHandler registers the application HTTP handler for dynamic Tailscale startup.
func setGlobalServerHandler(h http.Handler) {
	globalTailscaleMu.Lock()
	defer globalTailscaleMu.Unlock()
	globalServerHandler = h
}

func serverHandler() http.Handler {
	globalTailscaleMu.Lock()
	defer globalTailscaleMu.Unlock()
	return globalServerHandler
}

// getTailscaleStateDir returns the isolated directory where node keys and credentials reside.
func getTailscaleStateDir() string {
	cfgDir := filepath.Dir(configFilePath())
	if cfgDir != "" && cfgDir != "." {
		return filepath.Join(cfgDir, "cloudvault-tsnet")
	}
	home := getUserHome()
	if home != "" && home != "/home" {
		return filepath.Join(home, ".config", "cloudvault-tsnet")
	}
	return "cloudvault-tsnet"
}

// startEmbeddedTailscale boots a tsnet node and begins serving CloudVault.
func startEmbeddedTailscale(handler http.Handler, cfg *Config) error {
	return startEmbeddedTailscaleOpts(handler, cfg, false)
}

// startEmbeddedTailscaleOpts boots the node. With forceLogin the node asks
// the control server for a fresh login even if it holds a (stale) identity:
// such a node sometimes never offers a login URL otherwise.
func startEmbeddedTailscaleOpts(handler http.Handler, cfg *Config, forceLogin bool) error {
	globalTailscaleMu.Lock()
	defer globalTailscaleMu.Unlock()

	if globalEmbeddedTailscale != nil && globalEmbeddedTailscale.running {
		return nil
	}

	stateDir := getTailscaleStateDir()
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return fmt.Errorf("failed to create tailscale state directory: %w", err)
	}

	hostname, err := normalizeHostname(cfg.TailscaleHostname)
	if err != nil {
		hostname = tailscaleHostnamePrefix
	}

	// With no saved identity, a stored auth key registers the node (an
	// interactive login always runs with the key removed, see handleTailscaleLogin).
	_, stateErr := os.Stat(filepath.Join(stateDir, "tailscaled.state"))
	keyLogin := cfg.TailscaleAuthKey != "" && !forceLogin && os.IsNotExist(stateErr)

	ctx, cancel := context.WithCancel(context.Background())
	et := &EmbeddedTailscale{
		handler:    handler,
		cfg:        cfg,
		cancel:     cancel,
		forceLogin: forceLogin,
		keyLogin:   keyLogin,
		started:    make(chan struct{}),
		status: TailscaleLiveInfo{
			IP:           "Connecting...",
			MagicDNS:     hostname,
			BackendState: tsStateStarting,
			PeersList:    []string{},
		},
	}

	s := &tsnet.Server{
		Dir:       stateDir,
		Hostname:  hostname,
		AuthKey:   cfg.TailscaleAuthKey,
		Ephemeral: false,
		Logf: func(format string, args ...any) {
			if IsVerboseDebug() {
				LogDebug("TSNET", format, args...)
			}
		},
		UserLogf: func(format string, args ...any) {
			msg := fmt.Sprintf(format, args...)
			LogInfo("TSNET", "%s", msg)
			if !strings.Contains(msg, "https://login.tailscale.com/") {
				return
			}
			for _, f := range strings.Fields(msg) {
				if strings.HasPrefix(f, "https://login.tailscale.com/") {
					et.mu.Lock()
					if et.status.BackendState != tsStateRunning { // never resurrect a used link
						et.authURL = f
						et.status.AuthURL = f
					}
					et.mu.Unlock()
					break
				}
			}
		},
	}

	et.server = s
	et.running = true
	globalEmbeddedTailscale = et

	go et.run(ctx)
	return nil
}

func (et *EmbeddedTailscale) run(ctx context.Context) {
	LogInfo("TSNET", "Starting embedded Tailscale node (Hostname: '%s', StateDir: '%s', ForceLogin: %v)", et.server.Hostname, getTailscaleStateDir(), et.forceLogin)

	var err error
	if et.forceLogin {
		// The switch must be set only around Start: tsnet reads it there.
		forceLoginEnvMu.Lock()
		envknob.Setenv("TSNET_FORCE_LOGIN", "1")
		err = et.server.Start()
		envknob.Setenv("TSNET_FORCE_LOGIN", "")
		forceLoginEnvMu.Unlock()
	} else {
		err = et.server.Start()
	}
	if err != nil {
		LogError("TSNET", err, "Failed to start tsnet server")
		et.mu.Lock()
		et.status.IP = "Error starting"
		et.status.Connected = false
		et.status.BackendState = tsStateStopped
		et.mu.Unlock()
		return
	}
	close(et.started)

	// Launch status monitor loop
	go et.monitorStatus(ctx)

	// Bind listeners according to HTTPS configuration
	if et.cfg.TailscaleHTTPS {
		go et.listenTLS(ctx)
		go et.listenHTTPRedirect(ctx)
	} else {
		go et.listenHTTP(ctx)
	}
}

func (et *EmbeddedTailscale) listenTLS(ctx context.Context) {
	lnTLS, err := et.server.ListenTLS("tcp", ":443")
	if err != nil {
		LogError("TSNET", err, "Failed to bind Tailscale TLS listener on :443")
		// Fallback to plain HTTP on :80
		go et.listenHTTP(ctx)
		return
	}
	lnTLS = newKeepAliveListener(lnTLS, 15*time.Second)

	et.mu.Lock()
	et.listenerTLS = lnTLS
	et.mu.Unlock()

	LogInfo("TSNET", "Tailscale TLS listener active on :443 with auto-managed certificates")
	if err := http.Serve(lnTLS, et.handler); err != nil && et.isRunning() {
		LogWarn("TSNET", "Tailscale TLS listener exited: %v", err)
	}
}

func (et *EmbeddedTailscale) listenHTTPRedirect(ctx context.Context) {
	lnHTTP, err := et.server.Listen("tcp", ":80")
	if err != nil {
		LogWarn("TSNET", "Could not bind HTTP redirect listener on :80: %v", err)
		return
	}
	lnHTTP = newKeepAliveListener(lnHTTP, 15*time.Second)

	et.mu.Lock()
	et.listenerHTTP = lnHTTP
	et.mu.Unlock()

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

func (et *EmbeddedTailscale) listenHTTP(ctx context.Context) {
	lnHTTP, err := et.server.Listen("tcp", ":80")
	if err != nil {
		LogError("TSNET", err, "Failed to bind Tailscale HTTP listener on :80")
		return
	}
	lnHTTP = newKeepAliveListener(lnHTTP, 15*time.Second)

	et.mu.Lock()
	et.listenerHTTP = lnHTTP
	et.mu.Unlock()

	LogInfo("TSNET", "Tailscale HTTP listener active on :80")
	if err := http.Serve(lnHTTP, et.handler); err != nil && et.isRunning() {
		LogWarn("TSNET", "Tailscale HTTP listener exited: %v", err)
	}
}

// monitorStatus refreshes the node's status every second (the dashboard's
// login screen polls at the same rate).
func (et *EmbeddedTailscale) monitorStatus(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	announced := false
	needsLoginSeen := false

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			lc, err := et.server.LocalClient()
			if err != nil {
				continue
			}

			st, err := lc.StatusWithoutPeers(ctx)
			if err != nil {
				continue
			}

			if st.BackendState == tsStateNeedsLogin {
				needsLoginSeen = true
			}
			if st.BackendState == tsStateRunning && (et.keyLogin || needsLoginSeen) && et.cfg.TailscaleAuthKey != "" {
				// Logged in with the auth key (a fresh registration, or a
				// re-login after the old one expired).
				et.keyLogin, needsLoginSeen = false, false
				go recordLoginMethod("auth_key")
			}

			et.mu.Lock()
			et.status.BackendState = st.BackendState
			et.status.Connected = st.BackendState == tsStateRunning
			if len(st.TailscaleIPs) > 0 {
				et.status.IP = st.TailscaleIPs[0].String()
			}
			if st.Self != nil && st.Self.DNSName != "" {
				et.status.MagicDNS = strings.TrimSuffix(st.Self.DNSName, ".")
			}
			if st.Self != nil {
				if u, ok := st.User[st.Self.UserID]; ok {
					et.status.LoginName = u.LoginName
				}
			}
			if st.CurrentTailnet != nil {
				et.status.Tailnet = st.CurrentTailnet.Name
			}
			if len(st.CertDomains) > 0 && st.CertDomains[0] != "" {
				et.status.ServeURL = "https://" + st.CertDomains[0]
			} else if et.status.MagicDNS != "" {
				if et.cfg.TailscaleHTTPS {
					et.status.ServeURL = "https://" + et.status.MagicDNS
				} else {
					et.status.ServeURL = "http://" + et.status.MagicDNS
				}
			}
			if et.status.Connected {
				// Logged in: a login link is used up and must never be shown again.
				et.status.AuthURL = ""
				et.authURL = ""
			} else if st.AuthURL != "" {
				et.status.AuthURL = st.AuthURL
				et.authURL = st.AuthURL
			}
			et.status.ServeActive = et.status.Connected && et.status.ServeURL != ""

			if et.status.Connected && !announced && et.status.ServeURL != "" {
				announced = true
				LogInfo("TSNET", "★ CloudVault is ONLINE on Tailscale! Address: %s (IP: %s)", et.status.ServeURL, et.status.IP)
			}
			et.mu.Unlock()
		}
	}
}

func (et *EmbeddedTailscale) isRunning() bool {
	et.mu.RLock()
	defer et.mu.RUnlock()
	return et.running
}

func (et *EmbeddedTailscale) Close() error {
	et.mu.Lock()
	et.running = false
	if et.cancel != nil {
		et.cancel()
	}
	if et.listenerTLS != nil {
		_ = et.listenerTLS.Close()
	}
	if et.listenerHTTP != nil {
		_ = et.listenerHTTP.Close()
	}
	et.mu.Unlock()

	if et.server != nil {
		return et.server.Close()
	}
	return nil
}

func (et *EmbeddedTailscale) getStatus() TailscaleLiveInfo {
	et.mu.RLock()
	defer et.mu.RUnlock()
	return et.status
}

// stopEmbeddedTailscale stops the active in-process Tailscale node.
func stopEmbeddedTailscale() {
	globalTailscaleMu.Lock()
	defer globalTailscaleMu.Unlock()

	if globalEmbeddedTailscale != nil {
		if err := globalEmbeddedTailscale.Close(); err != nil {
			LogWarn("TSNET", "Stopping the Tailscale node: %v", err)
		}
		globalEmbeddedTailscale = nil
	}
}

// restartEmbeddedTailscale restarts the node with updated configuration.
// tailscale_enabled alone starts the node (login then happens interactively);
// a stored auth key also starts it, as before.
func restartEmbeddedTailscale(handler http.Handler, cfg *Config) error {
	stopEmbeddedTailscale()
	if cfg.TailscaleEnabled || cfg.TailscaleAuthKey != "" {
		return startEmbeddedTailscale(handler, cfg)
	}
	return nil
}

// resetEmbeddedTailscaleState stops the node and deletes its stored
// identity, so the next start registers a new device.
func resetEmbeddedTailscaleState() error {
	stopEmbeddedTailscale()
	stateDir := getTailscaleStateDir()
	if err := os.RemoveAll(stateDir); err != nil {
		LogError("TSNET", err, "Could not delete the Tailscale state directory %s", stateDir)
		return fmt.Errorf("could not delete the Tailscale state in %s: %w", stateDir, err)
	}
	LogInfo("TSNET", "Tailscale state directory wiped: %s", stateDir)
	return nil
}

// getEmbeddedTailscaleStatus returns thread-safe status of the embedded Tailscale instance.
func getEmbeddedTailscaleStatus() TailscaleLiveInfo {
	globalTailscaleMu.Lock()
	et := globalEmbeddedTailscale
	globalTailscaleMu.Unlock()

	if et != nil {
		return et.getStatus()
	}

	cfg := loadConfig()
	if cfg.TailscaleEnabled {
		return TailscaleLiveInfo{
			IP:           "Offline (Daemon stopped)",
			MagicDNS:     cfg.TailscaleHostname,
			BackendState: tsStateStopped,
			Connected:    false,
		}
	}
	return TailscaleLiveInfo{
		IP:           "Disabled",
		MagicDNS:     "Not enabled",
		BackendState: tsStateStopped,
		Connected:    false,
	}
}

// handleSystemTailscale serves /api/system/tailscale for diagnostics, web UI, and dashboard control.
func handleSystemTailscale(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		cfg := loadConfig()
		info := getEmbeddedTailscaleStatus()
		active, loginErr := tailscaleLoginProgress()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"enabled":       cfg.TailscaleEnabled,
			"connected":     info.Connected,
			"ip":            info.IP,
			"magic_dns":     info.MagicDNS,
			"serve_url":     info.ServeURL,
			"serve_active":  info.ServeActive,
			"auth_url":      info.AuthURL,
			"hostname":      cfg.TailscaleHostname,
			"https_enabled": cfg.TailscaleHTTPS,
			"has_auth_key":  cfg.TailscaleAuthKey != "",
			"backend_state": info.BackendState,
			"login_name":    info.LoginName,
			"tailnet":       info.Tailnet,
			"login_active":  active,
			"login_error":   loginErr,
			"login_method":  cfg.TailscaleLoginMethod,
		})
		return
	}

	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		var req struct {
			AuthKey   *string `json:"auth_key"`
			Enabled   *bool   `json:"enabled"`
			Hostname  *string `json:"hostname"`
			HTTPS     *bool   `json:"https"`
			ResetNode bool    `json:"reset_node"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, r, http.StatusBadRequest, "Invalid request payload")
			return
		}

		cfg := loadConfig()
		changed := false

		if req.AuthKey != nil {
			key := strings.TrimSpace(*req.AuthKey)
			if key != cfg.TailscaleAuthKey {
				cfg.TailscaleAuthKey = key
				if key != "" {
					cfg.TailscaleEnabled = true
				}
				changed = true
			}
		}
		if req.Enabled != nil {
			cfg.TailscaleEnabled = *req.Enabled
			changed = true
		}
		if req.Hostname != nil && strings.TrimSpace(*req.Hostname) != "" {
			// Never accept a name without the "cloudvault" prefix.
			hn, err := normalizeHostname(*req.Hostname)
			if err != nil {
				writeError(w, r, http.StatusBadRequest, "Invalid hostname: "+err.Error())
				return
			}
			cfg.TailscaleHostname = hn
			changed = true
		}
		if req.HTTPS != nil {
			cfg.TailscaleHTTPS = *req.HTTPS
			changed = true
		}

		if changed {
			if err := saveConfig(cfg); err != nil {
				serverError(w, r, "Could not save the settings", err)
				return
			}
		}

		if req.ResetNode {
			cfg.TailscaleLoginMethod = ""
			if err := saveConfig(cfg); err != nil {
				serverError(w, r, "Could not save the settings", err)
				return
			}
			cancelTailscaleLogin(false)
			if err := resetEmbeddedTailscaleState(); err != nil {
				serverError(w, r, "Could not delete the Tailscale identity", err)
				return
			}
		}

		if h := serverHandler(); h != nil {
			if cfg.TailscaleEnabled || cfg.TailscaleAuthKey != "" {
				if err := restartEmbeddedTailscale(h, cfg); err != nil {
					serverError(w, r, "Could not start Tailscale", err)
					return
				}
			} else {
				stopEmbeddedTailscale()
			}
		}

		info := getEmbeddedTailscaleStatus()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success":   true,
			"enabled":   cfg.TailscaleEnabled,
			"connected": info.Connected,
			"ip":        info.IP,
			"magic_dns": info.MagicDNS,
			"serve_url": info.ServeURL,
			"hostname":  cfg.TailscaleHostname,
		})
		return
	}

	writeError(w, r, http.StatusMethodNotAllowed, "Method not allowed")
}

// ---------------------------------------------------------------------------
// Interactive login (QR code / web link)
// ---------------------------------------------------------------------------

// loginNode is what the login flow needs from a Tailscale node; the
// embedded node implements it and tests use a fake.
type loginNode interface {
	// LoginStatus returns the backend state and the current login URL.
	LoginStatus() (state, authURL string)
	// StartLoginInteractive asks the control server for a login URL.
	StartLoginInteractive(ctx context.Context) error
	// RestartForceLogin restarts the node with TSNET_FORCE_LOGIN=1.
	RestartForceLogin() error
}

type loginTimings struct {
	poll        time.Duration // how often the state is checked
	urlWait     time.Duration // how long to wait for a URL before forcing a login
	forcedWait  time.Duration // how long to wait for a URL after forcing
	callTimeout time.Duration // limit for StartLoginInteractive
}

// The URL usually arrives 6–9 s after StartLoginInteractive.
var defaultLoginTimings = loginTimings{
	poll:        500 * time.Millisecond,
	urlWait:     12 * time.Second,
	forcedWait:  25 * time.Second,
	callTimeout: 15 * time.Second,
}

var errNoLoginURL = errors.New("no login link from Tailscale; check this server's internet connection and try again")

// runLoginFlow drives one login: request a URL, force a fresh login if none
// arrives in time, then wait until the node runs and call onRunning. It
// returns when logged in, on failure, or when ctx ends.
func runLoginFlow(ctx context.Context, node loginNode, t loginTimings, onRunning func() error) error {
	callCtx, cancel := context.WithTimeout(ctx, t.callTimeout)
	if err := node.StartLoginInteractive(callCtx); err != nil && ctx.Err() == nil {
		LogWarn("TSNET", "StartLoginInteractive: %v", err)
	}
	cancel()

	urlDeadline := time.Now().Add(t.urlWait)
	forced, haveURL := false, false
	for {
		state, url := node.LoginStatus()
		if state == tsStateRunning {
			return onRunning()
		}
		if url != "" || state == tsStateNeedsMachineAuth {
			haveURL = true
		}
		if !haveURL && time.Now().After(urlDeadline) {
			if forced {
				return errNoLoginURL
			}
			forced = true
			LogInfo("TSNET", "No login link after %s; restarting the node with a forced login", t.urlWait)
			if err := node.RestartForceLogin(); err != nil {
				return fmt.Errorf("could not restart Tailscale for a new login: %w", err)
			}
			urlDeadline = time.Now().Add(t.forcedWait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(t.poll):
		}
	}
}

// embeddedLoginNode adapts the global embedded node to loginNode.
type embeddedLoginNode struct {
	handler http.Handler
	cfg     Config
}

func currentEmbeddedNode() *EmbeddedTailscale {
	globalTailscaleMu.Lock()
	defer globalTailscaleMu.Unlock()
	return globalEmbeddedTailscale
}

func (n *embeddedLoginNode) LoginStatus() (string, string) {
	et := currentEmbeddedNode()
	if et == nil {
		return tsStateStopped, ""
	}
	st := et.getStatus()
	return st.BackendState, st.AuthURL
}

func (n *embeddedLoginNode) StartLoginInteractive(ctx context.Context) error {
	et := currentEmbeddedNode()
	if et == nil {
		return errors.New("the Tailscale node is not running")
	}
	// Wait for Start to finish so LocalClient does not start the node itself
	// (which would bypass a forced login).
	select {
	case <-et.started:
	case <-ctx.Done():
		return ctx.Err()
	}
	lc, err := et.server.LocalClient()
	if err != nil {
		return err
	}
	return lc.StartLoginInteractive(ctx)
}

func (n *embeddedLoginNode) RestartForceLogin() error {
	stopEmbeddedTailscale()
	cfg := n.cfg
	return startEmbeddedTailscaleOpts(n.handler, &cfg, true)
}

// tsLogin tracks the login running on this server (at most one).
var tsLogin struct {
	sync.Mutex
	gen        int
	active     bool
	err        string
	cancel     context.CancelFunc
	openedLink bool // the dashboard opened the link in a browser ([o])
}

// recordLoginMethod saves how the node logged in (shown in dashboard [4]).
func recordLoginMethod(method string) {
	cfg := loadConfig()
	if cfg.TailscaleLoginMethod == method {
		return
	}
	cfg.TailscaleLoginMethod = method
	if err := saveConfig(cfg); err != nil {
		LogWarn("TSNET", "Could not save the login method: %v", err)
	}
}

const loginWindow = 15 * time.Minute

// beginTailscaleLogin starts the login flow in the background. On success
// the config is saved with Tailscale enabled (and the auth key cleared when
// clearAuthKey is set); until then the stored config is not touched, so a
// cancelled login changes nothing.
func beginTailscaleLogin(node loginNode, clearAuthKey bool) {
	tsLogin.Lock()
	if tsLogin.cancel != nil {
		tsLogin.cancel()
	}
	tsLogin.gen++
	gen := tsLogin.gen
	ctx, cancel := context.WithTimeout(context.Background(), loginWindow)
	tsLogin.active, tsLogin.err, tsLogin.cancel, tsLogin.openedLink = true, "", cancel, false
	tsLogin.Unlock()

	go func() {
		defer cancel()
		err := runLoginFlow(ctx, node, defaultLoginTimings, func() error {
			cfg := loadConfig()
			cfg.TailscaleEnabled = true
			if clearAuthKey {
				cfg.TailscaleAuthKey = ""
			}
			tsLogin.Lock()
			cfg.TailscaleLoginMethod = "interactive"
			if tsLogin.openedLink {
				cfg.TailscaleLoginMethod = "web_link"
			}
			tsLogin.Unlock()
			if err := saveConfig(cfg); err != nil {
				return fmt.Errorf("logged in, but the setting could not be saved: %w", err)
			}
			LogInfo("TSNET", "Tailscale login completed")
			return nil
		})
		tsLogin.Lock()
		defer tsLogin.Unlock()
		if gen != tsLogin.gen {
			return // replaced or cancelled
		}
		tsLogin.active, tsLogin.cancel = false, nil
		switch {
		case err == nil, errors.Is(err, context.Canceled):
		case errors.Is(err, context.DeadlineExceeded):
			tsLogin.err = "the login was not completed within 15 minutes; start it again"
		default:
			tsLogin.err = err.Error()
		}
		if tsLogin.err != "" {
			LogWarn("TSNET", "Tailscale login failed: %s", tsLogin.err)
		}
	}()
}

// tailscaleLoginProgress reports whether a login is running and its last error.
func tailscaleLoginProgress() (bool, string) {
	tsLogin.Lock()
	defer tsLogin.Unlock()
	return tsLogin.active, tsLogin.err
}

// cancelTailscaleLogin stops a running login. With restore, a node that is
// not logged in is restarted from the saved config (or stopped when the
// config does not enable it), so the previous settings apply again.
func cancelTailscaleLogin(restore bool) {
	tsLogin.Lock()
	wasActive := tsLogin.active
	if tsLogin.cancel != nil {
		tsLogin.cancel()
	}
	tsLogin.gen++
	tsLogin.active, tsLogin.err, tsLogin.cancel = false, "", nil
	tsLogin.Unlock()

	if !restore || !wasActive {
		return
	}
	if st := getEmbeddedTailscaleStatus(); st.BackendState == tsStateRunning {
		return
	}
	if h := serverHandler(); h != nil {
		if err := restartEmbeddedTailscale(h, loadConfig()); err != nil {
			LogWarn("TSNET", "Restoring Tailscale after a cancelled login: %v", err)
		}
	}
}

// handleTailscaleLogin serves POST /api/system/tailscale/login:
//
//	{"force": false} log in (refused with 409 when already logged in)
//	{"force": true}  delete the current identity and log in as a new device
//	{"cancel": true} stop a running login and restore the saved settings
//
// Progress is read from GET /api/system/tailscale.
func handleTailscaleLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var req struct {
		Force      bool `json:"force"`
		Cancel     bool `json:"cancel"`
		OpenedLink bool `json:"opened_link"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid request payload")
		return
	}

	if req.OpenedLink {
		tsLogin.Lock()
		if tsLogin.active {
			tsLogin.openedLink = true
		}
		tsLogin.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		return
	}
	if req.Cancel {
		cancelTailscaleLogin(true)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "cancelled": true})
		return
	}

	h := serverHandler()
	if h == nil {
		writeError(w, r, http.StatusServiceUnavailable, "The server is still starting; try again in a moment")
		return
	}

	cur := getEmbeddedTailscaleStatus()
	if cur.BackendState == tsStateRunning && !req.Force {
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error":      "CloudVault is already logged in to Tailscale",
			"login_name": cur.LoginName,
			"tailnet":    cur.Tailnet,
			"request_id": requestID(r),
		})
		return
	}

	cfg := loadConfig()
	if req.Force {
		cancelTailscaleLogin(false)
		if err := resetEmbeddedTailscaleState(); err != nil {
			serverError(w, r, "Could not delete the old Tailscale identity", err)
			return
		}
	}

	// The login node runs from a copy: the stored config is only changed once
	// the login succeeds. An interactive login never uses a stored auth key.
	nodeCfg := *cfg
	nodeCfg.TailscaleEnabled = true
	nodeCfg.TailscaleAuthKey = ""
	stopEmbeddedTailscale()
	if err := startEmbeddedTailscale(h, &nodeCfg); err != nil {
		serverError(w, r, "Could not start Tailscale", err)
		return
	}
	beginTailscaleLogin(&embeddedLoginNode{handler: h, cfg: nodeCfg}, req.Force)

	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "started": true})
}
