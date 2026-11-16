package system

// What the dashboard shows about the service, read once per refresh.

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
)

// Action names, used to ask NeedsSudo and to tag the dashboard's tasks.
const (
	ActStart       = "start"
	ActStop        = "stop"
	ActRestart     = "restart"
	ActBoot        = "boot"
	ActFirewall    = "firewall"
	ActStopForExit = "stop_for_exit"
)

// ServiceState is the service as the dashboard sees it.
type ServiceState struct {
	Online bool          // CloudVault answers on its listen address
	Unit   ServiceStatus // what systemd says
	Uptime string        // how long the service has run, or "Offline"

	Listen    string // the configured listen address
	Port      string // its port
	OnNetwork bool   // it listens on more than this computer
	Firewall  FirewallState
	LAN       []string // local-network URLs of the web app

	StorageDir     string // the resolved storage folder
	StorageProblem string // why the storage folder cannot hold files ("" = fine)

	// Pending lists the saved settings the running server does not use yet
	// (they wait for a restart). Unknown is never reported as pending.
	Pending Pending

	// NeedsSudo says which actions (Act*) need administrator rights now.
	NeedsSudo map[string]bool

	// Desktop: a graphical session, so a browser can be opened.
	Desktop bool
}

// Pending marks the restart-applied settings whose saved value differs from
// what the running server uses.
type Pending struct {
	StorageLimit bool
	DiskReserve  bool
	Junk         bool
	Webapp       bool
	Transcode    bool
	Workers      bool
}

// Any reports whether any setting waits for a restart.
func (p Pending) Any() bool {
	return p.StorageLimit || p.DiskReserve || p.Junk || p.Webapp || p.Transcode || p.Workers
}

// ReadServiceState probes the service, the firewall and the storage folder.
func ReadServiceState(ctx context.Context, cfg config.Config) ServiceState {
	unit := serviceStatus()
	port := ListenPort(cfg.ListenAddr)
	storageDir := config.ResolveStorageDir(cfg.StorageDir)
	st := ServiceState{
		Online:         serviceOnline(cfg.ListenAddr),
		Unit:           unit,
		Listen:         cfg.ListenAddr,
		Port:           port,
		OnNetwork:      ListensOnNetwork(cfg.ListenAddr),
		Firewall:       ReadFirewall(port),
		LAN:            LANWebURLs(cfg.ListenAddr),
		StorageDir:     storageDir,
		StorageProblem: storageProblem(cfg.StorageDir),
		Desktop:        hasGraphicalSession(),
		NeedsSudo: map[string]bool{
			ActStart: true, ActStop: true, ActBoot: true, ActFirewall: true, ActStopForExit: true,
			ActRestart: !canSelfRestart(unit),
		},
	}
	st.Uptime = processUptime(unit.PID, st.Online || unit.Active, unit.ActiveEnter)
	if st.Online {
		st.Pending = readPending(ctx, cfg)
	}
	return st
}

// readPending asks the running server which settings it uses (a local-only
// endpoint). A server that does not answer, is too old to know the endpoint
// or refuses the password leaves everything not pending.
func readPending(ctx context.Context, cfg config.Config) Pending {
	data, status, err := localapi.CallFor(ctx, 5*time.Second, cfg, http.MethodGet, "/api/system/settings", nil)
	if err != nil || status != http.StatusOK {
		return Pending{}
	}
	var a struct {
		StorageLimitMB    int64  `json:"storage_limit_mb"`
		DiskReserveMB     int64  `json:"disk_reserve_mb"`
		IgnoreOSJunk      bool   `json:"ignore_os_junk"`
		WebappEnabled     bool   `json:"webapp_enabled"`
		HardwareAccel     string `json:"hardware_accel"`
		UploadWorkers     int    `json:"upload_workers"`
		UploadWorkersMode string `json:"upload_workers_mode"`
	}
	if json.Unmarshal(data, &a) != nil {
		return Pending{}
	}
	workers := a.UploadWorkers != config.NormalizeUploadWorkers(cfg.UploadWorkers)
	if a.UploadWorkersMode != "" && cfg.UploadWorkersMode != "" && a.UploadWorkersMode != cfg.UploadWorkersMode {
		workers = true
	}
	return Pending{
		StorageLimit: a.StorageLimitMB != cfg.StorageLimitMB,
		DiskReserve:  a.DiskReserveMB != cfg.DiskReserveMB,
		Junk:         a.IgnoreOSJunk != cfg.IgnoreOSJunk,
		Webapp:       a.WebappEnabled != cfg.WebappEnabled,
		Transcode:    a.HardwareAccel != config.NormalizeHardwareAccel(cfg.HardwareAccel),
		Workers:      workers,
	}
}

// storageProblem says in a few words why dir cannot hold files ("" = fine).
func storageProblem(dir string) string {
	if strings.TrimSpace(dir) == "" {
		return "not set"
	}
	resolved := config.ResolveStorageDir(dir)
	st, err := os.Stat(resolved)
	switch {
	case os.IsNotExist(err):
		return "folder missing"
	case err != nil:
		return "cannot be read"
	case !st.IsDir():
		return "not a folder"
	case syscall.Access(resolved, 2) != nil: // W_OK
		return "not writable"
	}
	return ""
}
