package system

// What the dashboard shows about the service, read once per refresh.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
	"cloudvault/internal/release"
)

// Action names, used to ask NeedsSudo and to tag the dashboard's tasks.
const (
	ActStart       = "start"
	ActStop        = "stop"
	ActRestart     = "restart"
	ActBoot        = "boot"
	ActFirewall    = "firewall"
	ActStopForExit = "stop_for_exit"
	ActFolder      = "folder"
	ActTools       = "tools"
	ActAwake       = "awake"
)

// ServiceState is the service as the dashboard sees it.
type ServiceState struct {
	Online bool          // CloudVault answers, also while a new listen address waits for a restart
	Unit   ServiceStatus // what systemd says
	Uptime string        // how long the service has run, or "Offline"

	Listen    string // the configured listen address
	Port      string // its port
	OnNetwork bool   // it listens on more than this computer
	Firewall  FirewallState
	LAN       []string // local-network URLs of the web app
	Local     string   // its URL on this computer

	StorageDir     string // the resolved storage folder
	StorageProblem string // why the storage folder cannot hold files ("" = fine)
	StorageGone    string // what to do when the folder with the files is gone ("" = it is not)

	// Pending lists the saved settings the running server does not use yet
	// (they wait for a restart). Unknown is never reported as pending.
	Pending Pending

	// NeedsSudo says which actions (Act*) need administrator rights now.
	NeedsSudo map[string]bool

	// Desktop: a graphical session, so a browser can be opened.
	Desktop bool

	Installed bool // there is a service that runs CloudVault
	AsRoot    bool // the server runs as root, or will: it is that of who installs it
	Tools     Tools
	Web       string // the version of the web app that is there, "" for none
	Awake     bool   // CloudVault keeps this computer from going to sleep
	Update    Update // whether there is a new version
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
	TrashDays    bool
	StorageDir   bool
	Listen       bool
	Password     bool
	Program      bool // another version is installed than the one that runs
	Locked       bool // all of them were reset, and the server lets nobody in
}

// Any reports whether any setting waits for a restart.
func (p Pending) Any() bool {
	return p != Pending{}
}

// ReadServiceState probes the service, the firewall and the storage folder.
func ReadServiceState(ctx context.Context, cfg config.Config) ServiceState {
	return ReadServiceStateWith(ctx, cfg, localapi.NewClient())
}

// ReadServiceStateWith probes the service, firewall, and storage folder using
// client for local IPC.
func ReadServiceStateWith(ctx context.Context, cfg config.Config, client *localapi.Client) ServiceState {
	if client == nil {
		client = localapi.NewClient()
	}
	unit := serviceStatus()
	port := ListenPort(cfg.ListenAddr)
	storageDir := config.ResolveStorageDir(cfg.StorageDir)
	sudo := DetectServiceScope() != ScopeUser
	st := ServiceState{
		Online:         serviceOnline(cfg.ListenAddr),
		Unit:           unit,
		Listen:         cfg.ListenAddr,
		Port:           port,
		OnNetwork:      ListensOnNetwork(cfg.ListenAddr),
		Firewall:       ReadFirewall(port),
		LAN:            LANWebURLs(cfg.ListenAddr),
		Local:          config.LocalWebURL(cfg.ListenAddr),
		StorageDir:     storageDir,
		StorageProblem: storageProblem(cfg.StorageDir),
		Desktop:        hasGraphicalSession(),
		Installed:      systemService() || !sudo,
		AsRoot:         geteuid() == 0 && os.Getenv("SUDO_USER") == "",
		Tools:          readTools(),
		Web:            release.InstalledWeb(),
		Awake:          fileExists(awakePath),
		Update:         ReadUpdate(cfg),
		NeedsSudo: map[string]bool{
			ActStart: sudo, ActStop: sudo, ActBoot: sudo, ActFirewall: true, ActStopForExit: sudo,
			ActRestart: sudo && !canSelfRestart(unit), ActFolder: true, ActTools: true, ActAwake: true,
		},
	}
	if err := CheckStorageFolder(cfg); err != nil {
		st.StorageGone, st.StorageProblem = capitalize(err.Error()), "no folder"
		st.NeedsSudo[ActStart], st.NeedsSudo[ActRestart] = false, false // refused: no password for that
	}
	// After a new listen address was saved nothing answers there until the
	// restart, but an active service still does over the control socket.
	if st.Online || unit.Active {
		switch running, err := client.GetSettings(ctx, cfg); {
		case err == nil:
			st.Online, st.Pending = true, pendingSettings(cfg, running)
		case errors.Is(err, localapi.ErrStalePassword):
			st.Online, st.Pending.Password = true, true
		case errors.Is(err, localapi.ErrLocked):
			st.Online, st.Pending.Locked = true, true
		}
	}
	if waitsForRestart(unit.PID) {
		st.Pending.Program, st.Update.New = true, "" // it is there already
	}
	st.Uptime = processUptime(unit.PID, st.Online || unit.Active, unit.ActiveEnter)
	return st
}

// pendingSettings compares the saved settings with those the running server
// says it uses (a). What an older server does not report is not pending; nor is
// anything when it did not answer or refused the password.
func pendingSettings(cfg config.Config, a localapi.SettingsSnapshot) Pending {
	// Automatic, the server measures the number at each start, and the saved one counts for nothing.
	workers := a.UploadWorkersMode != config.UploadWorkersModeAuto && a.UploadWorkers != config.NormalizeUploadWorkers(cfg.UploadWorkers)
	if a.UploadWorkersMode != "" && a.UploadWorkersMode != config.NormalizeUploadWorkersMode(cfg.UploadWorkersMode) {
		workers = true
	}
	return Pending{
		StorageLimit: a.StorageLimitMB != cfg.StorageLimitMB,
		DiskReserve:  a.DiskReserveMB != cfg.DiskReserveMB,
		Junk:         a.IgnoreOSJunk != cfg.IgnoreOSJunk,
		Webapp:       a.WebappEnabled != cfg.WebappEnabled,
		Transcode:    a.HardwareAccel != config.NormalizeHardwareAccel(cfg.HardwareAccel),
		Workers:      workers,
		TrashDays:    a.TrashDays != 0 && a.TrashDays != cfg.TrashDays(),
		StorageDir:   a.StorageMark != "" && namesOneFolder(cfg.StorageDir) && a.StorageMark != localapi.FolderMark(config.ResolveStorageDir(cfg.StorageDir)),
		Listen:       a.ListenAddr != "" && strings.TrimSpace(a.ListenAddr) != strings.TrimSpace(cfg.ListenAddr),
	}
}

// namesOneFolder reports whether dir means the same folder to every process. A
// relative one depends on where each was started, so it cannot be compared.
func namesOneFolder(dir string) bool { return filepath.IsAbs(dir) || strings.HasPrefix(dir, "~") }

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
