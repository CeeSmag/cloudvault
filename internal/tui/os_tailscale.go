package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"
)

// Dashboard → [6] Remote Access (Tailscale). The server process owns the Tailscale node,
// so every action goes through its local API (/api/system/tailscale*); the
// dashboard only shows the result. Changes made while the service is stopped
// are saved and apply when it starts.

// tsServiceStatus is GET /api/system/tailscale.
type tsServiceStatus struct {
	Enabled          bool     `json:"enabled"`
	Connected        bool     `json:"connected"`
	IP               string   `json:"ip"`
	MagicDNS         string   `json:"magic_dns"`
	ServeURL         string   `json:"serve_url"`
	AuthURL          string   `json:"auth_url"`
	Hostname         string   `json:"hostname"`
	HTTPSEnabled     bool     `json:"https_enabled"`
	HasAuthKey       bool     `json:"has_auth_key"`
	BackendState     string   `json:"backend_state"`
	LoginName        string   `json:"login_name"`
	Tailnet          string   `json:"tailnet"`
	PeersCount       int      `json:"peers_count"`
	PeersList        []string `json:"peers_list"`
	ActivePeersCount int      `json:"active_peers_count"`
	ActivePeersList  []string `json:"active_peers_list"`
	LoginActive      bool     `json:"login_active"`
	LoginError       string   `json:"login_error"`
	LoginMethod      string   `json:"login_method"`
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

// TailscaleLiveInfo represents the live state of Tailscale.
type TailscaleLiveInfo struct {
	Connected        bool
	IP               string
	MagicDNS         string
	ServeURL         string
	ServeActive      bool
	AuthURL          string
	PeersCount       int
	PeersList        []string
	ActivePeersCount int
	ActivePeersList  []string

	BackendState string // Running, NeedsLogin, NeedsMachineAuth, Starting, Stopped
	LoginName    string // account the node is logged in as
	Tailnet      string // name of the tailnet
}

func getTailscaleLiveInfo() TailscaleLiveInfo {
	info := TailscaleLiveInfo{
		IP:              "Not connected",
		MagicDNS:        "Not configured",
		PeersList:       []string{},
		ActivePeersList: []string{},
	}

	cfg := loadConfig()

	// 1. Query running local CloudVault server for embedded Tailscale status
	if data, status, err := callService(cfg, http.MethodGet, "/api/system/tailscale", nil, 500*time.Millisecond); err == nil && status == http.StatusOK {
		var tsData struct {
			Enabled          bool     `json:"enabled"`
			Connected        bool     `json:"connected"`
			IP               string   `json:"ip"`
			MagicDNS         string   `json:"magic_dns"`
			ServeURL         string   `json:"serve_url"`
			ServeActive      bool     `json:"serve_active"`
			AuthURL          string   `json:"auth_url"`
			Hostname         string   `json:"hostname"`
			HTTPSEnabled     bool     `json:"https_enabled"`
			BackendState     string   `json:"backend_state"`
			LoginName        string   `json:"login_name"`
			Tailnet          string   `json:"tailnet"`
			PeersCount       int      `json:"peers_count"`
			PeersList        []string `json:"peers_list"`
			ActivePeersCount int      `json:"active_peers_count"`
			ActivePeersList  []string `json:"active_peers_list"`
		}
		if json.Unmarshal(data, &tsData) == nil && (tsData.Enabled || tsData.Connected) {
			info.Connected = tsData.Connected
			info.IP = tsData.IP
			if info.IP == "" {
				if tsData.Connected {
					info.IP = "Connected"
				} else {
					info.IP = "Connecting..."
				}
			}
			info.MagicDNS = tsData.MagicDNS
			info.ServeURL = tsData.ServeURL
			info.ServeActive = tsData.ServeActive
			info.AuthURL = tsData.AuthURL
			info.BackendState = tsData.BackendState
			info.LoginName = tsData.LoginName
			info.Tailnet = tsData.Tailnet
			info.PeersCount = tsData.PeersCount
			if tsData.PeersList != nil {
				info.PeersList = tsData.PeersList
			}
			info.ActivePeersCount = tsData.ActivePeersCount
			if tsData.ActivePeersList != nil {
				info.ActivePeersList = tsData.ActivePeersList
			}
			return info
		}
	}

	// 3. If embedded Tailscale is enabled in config but server is stopped
	if cfg.TailscaleEnabled || cfg.TailscaleAuthKey != "" {
		info.Connected = false
		info.IP = "Daemon stopped"
		info.MagicDNS = cfg.TailscaleHostname
		if cfg.TailscaleHTTPS {
			info.ServeURL = "https://" + cfg.TailscaleHostname
		} else {
			info.ServeURL = "http://" + cfg.TailscaleHostname
		}
		return info
	}

	// 4. Fallback to host OS Tailscale if installed
	if _, err := exec.LookPath("tailscale"); err != nil {
		info.IP = "Disabled (tsnet)"
		info.MagicDNS = "Set up with [6] Remote Access"
		return info
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "tailscale", "status", "--json")
	out, err := cmd.Output()
	if err != nil {
		return info
	}

	var raw struct {
		BackendState string   `json:"BackendState"`
		CertDomains  []string `json:"CertDomains"`
		TailscaleIPs []string `json:"TailscaleIPs"`
		Self         struct {
			HostName string `json:"HostName"`
			DNSName  string `json:"DNSName"`
			Online   bool   `json:"Online"`
		} `json:"Self"`
		Peer map[string]struct {
			HostName string `json:"HostName"`
			DNSName  string `json:"DNSName"`
			Online   bool   `json:"Online"`
			Active   bool   `json:"Active"`
		} `json:"Peer"`
	}

	if err := json.Unmarshal(out, &raw); err != nil {
		return info
	}

	info.Connected = raw.BackendState == "Running"
	if len(raw.TailscaleIPs) > 0 {
		info.IP = raw.TailscaleIPs[0]
	}
	if raw.Self.DNSName != "" {
		info.MagicDNS = strings.TrimSuffix(raw.Self.DNSName, ".")
	}

	if len(raw.CertDomains) > 0 && raw.CertDomains[0] != "" {
		info.ServeURL = "https://" + raw.CertDomains[0]
	} else if info.MagicDNS != "" {
		info.ServeURL = "https://" + info.MagicDNS
	}

	// Check tailscale serve status
	serveOut, err := exec.CommandContext(ctx, "tailscale", "serve", "status").Output()
	if err == nil && strings.Contains(string(serveOut), "proxy") {
		info.ServeActive = true
		lines := strings.Split(string(serveOut), "\n")
		for _, l := range lines {
			if strings.HasPrefix(strings.TrimSpace(l), "https://") {
				parts := strings.Fields(l)
				if len(parts) > 0 {
					info.ServeURL = parts[0]
				}
			}
		}
	}

	selfHost := raw.Self.HostName
	if selfHost == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			selfHost = h
		} else {
			selfHost = "localhost"
		}
	}
	info.PeersList = append(info.PeersList, fmt.Sprintf("%s [This PC]", selfHost))

	activePeers := 1
	var otherPeers []string
	var activePeersList []string
	for _, p := range raw.Peer {
		name := p.HostName
		if name == "" || name == "localhost" {
			dns := strings.TrimSuffix(p.DNSName, ".")
			parts := strings.Split(dns, ".")
			if len(parts) > 0 && parts[0] != "" {
				name = parts[0]
			}
		}
		if p.Active {
			activePeersList = append(activePeersList, name)
		}
		if p.Online {
			activePeers++
			otherPeers = append(otherPeers, fmt.Sprintf("%s [Online]", name))
		} else {
			otherPeers = append(otherPeers, fmt.Sprintf("%s [Offline]", name))
		}
	}
	sort.Strings(activePeersList)
	sort.Strings(otherPeers)
	info.PeersList = append(info.PeersList, otherPeers...)
	info.PeersCount = activePeers
	info.ActivePeersCount = len(activePeersList)
	info.ActivePeersList = activePeersList

	return info
}

var (
	tsCacheMu   sync.Mutex
	cachedTS    TailscaleLiveInfo
	lastTSCheck time.Time
)

func getTailscaleLiveInfoCached() TailscaleLiveInfo {
	tsCacheMu.Lock()
	defer tsCacheMu.Unlock()
	if time.Since(lastTSCheck) < 3*time.Second && !lastTSCheck.IsZero() {
		return cachedTS
	}
	cachedTS = getTailscaleLiveInfo()
	lastTSCheck = time.Now()
	return cachedTS
}

func invalidateTailscaleCache() {
	tsCacheMu.Lock()
	lastTSCheck = time.Time{}
	tsCacheMu.Unlock()
}

func isTailscaledEnabled() bool {
	cfg := loadConfig()
	return cfg.TailscaleEnabled
}
