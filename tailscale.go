package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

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
}

var (
	globalEmbeddedTailscale *EmbeddedTailscale
	globalTailscaleMu       sync.Mutex
	globalServerHandler     http.Handler
)

// setGlobalServerHandler registers the application HTTP handler for dynamic Tailscale startup.
func setGlobalServerHandler(h http.Handler) {
	globalTailscaleMu.Lock()
	defer globalTailscaleMu.Unlock()
	globalServerHandler = h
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
	globalTailscaleMu.Lock()
	defer globalTailscaleMu.Unlock()

	if globalEmbeddedTailscale != nil && globalEmbeddedTailscale.running {
		return nil
	}

	stateDir := getTailscaleStateDir()
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return fmt.Errorf("failed to create tailscale state directory: %w", err)
	}

	hostname := cfg.TailscaleHostname
	if hostname == "" {
		hostname = "cloudvault"
	}

	ctx, cancel := context.WithCancel(context.Background())
	et := &EmbeddedTailscale{
		handler: handler,
		cfg:     cfg,
		cancel:  cancel,
		status: TailscaleLiveInfo{
			IP:        "Connecting...",
			MagicDNS:  hostname,
			PeersList: []string{},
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
			if strings.Contains(msg, "https://login.tailscale.com/") {
				for _, f := range strings.Fields(msg) {
					if strings.HasPrefix(f, "https://login.tailscale.com/") {
						et.mu.Lock()
						et.authURL = f
						et.status.AuthURL = f
						et.mu.Unlock()
						break
					}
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
	LogInfo("TSNET", "Starting embedded Tailscale node (Hostname: '%s', StateDir: '%s')", et.cfg.TailscaleHostname, getTailscaleStateDir())

	// Start server explicitly
	if err := et.server.Start(); err != nil {
		LogError("TSNET", err, "Failed to start tsnet server")
		et.mu.Lock()
		et.status.IP = "Error starting"
		et.status.Connected = false
		et.mu.Unlock()
		return
	}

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

	et.mu.Lock()
	et.listenerHTTP = lnHTTP
	et.mu.Unlock()

	LogInfo("TSNET", "Tailscale HTTP listener active on :80")
	if err := http.Serve(lnHTTP, et.handler); err != nil && et.isRunning() {
		LogWarn("TSNET", "Tailscale HTTP listener exited: %v", err)
	}
}

func (et *EmbeddedTailscale) monitorStatus(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	announced := false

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

			et.mu.Lock()
			et.status.Connected = st.BackendState == "Running"
			if len(st.TailscaleIPs) > 0 {
				et.status.IP = st.TailscaleIPs[0].String()
			}
			if st.Self != nil && st.Self.DNSName != "" {
				et.status.MagicDNS = strings.TrimSuffix(st.Self.DNSName, ".")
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
			if st.AuthURL != "" {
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
		_ = globalEmbeddedTailscale.Close()
		globalEmbeddedTailscale = nil
	}
}

// restartEmbeddedTailscale restarts the node with updated configuration.
func restartEmbeddedTailscale(handler http.Handler, cfg *Config) {
	stopEmbeddedTailscale()
	if cfg.TailscaleEnabled || cfg.TailscaleAuthKey != "" {
		_ = startEmbeddedTailscale(handler, cfg)
	}
}

// resetEmbeddedTailscaleState removes stored node credentials to force clean re-registration.
func resetEmbeddedTailscaleState() {
	stopEmbeddedTailscale()
	stateDir := getTailscaleStateDir()
	_ = os.RemoveAll(stateDir)
	LogInfo("TSNET", "Tailscale state directory wiped: %s", stateDir)
}

// getEmbeddedTailscaleStatus returns thread-safe status of the embedded Tailscale instance.
func getEmbeddedTailscaleStatus() TailscaleLiveInfo {
	globalTailscaleMu.Lock()
	et := globalEmbeddedTailscale
	globalTailscaleMu.Unlock()

	if et != nil {
		et.mu.RLock()
		defer et.mu.RUnlock()
		return et.status
	}

	cfg := loadConfig()
	if cfg.TailscaleEnabled {
		return TailscaleLiveInfo{
			IP:        "Offline (Daemon stopped)",
			MagicDNS:  cfg.TailscaleHostname,
			Connected: false,
		}
	}
	return TailscaleLiveInfo{
		IP:        "Disabled",
		MagicDNS:  "Not enabled",
		Connected: false,
	}
}

// checkEmbeddedTailscaleStatus returns status information for dashboard, health API, and stats if embedded TS is in use.
func checkEmbeddedTailscaleStatus() (bool, string, string, bool) {
	cfg := loadConfig()
	if !cfg.TailscaleEnabled && cfg.TailscaleAuthKey == "" {
		return false, "", "", false
	}

	info := getEmbeddedTailscaleStatus()
	desc := "Tailscale is offline"
	if info.Connected {
		desc = "Tailscale is connected (embedded)"
	} else if info.AuthURL != "" {
		desc = "Tailscale pending login"
	}
	return info.Connected, desc, info.ServeURL, true
}

// handleSystemTailscale serves /api/system/tailscale for diagnostics, web UI, and dashboard control.
func handleSystemTailscale(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method == http.MethodGet {
		cfg := loadConfig()
		info := getEmbeddedTailscaleStatus()
		json.NewEncoder(w).Encode(map[string]any{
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
		})
		return
	}

	if r.Method == http.MethodPost {
		var req struct {
			AuthKey   *string `json:"auth_key"`
			Enabled   *bool   `json:"enabled"`
			Hostname  *string `json:"hostname"`
			HTTPS     *bool   `json:"https"`
			ResetNode bool    `json:"reset_node"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		cfg := loadConfig()
		changed := false

		if req.AuthKey != nil {
			cfg.TailscaleAuthKey = strings.TrimSpace(*req.AuthKey)
			cfg.TailscaleEnabled = true
			changed = true
		}
		if req.Enabled != nil {
			cfg.TailscaleEnabled = *req.Enabled
			changed = true
		}
		if req.Hostname != nil && strings.TrimSpace(*req.Hostname) != "" {
			cfg.TailscaleHostname = strings.TrimSpace(*req.Hostname)
			changed = true
		}
		if req.HTTPS != nil {
			cfg.TailscaleHTTPS = *req.HTTPS
			changed = true
		}

		if changed {
			_ = saveConfig(cfg)
		}

		if req.ResetNode {
			resetEmbeddedTailscaleState()
		}

		globalTailscaleMu.Lock()
		h := globalServerHandler
		globalTailscaleMu.Unlock()

		if h != nil {
			if cfg.TailscaleEnabled || cfg.TailscaleAuthKey != "" {
				restartEmbeddedTailscale(h, cfg)
			} else {
				stopEmbeddedTailscale()
			}
		}

		info := getEmbeddedTailscaleStatus()
		json.NewEncoder(w).Encode(map[string]any{
			"success":   true,
			"enabled":   cfg.TailscaleEnabled,
			"connected": info.Connected,
			"ip":        info.IP,
			"magic_dns": info.MagicDNS,
			"serve_url": info.ServeURL,
		})
		return
	}

	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}
