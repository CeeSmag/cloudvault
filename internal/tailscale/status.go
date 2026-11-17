package tailscale

// What the dashboard shows about remote access, and its Tailscale actions.
// The server process owns the embedded node, so status and actions go
// through its local API (/api/system/tailscale*); changes made while the
// service is stopped are saved and apply when it starts. When neither the
// server nor the saved settings know anything, the host's own `tailscale`
// command is asked as a last resort.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
)

// ServiceStatus is GET /api/system/tailscale.
type ServiceStatus struct {
	Enabled          bool     `json:"enabled"`
	Connected        bool     `json:"connected"`
	IP               string   `json:"ip"`
	MagicDNS         string   `json:"magic_dns"`
	ServeURL         string   `json:"serve_url"`
	ServeActive      bool     `json:"serve_active"`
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
	RatesReady       bool     `json:"rates_ready"`
	RxRate           float64  `json:"rx_rate"` // inbound bytes/sec from peers
	TxRate           float64  `json:"tx_rate"` // outbound bytes/sec to peers
}

// LoggedIn reports whether the node runs. A service from before
// backend_state existed only reports "connected", which means the same.
func (s ServiceStatus) LoggedIn() bool {
	return s.BackendState == StateRunning || (s.BackendState == "" && s.Connected)
}

// Mesh is the remote-access summary the Monitor tab shows.
type Mesh struct {
	Connected        bool
	IP               string
	MagicDNS         string
	ServeURL         string
	ServeActive      bool
	PeersCount       int
	PeersList        []string
	ActivePeersCount int
	ActivePeersList  []string
}

// Status is everything the dashboard shows about remote access.
type Status struct {
	// Service is what the running server reports; Err says why it is not
	// available (the service is not running, it refused the password...).
	Service ServiceStatus
	Err     string
	// StalePassword: the server refused the dashboard's password, so it
	// still uses an older master password.
	StalePassword bool

	Mesh Mesh

	// The saved settings.
	Enabled   bool
	HTTPS     bool
	Hostname  string
	KeySaved  bool
	KeyMasked string // the saved auth key with its middle hidden

	LoggedIn    bool
	LoginMethod string   // how the server logged in, in words
	QR          []string // the login link as a QR code, nil when there is none
}

// statusCache keeps the fallback probe (the host's tailscale command) from
// running on every refresh.
var statusCache struct {
	sync.Mutex
	mesh Mesh
	at   time.Time
}

// Invalidate makes the next Read ask the host's tailscale command again.
func Invalidate() {
	statusCache.Lock()
	statusCache.at = time.Time{}
	statusCache.Unlock()
}

// Read asks the running server for the node's state and adds the saved
// settings.
func Read(ctx context.Context, cfg config.Config) Status {
	st := Status{
		Enabled:   cfg.TailscaleEnabled,
		HTTPS:     cfg.TailscaleHTTPS,
		Hostname:  cfg.TailscaleHostname,
		KeySaved:  cfg.TailscaleAuthKey != "",
		KeyMasked: maskKey(cfg.TailscaleAuthKey),
	}
	data, status, err := localapi.CallFor(ctx, 3*time.Second, cfg, http.MethodGet, "/api/system/tailscale", nil)
	if err == nil && status == http.StatusOK {
		if jerr := json.Unmarshal(data, &st.Service); jerr != nil {
			err = fmt.Errorf("unexpected answer from the service: %w", jerr)
		}
	}
	if err != nil {
		st.Err = err.Error()
		st.StalePassword = errors.Is(err, localapi.ErrStalePassword)
	}
	st.LoggedIn = err == nil && st.Service.LoggedIn()
	if st.LoggedIn {
		st.LoginMethod = loginMethodText(st.Service.LoginMethod, st.Service.HasAuthKey)
	}
	if err == nil && st.Service.AuthURL != "" {
		if qr, qerr := RenderQR(st.Service.AuthURL); qerr == nil {
			st.QR = qr
		}
	}
	st.Mesh = mesh(ctx, cfg, st.Service, err == nil)
	return st
}

