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
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
)

// ServiceStatus is GET /api/system/tailscale, shared with localapi.
type ServiceStatus = localapi.TailscaleStatus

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

var qrCache struct {
	sync.Mutex
	url   string
	lines []string
}

func cachedRenderQR(url string) ([]string, error) {
	qrCache.Lock()
	if qrCache.url == url && len(qrCache.lines) > 0 {
		out := append([]string(nil), qrCache.lines...)
		qrCache.Unlock()
		return out, nil
	}
	qrCache.Unlock()

	lines, err := RenderQR(url)
	if err != nil {
		return nil, err
	}
	qrCache.Lock()
	qrCache.url = url
	qrCache.lines = append([]string(nil), lines...)
	qrCache.Unlock()
	return lines, nil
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
	return ReadWith(ctx, cfg, localapi.NewClient())
}

// ReadWith queries the running server using client and merges the saved settings.
func ReadWith(ctx context.Context, cfg config.Config, client *localapi.Client) Status {
	if client == nil {
		client = localapi.NewClient()
	}
	st := Status{
		Enabled:   cfg.TailscaleEnabled,
		HTTPS:     cfg.TailscaleHTTPS,
		Hostname:  cfg.TailscaleHostname,
		KeySaved:  cfg.TailscaleAuthKey != "",
		KeyMasked: maskKey(cfg.TailscaleAuthKey),
	}
	svc, err := client.GetTailscale(ctx, cfg)
	if err == nil {
		st.Service = svc
	} else {
		st.Err = err.Error()
		st.StalePassword = errors.Is(err, localapi.ErrStalePassword)
	}
	st.LoggedIn = err == nil && st.Service.LoggedIn()
	if st.LoggedIn {
		st.LoginMethod = loginMethodText(st.Service.LoginMethod, st.Service.HasAuthKey)
	}
	if err == nil && st.Service.AuthURL != "" {
		if qr, qerr := cachedRenderQR(st.Service.AuthURL); qerr == nil {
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
	if !statusCache.at.IsZero() && time.Since(statusCache.at) < 3*time.Second {
		cached := statusCache.mesh
		statusCache.Unlock()
		return cached
	}
	statusCache.Unlock()

	fresh := hostMesh(ctx)
	statusCache.Lock()
	statusCache.mesh, statusCache.at = fresh, time.Now()
	statusCache.Unlock()
	return fresh
}

// hostTailscale runs the host's tailscale command (a variable so tests never
// run it).
var hostTailscale = func(ctx context.Context, args ...string) ([]byte, error) {
	if _, err := exec.LookPath("tailscale"); err != nil {
		return nil, fmt.Errorf("finding the tailscale command: %w", err)
	}
	return exec.CommandContext(ctx, "tailscale", args...).Output()
}

type hostTailscaleJSON struct {
	BackendState string   `json:"BackendState"`
	CertDomains  []string `json:"CertDomains"`
	TailscaleIPs []string `json:"TailscaleIPs"`
	Self         struct {
		HostName string `json:"HostName"`
		DNSName  string `json:"DNSName"`
	} `json:"Self"`
	Peer map[string]hostTailscalePeer `json:"Peer"`
}

type hostTailscalePeer struct {
	HostName string `json:"HostName"`
	DNSName  string `json:"DNSName"`
	Online   bool   `json:"Online"`
	Active   bool   `json:"Active"`
}

// hostMesh reads the host's own Tailscale (not CloudVault's node).
func hostMesh(ctx context.Context) Mesh {
	m := Mesh{IP: "Disabled (tsnet)", MagicDNS: "Set up in Remote Access"}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := hostTailscale(ctx, "status", "--json")
	if err != nil {
		return m
	}
	var raw hostTailscaleJSON
	if err := json.Unmarshal(out, &raw); err != nil {
		return m
	}
	m = meshFromHostJSON(raw)
	applyHostServeStatus(ctx, &m)
	populateHostMeshPeers(&m, raw.Self.HostName, raw.Peer)
	return m
}

func meshFromHostJSON(raw hostTailscaleJSON) Mesh {
	m := Mesh{IP: "Not connected", MagicDNS: "Not configured", Connected: raw.BackendState == StateRunning}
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
	return m
}

func applyHostServeStatus(ctx context.Context, m *Mesh) {
	serve, err := hostTailscale(ctx, "serve", "status")
	if err != nil || !strings.Contains(string(serve), "proxy") {
		return
	}
	m.ServeActive = true
	for _, l := range strings.Split(string(serve), "\n") {
		if f := strings.Fields(l); len(f) > 0 && strings.HasPrefix(f[0], "https://") {
			m.ServeURL = f[0]
		}
	}
}

func populateHostMeshPeers(m *Mesh, selfName string, peers map[string]hostTailscalePeer) {
	if selfName == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			selfName = h
		} else {
			selfName = "localhost"
		}
	}
	m.PeersList = []string{selfName + " [This PC]"}
	online := 1
	var others, active []string
	for _, p := range peers {
		name := peerDisplayName(p.HostName, p.DNSName)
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
