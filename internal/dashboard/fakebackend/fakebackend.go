// Package fakebackend is a stand-in for the services the dashboard calls,
// for tests: it records every call, answers from fields the test sets, and
// never touches the real system. It also builds a snapshot of a typical
// machine.
package fakebackend

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"cloudvault/internal/dashboard"
	"cloudvault/internal/diag"
	"cloudvault/internal/release"
	"cloudvault/internal/system"
	"cloudvault/internal/tailscale"
)

// Backend implements the dashboard's Service, Tailscale, Diag and Settings,
// recording the calls.
type Backend struct {
	mu sync.Mutex

	calls []string
	snap  dashboard.Snapshot

	// Fail makes the named calls fail with this error ("restart", ...).
	Fail map[string]error
	// During runs while a call is under way, with its name. Optional.
	During func(name string)
	// SudoOK is what SudoReady answers.
	SudoOK bool
	// Places are what StoragePlaces answers.
	Places []system.Place
	// Wanted is whether a Diagnostics screen wants the probes.
	Wanted bool
	wants  int
}

// errFailed is the default error of a call the test made fail.
var errFailed = errors.New("failed on purpose")

// New is a backend with a typical snapshot: a running service, a set
// password, Tailscale off.
func New() *Backend {
	return &Backend{snap: Typical(), Fail: map[string]error{}}
}

// Deps wires the dashboard to b.
func (b *Backend) Deps() dashboard.Deps {
	return dashboard.Deps{Service: b, Tailscale: b, Diag: b, Settings: b, Read: b.Read}
}

// Read returns the snapshot.
func (b *Backend) Read(context.Context) (dashboard.Snapshot, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.snap, b.Fail["read"]
}

// Update changes the snapshot the next poll returns.
func (b *Backend) Update(f func(*dashboard.Snapshot)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	f(&b.snap)
}

// Calls lists the calls made so far, such as "restart" or "set_listen 127.0.0.1:2".
func (b *Backend) Calls() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.calls...)
}

