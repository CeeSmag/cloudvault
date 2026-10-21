package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// TailscaleLiveInfo represents the live state of Tailscale.
type TailscaleLiveInfo struct {
	Connected   bool
	IP          string
	MagicDNS    string
	ServeURL    string
	ServeActive bool
	AuthURL     string
	PeersCount  int
	PeersList   []string

	BackendState string // Running, NeedsLogin, NeedsMachineAuth, Starting, Stopped
	LoginName    string // account the node is logged in as
	Tailnet      string // name of the tailnet
}

func getTailscaleLiveInfo() TailscaleLiveInfo {
	info := TailscaleLiveInfo{
		IP:        "Not connected",
		MagicDNS:  "Not configured",
		PeersList: []string{},
	}

	cfg := loadConfig()

	// 1. Query running local CloudVault server for embedded Tailscale status
	if data, status, err := callService(cfg, http.MethodGet, "/api/system/tailscale", nil, 500*time.Millisecond); err == nil && status == http.StatusOK {
		var tsData struct {
			Enabled      bool   `json:"enabled"`
			Connected    bool   `json:"connected"`
			IP           string `json:"ip"`
			MagicDNS     string `json:"magic_dns"`
			ServeURL     string `json:"serve_url"`
			ServeActive  bool   `json:"serve_active"`
			AuthURL      string `json:"auth_url"`
			Hostname     string `json:"hostname"`
			HTTPSEnabled bool   `json:"https_enabled"`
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
			info.PeersList = append(info.PeersList, fmt.Sprintf("%s [Embedded]", tsData.Hostname))
			info.PeersCount = 1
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
	serveOut, err := exec.Command("tailscale", "serve", "status").Output()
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
	for _, p := range raw.Peer {
		name := p.HostName
		if name == "" || name == "localhost" {
			dns := strings.TrimSuffix(p.DNSName, ".")
			parts := strings.Split(dns, ".")
			if len(parts) > 0 && parts[0] != "" {
				name = parts[0]
			}
		}
		if p.Online {
			activePeers++
			info.PeersList = append(info.PeersList, fmt.Sprintf("%s [Online]", name))
		} else {
			info.PeersList = append(info.PeersList, fmt.Sprintf("%s [Offline]", name))
		}
	}
	info.PeersCount = activePeers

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