// mesh summarises remote access: from the server when it answered, from the
// saved settings when it is stopped, and from the host's tailscale command
// when CloudVault's own node is off.
func mesh(ctx context.Context, cfg config.Config, s ServiceStatus, answered bool) Mesh {
	if answered && (s.Enabled || s.Connected) {
		m := Mesh{
			Connected: s.Connected, IP: s.IP, MagicDNS: s.MagicDNS, ServeURL: s.ServeURL, ServeActive: s.ServeActive,
			PeersCount: s.PeersCount, PeersList: s.PeersList,
			ActivePeersCount: s.ActivePeersCount, ActivePeersList: s.ActivePeersList,
		}
		if m.IP == "" {
			m.IP = "Connecting..."
			if s.Connected {
				m.IP = "Connected"
			}
		}
		return m
	}
	if cfg.TailscaleEnabled || cfg.TailscaleAuthKey != "" {
		scheme := "http://"
		if cfg.TailscaleHTTPS {
			scheme = "https://"
		}
		return Mesh{IP: "Daemon stopped", MagicDNS: cfg.TailscaleHostname, ServeURL: scheme + cfg.TailscaleHostname}
	}
	statusCache.Lock()
	defer statusCache.Unlock()
	if !statusCache.at.IsZero() && time.Since(statusCache.at) < 3*time.Second {
		return statusCache.mesh
	}
	statusCache.mesh, statusCache.at = hostMesh(ctx), time.Now()
	return statusCache.mesh
}

// hostTailscale runs the host's tailscale command (a variable so tests never
// run it).
var hostTailscale = func(ctx context.Context, args ...string) ([]byte, error) {
	if _, err := exec.LookPath("tailscale"); err != nil {
		return nil, fmt.Errorf("finding the tailscale command: %w", err)
	}
	return exec.CommandContext(ctx, "tailscale", args...).Output()
}

// hostMesh reads the host's own Tailscale (not CloudVault's node).
func hostMesh(ctx context.Context) Mesh {
	m := Mesh{IP: "Disabled (tsnet)", MagicDNS: "Set up with [6] Remote Access"}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := hostTailscale(ctx, "status", "--json")
	if err != nil {
		return m
	}
	var raw struct {
		BackendState string   `json:"BackendState"`
		CertDomains  []string `json:"CertDomains"`
		TailscaleIPs []string `json:"TailscaleIPs"`
		Self         struct {
			HostName string `json:"HostName"`
			DNSName  string `json:"DNSName"`
		} `json:"Self"`
		Peer map[string]struct {
			HostName string `json:"HostName"`
			DNSName  string `json:"DNSName"`
			Online   bool   `json:"Online"`
			Active   bool   `json:"Active"`
		} `json:"Peer"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return m
	}
	m = Mesh{IP: "Not connected", MagicDNS: "Not configured", Connected: raw.BackendState == StateRunning}
	if len(raw.TailscaleIPs) > 0 {
		m.IP = raw.TailscaleIPs[0]
	}
	if raw.Self.DNSName != "" {
		m.MagicDNS = strings.TrimSuffix(raw.Self.DNSName, ".")
	}
	switch {
	case len(raw.CertDomains) > 0 && raw.CertDomains[0] != "":
		m.ServeURL = "https://" + raw.CertDomains[0]
	case m.MagicDNS != "":
		m.ServeURL = "https://" + m.MagicDNS
	}
	if serve, err := hostTailscale(ctx, "serve", "status"); err == nil && strings.Contains(string(serve), "proxy") {
		m.ServeActive = true
		for _, l := range strings.Split(string(serve), "\n") {
			if f := strings.Fields(l); len(f) > 0 && strings.HasPrefix(f[0], "https://") {
				m.ServeURL = f[0]
			}
		}
	}

	self := raw.Self.HostName
	if self == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			self = h
		} else {
			self = "localhost"
		}
	}
	m.PeersList = []string{self + " [This PC]"}
	online := 1
	var others, active []string
	for _, p := range raw.Peer {
		name := p.HostName
		if name == "" || name == "localhost" {
			if first, _, _ := strings.Cut(strings.TrimSuffix(p.DNSName, "."), "."); first != "" {
				name = first
			}
		}
		if p.Active {
			active = append(active, name)
		}
		if p.Online {
			online++
			others = append(others, name+" [Online]")
		} else {
			others = append(others, name+" [Offline]")
		}
	}
	sort.Strings(active)
	sort.Strings(others)
	m.PeersList = append(m.PeersList, others...)
	m.PeersCount, m.ActivePeersCount, m.ActivePeersList = online, len(active), active
	return m
}

// loginMethodText describes how the server logged in. Tailscale does not tell
// whether a link was scanned as a QR code or opened, so those share a label.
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

// maskKey hides the middle of an auth key: "tskey-au******abcd".
func maskKey(key string) string {
	switch {
	case key == "":
		return ""
	case len(key) <= 12:
		return strings.Repeat("*", len(key))
	}
	return key[:8] + strings.Repeat("*", 6) + key[len(key)-4:]
}
