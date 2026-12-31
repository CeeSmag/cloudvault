package localapi

// Shared JSON wire DTOs for CloudVault's local-only /api/system/* IPC
// contract between the server daemon (internal/api) and dashboard adapters.

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
)

// SettingsSnapshot is GET /api/system/settings: what the running server uses.
// An older server leaves out what it does not know, which is not a value: 0 for
// TrashDays, "" for ListenAddr and StorageMark.
type SettingsSnapshot struct {
	StorageLimitMB    int64  `json:"storage_limit_mb"`
	DiskReserveMB     int64  `json:"disk_reserve_mb"`
	IgnoreOSJunk      bool   `json:"ignore_os_junk"`
	WebappEnabled     bool   `json:"webapp_enabled"`
	HardwareAccel     string `json:"hardware_accel"`
	UploadWorkers     int    `json:"upload_workers"`
	UploadWorkersMode string `json:"upload_workers_mode"`
	TrashDays         int    `json:"trash_ttl_days,omitempty"`
	ListenAddr        string `json:"listen_addr,omitempty"`
	StorageMark       string `json:"storage_mark,omitempty"` // FolderMark of the storage folder
}

// FolderMark tells folders apart without naming them: an answer of the server
// never holds a path of this computer.
func FolderMark(dir string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(dir)))
	return hex.EncodeToString(sum[:8])
}

// SettingsUpdate is POST /api/system/settings.
type SettingsUpdate struct {
	WebappEnabled *bool `json:"webapp_enabled,omitempty"`
	TrashDays     *int  `json:"trash_ttl_days,omitempty"`
}

// TailscaleStatus is GET /api/system/tailscale.
type TailscaleStatus struct {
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

// LoggedIn reports whether the embedded Tailscale node is running. Older
// services without backend_state report only connected.
func (s TailscaleStatus) LoggedIn() bool {
	return s.BackendState == "Running" || (s.BackendState == "" && s.Connected)
}

// TailscaleUpdate is POST /api/system/tailscale.
type TailscaleUpdate struct {
	AuthKey   *string `json:"auth_key,omitempty"`
	Enabled   *bool   `json:"enabled,omitempty"`
	Hostname  *string `json:"hostname,omitempty"`
	HTTPS     *bool   `json:"https,omitempty"`
	ResetNode bool    `json:"reset_node,omitempty"`
}

// TailscaleUpdateResponse is the response of POST /api/system/tailscale.
type TailscaleUpdateResponse struct {
	Success   bool   `json:"success"`
	Enabled   bool   `json:"enabled"`
	Connected bool   `json:"connected"`
	IP        string `json:"ip"`
	MagicDNS  string `json:"magic_dns"`
	ServeURL  string `json:"serve_url"`
	Hostname  string `json:"hostname"`
}

// TailscaleLoginRequest is POST /api/system/tailscale/login.
type TailscaleLoginRequest struct {
	Force      bool `json:"force,omitempty"`
	Cancel     bool `json:"cancel,omitempty"`
	OpenedLink bool `json:"opened_link,omitempty"`
}

// DebugToggleRequest is POST /api/system/debug.
type DebugToggleRequest struct {
	Verbose *bool `json:"verbose,omitempty"`
}