// Called reports whether a call starting with prefix was made.
func (b *Backend) Called(prefix string) bool {
	for _, c := range b.Calls() {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

// do records a call and answers it.
func (b *Backend) do(name, arg, msg string) (string, error) {
	if b.During != nil {
		b.During(name)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	call := name
	if arg != "" {
		call += " " + arg
	}
	b.calls = append(b.calls, call)
	if err, ok := b.Fail[name]; ok {
		if err == nil {
			err = errFailed
		}
		return "", err
	}
	return msg, nil
}

// Service.

func (b *Backend) Start(context.Context) (string, error) { return b.do("start", "", "Started.") }
func (b *Backend) Stop(context.Context) (string, error)  { return b.do("stop", "", "Stopped.") }
func (b *Backend) StopForExit(context.Context) (string, error) {
	return b.do("stop_for_exit", "", "CloudVault is stopped.")
}
func (b *Backend) Restart(context.Context) (string, error) {
	return b.do("restart", "", "CloudVault restarted.")
}
func (b *Backend) SetBoot(_ context.Context, on bool) (string, error) {
	if on {
		return b.do("boot_on", "", "Startup service ON.")
	}
	return b.do("boot_off", "", "Startup service OFF.")
}
func (b *Backend) OpenWeb(context.Context) (string, error) { return b.do("open_web", "", "Opened.") }
func (b *Backend) OpenLoginLink(context.Context) (string, error) {
	return b.do("open_login_link", "", "Opened the login link.")
}
func (b *Backend) AllowPort(context.Context) (string, error) {
	return b.do("allow_port", "", "Port allowed.")
}
func (b *Backend) BlockPort(context.Context) (string, error) {
	return b.do("block_port", "", "Port blocked.")
}
func (b *Backend) SetListen(_ context.Context, v string) (string, error) {
	return b.do("set_listen", v, "Listen address set to "+v+".")
}

func (b *Backend) InstallTools(_ context.Context, t system.Tools) (string, error) {
	return b.do("install_tools", strings.Join(t.Packages, " "), "The video tools are installed.")
}
func (b *Backend) KeepAwake(_ context.Context, on bool) (string, error) {
	return b.do("keep_awake", strconv.FormatBool(on), "Sleep is changed.")
}

func (b *Backend) LookForUpdate(context.Context) (string, error) {
	return b.do("look_for_update", "", "There is no newer version than yours.")
}
func (b *Backend) InstallUpdate(_ context.Context, version string) (string, error) {
	return b.do("install_update", version, "CloudVault "+version+" is installed.")
}

// SudoReady answers SudoOK.
func (b *Backend) SudoReady() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.SudoOK
}

// SudoCommand is a harmless command the test driver records and never runs.
func (b *Backend) SudoCommand() *exec.Cmd { return exec.Command("sudo", "-v") }

// JournalCommand is a harmless command the test driver records and never runs.
func (b *Backend) JournalCommand() *exec.Cmd {
	return exec.Command("journalctl", "-u", "cloudvault", "-f")
}

// Tailscale.

func (b *Backend) Toggle(context.Context) (string, error) {
	return b.do("ts_toggle", "", "Tailscale enabled.")
}
func (b *Backend) ToggleHTTPS(context.Context) (string, error) {
	return b.do("ts_https", "", "HTTPS enabled.")
}
func (b *Backend) Login(context.Context) (string, error) { return b.do("ts_login", "", "Waiting.") }
func (b *Backend) LoginAgain(context.Context) (string, error) {
	return b.do("ts_login_again", "", "Waiting.")
}
func (b *Backend) Forget(context.Context) (string, error) { return b.do("ts_forget", "", "Forgotten.") }
func (b *Backend) SetAuthKey(_ context.Context, v string) (string, error) {
	return b.do("ts_key", v, "Auth key saved.")
}
func (b *Backend) ReplaceAuthKey(_ context.Context, v string) (string, error) {
	return b.do("ts_key_replace", v, "Auth key saved.")
}
func (b *Backend) SetName(_ context.Context, v string) (string, error) {
	return b.do("ts_name", v, "Hostname set to cloudvault-"+v+".")
}

// Diag.

// Want counts the Diagnostics screens that want the probes, as the real
// center does.
func (b *Backend) Want(on bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if on {
		b.wants++
	} else {
		b.wants = max(b.wants-1, 0)
	}
	b.Wanted = b.wants > 0
}
func (b *Backend) ToggleDebug(context.Context) (string, error) {
	return b.do("debug", "", "Verbose debug mode enabled.")
}
func (b *Backend) ExportReport(context.Context) (string, error) {
	return b.do("report", "", "Diagnostic report saved to ~/report.txt (10 bytes).")
}

// Settings.

func (b *Backend) SetPassword(_ context.Context, v string) (string, error) {
	return b.do("set_password", v, "Master password saved.")
}
func (b *Backend) SetStorageFolder(_ context.Context, v string) (string, error) {
	return b.do("set_storage_folder", v, "Storage directory set.")
}
func (b *Backend) MakeStorageFolder(_ context.Context, v string) (string, error) {
	return b.do("make_storage_folder", v, "Storage directory made and set.")
}

// StoragePlaces are Places.
func (b *Backend) StoragePlaces() []system.Place { return b.Places }
func (b *Backend) SetStorageLimit(_ context.Context, v string) (string, error) {
	return b.do("set_storage_limit", v, "Storage limit set. The server restarted and uses it now.")
}
func (b *Backend) SetDiskReserve(_ context.Context, v string) (string, error) {
	return b.do("set_disk_reserve", v, "Reserve set.")
}
func (b *Backend) SetTranscode(_ context.Context, v string) (string, error) {
	return b.do("set_transcode", v, "Video transcoding set.")
}
func (b *Backend) SetJunk(_ context.Context, v string) (string, error) {
	return b.do("set_junk", v, "Junk file filter saved.")
}
func (b *Backend) SetWebapp(_ context.Context, v string) (string, error) {
	return b.do("set_webapp", v, "Web app saved.")
}
func (b *Backend) InstallWebapp(context.Context) (string, error) {
	return b.do("install_webapp", "", "The web app is installed.")
}
func (b *Backend) RemoveWebapp(context.Context) (string, error) {
	return b.do("remove_webapp", "", "The web app is removed.")
}
func (b *Backend) SetUpdateCheck(_ context.Context, v string) (string, error) {
	return b.do("set_update_check", v, "Looking for updates saved.")
}
func (b *Backend) SetWorkers(_ context.Context, v string) (string, error) {
	return b.do("set_workers", v, "Upload workers set.")
}
func (b *Backend) SetTrashDays(_ context.Context, v string) (string, error) {
	return b.do("set_trash_days", v, "Keep Deleted Files set to "+v+" days. The server uses it now.")
}
func (b *Backend) EmptyTrash(context.Context) (string, error) {
	return b.do("empty_trash", "", "Trash emptied: 2 items deleted for good.")
}
func (b *Backend) ResetAll(context.Context) (string, error) {
	return b.do("reset_all", "", "All settings were reset.")
}

// TranscodeChoices are an integrated GPU and the CPU.
func (b *Backend) TranscodeChoices() []system.TranscodeChoice {
	return []system.TranscodeChoice{
		{ID: "amd-igpu", Name: "AMD iGPU", Detail: "The built-in graphics of AMD (VAAPI)"},
		{ID: "cpu", Name: "CPU", Detail: "The processor: works everywhere, but slower (libx264)"},
	}
}

// Typical is the snapshot of a machine with CloudVault running and set up,
// apart from Tailscale.
func Typical() dashboard.Snapshot {
	setup := system.Setup{
		Password: system.Step{State: system.StepDone, Detail: "Set"},
		Storage:  system.Step{State: system.StepDone, Detail: "~/CloudVault"},
		Server:   system.Step{State: system.StepDone, Detail: "On"},
		Boot:     system.Step{State: system.StepDone, Detail: "On"},
		Network:  system.Step{State: system.StepDone, Detail: "Open"},
		Web:      system.Step{State: system.StepDone, Detail: "Installed"},
		Tools:    system.Step{State: system.StepDone, Detail: "Installed"},
		Remote:   system.Step{State: system.StepOptional, Detail: "Off"},
		Awake:    system.Step{State: system.StepOptional, Detail: "Sleeps"},
	}
	return dashboard.Snapshot{
		Host: system.Host{
			Hostname: "cloudvault-host", OSName: "Linux", Cores: 8, Load1: 0.42,
			CPUPct: 12.5, MemTotalGB: 16, MemUsedGB: 6, MemPct: 37.5,
			RatesReady: true, RxRate: 20_000, TxRate: 5_000,
			DiskReady: true, DiskReadRate: 4096, DiskWriteRate: 8192, DiskDevices: []string{"nvme0n1"},
			Uptime: "02h 05m 10s",
		},
		Service: system.ServiceState{
			Online: true, Unit: system.ServiceStatus{Active: true, Enabled: true, PID: 4242},
			Uptime: "01h 00m 00s", Listen: "0.0.0.0:8080", Port: "8080", OnNetwork: true,
			Firewall:   system.FirewallState{Installed: true, Enabled: true, Allowed: []system.FirewallRule{{Proto: "tcp", Source: "192.0.2.0/24", Comment: "cloudvault"}}},
			LAN:        []string{"http://192.0.2.10:8080"},
			Local:      "http://127.0.0.1:8080",
			StorageDir: "/home/user/CloudVault",
			Installed:  true,
			Web:        release.Web.Version,
			Update:     system.Update{Now: "2027.1.1.1", On: true},
			NeedsSudo: map[string]bool{system.ActStart: true, system.ActStop: true, system.ActBoot: true,
				system.ActFirewall: true, system.ActStopForExit: true, system.ActFolder: true, system.ActTools: true, system.ActAwake: true},
		},
		Settings: system.SettingsState{
			ConfigFile: "~/.config/couldvault-config.json", PasswordSet: true, StorageDir: "/home/user/CloudVault",
			DiskReserveMB: 1024, TrashDays: 30, Junk: true, Webapp: true,
			TranscodeAuto: true, TranscodeName: "AMD iGPU", TranscodeID: "auto",
			WorkersAuto: true, Workers: 4, Threads: 8,
			Machine:   system.Profile{CPUThreads: 8, OptimalWorkers: 4, CeilingWorkers: 16, DriveDescription: "NVMe SSD", NetworkDesc: "Gigabit Ethernet"},
			Vault:     system.Vault{Ready: true, VaultBytes: 1 << 30, FileCount: 120, DirCount: 8, TrashBytes: 1 << 20, TrashCount: 2},
			Disk:      system.Disk{Path: "/home/user/CloudVault", Readable: true, TotalGB: 500, UsedGB: 400, FreeGB: 100, Pct: 80, UsedBytes: 400 << 30, FreeBytes: 100 << 30},
			RoomBytes: 99 << 30,
		},
		Setup: setup,
		Tailscale: tailscale.Status{
			Hostname: "cloudvault",
			Service: tailscale.ServiceStatus{
				RatesReady: true, RxRate: 20_000, TxRate: 5_000,
			},
		},
		Diag: diag.Snapshot{
			Ready:  true,
			Report: diag.DoctorReport{Timestamp: time.Unix(0, 0), OverallStatus: "HEALTHY", Checks: []diag.DoctorCheckItem{{Name: "Storage", Status: "PASS", Details: "writable"}}},
			Journal: []diag.JournalLine{
				{Level: diag.LevelInfo, Text: "[INFO] CloudVault started"},
				{Level: diag.LevelError, Text: "[ERROR] something failed"},
			},
		},
	}
}
