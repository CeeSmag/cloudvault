package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

// Dashboard → [6] Remote Access (Tailscale). The server process owns the Tailscale node,
// so every action goes through its local API (/api/system/tailscale*); the
// dashboard only shows the result. Changes made while the service is stopped
// are saved and apply when it starts.

// tsServiceStatus is GET /api/system/tailscale.
type tsServiceStatus struct {
	Enabled      bool   `json:"enabled"`
	Connected    bool   `json:"connected"`
	IP           string `json:"ip"`
	MagicDNS     string `json:"magic_dns"`
	ServeURL     string `json:"serve_url"`
	AuthURL      string `json:"auth_url"`
	Hostname     string `json:"hostname"`
	HTTPSEnabled bool   `json:"https_enabled"`
	HasAuthKey   bool   `json:"has_auth_key"`
	BackendState string `json:"backend_state"`
	LoginName    string `json:"login_name"`
	Tailnet      string `json:"tailnet"`
	LoginActive  bool   `json:"login_active"`
	LoginError   string `json:"login_error"`
	LoginMethod  string `json:"login_method"`
}

// loggedIn: the node runs. A service from before backend_state existed only
// reports "connected", which means the same.
func (s tsServiceStatus) loggedIn() bool {
	return s.BackendState == tsStateRunning || (s.BackendState == "" && s.Connected)
}

// loginMethodText describes how the server logged in. Tailscale does not
// tell whether a link was scanned as a QR code or opened, so those share a label.
func loginMethodText(method string, hasKey bool) string {
	switch method {
	case "auth_key":
		return "Auth key"
	case "interactive":
		return "QR code / web link"
	case "web_link":
		return "Web link (opened from the dashboard)"
	}
	if hasKey {
		return "Not recorded (logged in before CloudVault recorded this; an auth key is saved)"
	}
	return "Not recorded (logged in before CloudVault recorded this)"
}

func fetchTailscaleStatus(cfg *Config) (tsServiceStatus, error) {
	var st tsServiceStatus
	data, _, err := callService(cfg, http.MethodGet, "/api/system/tailscale", nil, 3*time.Second)
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return st, fmt.Errorf("unexpected answer from the service: %w", err)
	}
	return st, nil
}

// syncTailscaleWithRunningServer sends the Tailscale settings to the
// running service (which saves them and restarts its node) and returns the
// hostname the service saved. errServiceDown means the settings are only in
// the config file and apply when the service starts.
func syncTailscaleWithRunningServer(cfg *Config, resetNode bool) (string, error) {
	defer invalidateTailscaleCache()
	data, _, err := callService(cfg, http.MethodPost, "/api/system/tailscale", map[string]any{
		"auth_key":   cfg.TailscaleAuthKey,
		"enabled":    cfg.TailscaleEnabled,
		"hostname":   cfg.TailscaleHostname,
		"https":      cfg.TailscaleHTTPS,
		"reset_node": resetNode,
	}, 15*time.Second)
	if err != nil {
		return "", err
	}
	var resp struct {
		Hostname string `json:"hostname"`
	}
	_ = json.Unmarshal(data, &resp)
	return resp.Hostname, nil
}

// ---------------------------------------------------------------------------
// The submenu
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// [2] Log in with a QR code or web link
// ---------------------------------------------------------------------------

func startServiceLogin(cfg *Config, force bool) error {
	_, _, err := callService(cfg, http.MethodPost, "/api/system/tailscale/login", map[string]bool{"force": force}, 30*time.Second)
	return err
}

// openURLInBrowser opens url with the desktop's opener and reports failure
// (it waits for xdg-open, which exits non-zero when nothing could open it).
func openURLInBrowser(url string) error {
	check := checkDesktopEnvironmentWithBrowser()
	if !check.Available {
		return errors.New(strings.SplitN(check.Reason, "\n", 2)[0])
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, check.Opener, append(append([]string{}, check.Args...), url)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

// ---------------------------------------------------------------------------
// [3] Auth key, [4] device name, [6] forget this device, dashboard [16] reset all
// ---------------------------------------------------------------------------
