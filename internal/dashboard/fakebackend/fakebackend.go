// Package fakebackend is a stand-in for the services the dashboard calls,
// for tests: it records every call, answers from fields the test sets, and
// never touches the real system. It also builds a snapshot of a typical
// machine.
package fakebackend

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"cloudvault/internal/dashboard"
	"cloudvault/internal/diag"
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
	// SudoOK is what SudoReady answers.
	SudoOK bool
	// Check is what CheckStorageLimit and CheckReserve answer.
	Check system.SpaceCheck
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
func (b *Backend) ToggleBoot(context.Context) (string, error) {
	return b.do("boot", "", "Startup service ON.")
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
func (b *Backend) CancelLogin(context.Context) (string, error) {
	return b.do("ts_cancel", "", "Login cancelled.")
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

// CheckStorageLimit answers Check, with MB parsed from a plain number.
func (b *Backend) CheckStorageLimit(v string) (system.SpaceCheck, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.check(v)
}

// CheckReserve answers Check, with MB parsed from a plain number.
func (b *Backend) CheckReserve(v string) (system.SpaceCheck, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.check(v)
}

func (b *Backend) check(v string) (system.SpaceCheck, error) {
	var mb int64
	if _, err := fmt.Sscan(strings.TrimSuffix(strings.ToUpper(v), "MB"), &mb); err != nil {
		return system.SpaceCheck{}, fmt.Errorf("reading the size: %q is not a size", v)
	}
	c := b.Check
	c.MB = mb
	return c, nil
}

// Limits reports a disk with 100 GB free and 1 GB stored.
func (b *Backend) Limits() (system.StorageLimits, error) {
	return system.StorageLimits{FreeBytes: 100 << 30, UsedBytes: 1 << 30, MinMB: 500, LimitMaxMB: 100 << 10, ReserveMax: 100 << 10}, nil
}

// CheckWorkers allows 1 to 16.
func (b *Backend) CheckWorkers(v string) error {
	var n int
	if _, err := fmt.Sscan(v, &n); err != nil || n < 1 || n > 16 {
		return errors.New("enter 1 to 16")
	}
	return nil
}

// Evaluate reports a typical machine.
func (b *Backend) Evaluate() system.Profile {
	return system.Profile{CPUThreads: 8, OptimalWorkers: 4, CeilingWorkers: 16,
		DriveDescription: "NVMe SSD", NetworkDesc: "Gigabit Ethernet", Reason: "fast drive and network"}
}

// TranscodeChoices are an integrated GPU and the CPU.
func (b *Backend) TranscodeChoices() []system.TranscodeChoice {
	return []system.TranscodeChoice{
		{ID: "amd-igpu", Name: "AMD iGPU", Detail: "AMD integrated GPU hardware encoding (VAAPI)"},
		{ID: "cpu", Name: "CPU", Detail: "Universal software encoding (libx264)"},
	}
}

// Typical is the snapshot of a machine with CloudVault running and set up,
// apart from Tailscale.
func Typical() dashboard.Snapshot {
	setup := system.Setup{
		Password: system.Step{State: system.StepDone, Detail: "Set"},
		Storage:  system.Step{State: system.StepDone, Detail: "~/CloudVault"},
		Server:   system.Step{State: system.StepDone, Detail: "Running"},
		Boot:     system.Step{State: system.StepDone, Detail: "On"},
		Network:  system.Step{State: system.StepDone, Detail: "Port 8080 open"},
		Remote:   system.Step{State: system.StepOptional, Detail: "Off - optional"},
	}
	return dashboard.Snapshot{
		Host: system.Host{
			Hostname: "cloudvault-host", OSName: "Linux", Cores: 8, Load1: 0.42,
			CPUPct: 12.5, MemTotalGB: 16, MemUsedGB: 6, MemPct: 37.5,
			RatesReady: true, RxRate: 20_000, TxRate: 5_000,
			DiskReady: true, DiskReadRate: 4096, DiskWriteRate: 8192, DiskDevices: []string{"nvme0n1"},
			Uptime: "02h 05m 10s", CloudPID: 4242, CloudThreads: 12, Goroutines: 30,
		},
		Service: system.ServiceState{
			Online: true, Unit: system.ServiceStatus{Active: true, Enabled: true, PID: 4242},
			Uptime: "01h 00m 00s", Listen: "0.0.0.0:8080", Port: "8080", OnNetwork: true,
			Firewall:   system.FirewallState{Installed: true, Enabled: true, Allowed: []system.FirewallRule{{Proto: "tcp", Source: "192.0.2.0/24", Comment: "cloudvault"}}},
			LAN:        []string{"http://192.0.2.10:8080"},
			StorageDir: "/home/user/CloudVault",
			NeedsSudo: map[string]bool{system.ActStart: true, system.ActStop: true, system.ActBoot: true,
				system.ActFirewall: true, system.ActStopForExit: true},
		},
		Settings: system.SettingsState{
			ConfigFile: "~/.config/couldvault-config.json", PasswordSet: true, StorageDir: "/home/user/CloudVault",
			DiskReserveMB: 1024, TrashDays: 30, Junk: true, Webapp: true,
			TranscodeAuto: true, TranscodeName: "AMD iGPU", TranscodeID: "auto",
			WorkersAuto: true, Workers: 4, Threads: 8,
			Vault:     system.Vault{Ready: true, VaultBytes: 1 << 30, FileCount: 120, DirCount: 8, TrashBytes: 1 << 20, TrashCount: 2},
			Disk:      system.Disk{Path: "/home/user/CloudVault", Readable: true, TotalGB: 500, UsedGB: 400, FreeGB: 100, Pct: 80, UsedBytes: 400 << 30, FreeBytes: 100 << 30},
			RoomBytes: 99 << 30,
		},
		Setup: setup,
		Tailscale: tailscale.Status{
			Hostname: "cloudvault",
			Mesh:     tailscale.Mesh{IP: "Disabled (tsnet)", MagicDNS: "Set up with [6] Remote Access"},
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
