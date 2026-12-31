package system

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/tray"
)

// freshConfig removes the config written by an earlier test and returns a
// default one with a password.
func freshConfig(t *testing.T) config.Config {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(testHome, ".config")); err != nil {
		t.Fatal(err)
	}
	cfg := *config.DefaultConfig()
	cfg.MasterPassword = "test-password"
	cfg.StorageDir = filepath.Join(testHome, "storage")
	if err := os.MkdirAll(cfg.StorageDir, 0o755); err != nil { // as when it was chosen
		t.Fatal(err)
	}
	return cfg
}

// fakeSystem records privileged commands (performing `cp` and `ln` inside the
// test home) and answers systemctl queries from a map.
type fakeSystem struct {
	cmds   []string
	state  map[string]bool
	failOn string
}

// run is a privileged-command runner for the code under test.
func (f *fakeSystem) run(t *testing.T) func(args ...string) error {
	return func(args ...string) error {
		c := strings.Join(args, " ")
		f.cmds = append(f.cmds, c)
		if f.failOn != "" && strings.Contains(c, f.failOn) {
			return os.ErrPermission
		}
		for _, a := range args[1:] {
			if strings.HasPrefix(a, "/") && !strings.HasPrefix(a, testHome) {
				t.Errorf("fake system: refusing %q outside the test home", c)
				return os.ErrPermission
			}
		}
		switch args[0] {
		case "chmod":
			if len(args) == 3 && args[1] == "0644" {
				return os.Chmod(args[2], 0o644)
			}
			return os.ErrInvalid
		case "cp":
			data, err := os.ReadFile(args[1])
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(args[2]), 0o755); err != nil {
				return err
			}
			return os.WriteFile(args[2], data, 0o644)
		case "install":
			// Expected shape: install -m 0644 <src> <dst>
			if len(args) != 5 || args[1] != "-m" || args[2] != "0644" {
				t.Errorf("unexpected install invocation: %v", args)
				return os.ErrInvalid
			}
			data, err := os.ReadFile(args[3])
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(args[4]), 0o755); err != nil {
				return err
			}
			_ = os.Remove(args[4]) // replace unreadable/existing target
			return os.WriteFile(args[4], data, 0o644)
		case "ln":
			_ = os.Remove(args[len(args)-1]) // ln -sfn replaces it
			return os.Symlink(args[len(args)-2], args[len(args)-1])
		}
		if c == "systemctl reset-failed cloudvault" {
			f.state["is-failed"] = false
		}
		return nil
	}
}

// installFakeSystem routes both sudo runners and the systemctl queries to a
// fakeSystem for the test.
func installFakeSystem(t *testing.T) *fakeSystem {
	t.Helper()
	f := &fakeSystem{state: map[string]bool{}}
	prevRun, prevQuiet, prevQuery := runPrivileged, runPrivilegedQuiet, systemctlQuery
	runPrivileged, runPrivilegedQuiet = f.run(t), f.run(t)
	systemctlQuery = func(verb string) bool { return f.state[verb] }
	t.Cleanup(func() { runPrivileged, runPrivilegedQuiet, systemctlQuery = prevRun, prevQuiet, prevQuery })
	return f
}

func (f *fakeSystem) ran(sub string) bool {
	for _, c := range f.cmds {
		if strings.Contains(c, sub) {
			return true
		}
	}
	return false
}

func writeExe(t *testing.T, path, content string, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

// useTray points the tray's autostart helpers at the real implementation
// (inside the test home) for one test.
func useTray(t *testing.T) {
	t.Helper()
	prev := installTrayAutostart
	installTrayAutostart = tray.InstallAutostart
	t.Cleanup(func() { installTrayAutostart = prev })
}

// The exact failure seen after the project folder was renamed: the unit, the
// command link and the tray entry point at a folder that no longer exists,
// and systemd gave up (start-limit-hit).
func TestRepairInstallationAfterFolderMoved(t *testing.T) {
	cfg := freshConfig(t)
	sys := installFakeSystem(t)
	useTray(t)
	sys.state["is-failed"] = true

	gone := filepath.Join(testHome, "Documents", "old-project", "cloudvault") // does not exist
	if err := os.MkdirAll(filepath.Dir(serviceUnitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(serviceUnitPath, []byte("[Service]\nExecStart="+gone+" --server\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	userLink := filepath.Join(testHome, ".local", "bin", "cloudvault")
	if err := os.MkdirAll(filepath.Dir(userLink), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(userLink) // left by an earlier run
	if err := os.Symlink(gone, userLink); err != nil {
		t.Fatal(err)
	}
	if err := tray.InstallAutostart(testHome, gone, -1, -1); err != nil {
		t.Fatal(err)
	}

	var out strings.Builder
	if problems := repairInstallation(cfg, runPrivilegedQuiet, &out); len(problems) != 0 {
		t.Fatalf("problems: %v\n%s", problems, out.String())
	}
	installed := InstalledBinaryPath()
	unit, _ := os.ReadFile(serviceUnitPath)
	if got := UnitExecStart(string(unit)); got != installed {
		t.Fatalf("unit ExecStart = %q, want the installed copy %q", got, installed)
	}
	if _, err := os.Stat(installed); err != nil {
		t.Fatalf("installed copy missing: %v", err)
	}
	if !sys.ran("systemctl daemon-reload") || !sys.ran("systemctl reset-failed cloudvault") {
		t.Fatalf("expected daemon-reload and reset-failed, got %v", sys.cmds)
	}
	if target, _ := os.Readlink(userLink); target != installed {
		t.Fatalf("command link -> %q, want %q", target, installed)
	}
	entry, _ := os.ReadFile(tray.AutostartPath(testHome))
	if !strings.Contains(string(entry), "Exec="+installed+" --tray") {
		t.Fatalf("tray entry not updated:\n%s", entry)
	}
	if sys.ran("disable") {
		t.Fatalf("repair must never disable the service: %v", sys.cmds)
	}

	// Running again finds nothing to fix.
	sys.cmds = nil
	out.Reset()
	if problems := repairInstallation(cfg, runPrivilegedQuiet, &out); len(problems) != 0 || len(sys.cmds) != 0 {
		t.Fatalf("second repair: problems %v, commands %v", problems, sys.cmds)
	}
}

func TestStopNeverDisablesStartup(t *testing.T) {
	sys := installFakeSystem(t)
	cfg := freshConfig(t)
	stopped, err := stopAndCheck(cfg, ScopeSystem, runPrivilegedQuiet)
	if err != nil {
		t.Fatal(err)
	}
	if !stopped || !sys.ran("systemctl stop cloudvault") {
		t.Fatalf("stopped=%v commands=%v", stopped, sys.cmds)
	}
	for _, c := range sys.cmds {
		if strings.Contains(c, "disable") || strings.Contains(c, "mask") {
			t.Fatalf("stopping must not touch startup at boot: %q", c)
		}
	}
}

// Ctrl+Q's action: marker for the next launch, tray closed, service stopped
// (never disabled).
func TestStopForExitRemembersToResume(t *testing.T) {
	cfg := freshConfig(t)
	if err := config.SaveConfig(&cfg); err != nil {
		t.Fatal(err)
	}
	sys := installFakeSystem(t)
	prev := stopTray
	t.Cleanup(func() { stopTray = prev })
	trayStops := 0
	stopTray = func() { trayStops++ }

	if _, err := (Service{}).StopForExit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(resumeMarkerPath()); err != nil || trayStops != 1 || !sys.ran("systemctl stop cloudvault") || sys.ran("disable") {
		t.Fatalf("marker err=%v trayStops=%d cmds=%v", err, trayStops, sys.cmds)
	}
	if err := os.Remove(resumeMarkerPath()); err != nil {
		t.Fatal(err)
	}
}

func TestLaunchResumesAfterCtrlQ(t *testing.T) {
	cfg := freshConfig(t)
	sys := installFakeSystem(t)
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	cfg.ListenAddr = strings.TrimPrefix(srv.URL, "http://")
	prevOnline := serviceOnline
	serviceOnline = func(addr string) bool { online, _ := CloudVaultOnline(addr); return online }
	t.Cleanup(func() { serviceOnline = prevOnline })
	if err := os.MkdirAll(filepath.Dir(resumeMarkerPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(resumeMarkerPath(), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out strings.Builder
	LaunchChecks(cfg, &out)
	if !sys.ran("systemctl start cloudvault") {
		t.Fatalf("service not started again: %v", sys.cmds)
	}
	if _, err := os.Stat(resumeMarkerPath()); !os.IsNotExist(err) {
		t.Fatal("marker must be removed once the service runs")
	}
	if !strings.Contains(out.String(), "running again") {
		t.Fatalf("output: %s", out.String())
	}

	// Without the marker, launching does not start a stopped service.
	sys.cmds = nil
	LaunchChecks(cfg, &out)
	if sys.ran("systemctl start") {
		t.Fatalf("started without a Ctrl+Q marker: %v", sys.cmds)
	}

	// A failed start keeps the marker so the next launch tries again.
	sys.failOn = "systemctl start"
	if err := os.WriteFile(resumeMarkerPath(), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	LaunchChecks(cfg, &out)
	if _, err := os.Stat(resumeMarkerPath()); err != nil {
		t.Fatal("a failed start must keep the marker")
	}
	if !strings.Contains(out.String(), "your cloud did not start") {
		t.Fatalf("failure not reported: %s", out.String())
	}
	if err := os.Remove(resumeMarkerPath()); err != nil {
		t.Fatal(err)
	}
}

// A newer build launched from another home must not restart a service that
// runs a different copy.
func TestRepairRestartsOnlyItsOwnService(t *testing.T) {
	cfg := freshConfig(t)
	cfg.ListenAddr = "127.0.0.1:1" // looked at before the restart
	sys := installFakeSystem(t)
	sys.state["is-active"] = true
	if err := os.MkdirAll(filepath.Dir(serviceUnitPath), 0o755); err != nil {
		t.Fatal(err)
	}

	// The unit belongs to another home: neither rewritten nor restarted.
	other := filepath.Join(testHome, "elsewhere", "cloudvault")
	writeExe(t, other, "other", time.Now())
	foreign := "[Service]\nEnvironment=HOME=/home/someone-else\nExecStart=" + other + " --server\n"
	if err := os.WriteFile(serviceUnitPath, []byte(foreign), 0o644); err != nil {
		t.Fatal(err)
	}
	sys.state["is-failed"] = true
	if err := os.RemoveAll(filepath.Dir(InstalledBinaryPath())); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	repairInstallation(cfg, runPrivilegedQuiet, &out)
	if unit, _ := os.ReadFile(serviceUnitPath); string(unit) != foreign || sys.ran("systemctl") {
		t.Fatalf("another home's service must be left alone: %v", sys.cmds)
	}
	sys.state["is-failed"] = false

	// The unit runs this installed copy: a newer build restarts it.
	sys.cmds = nil
	if err := os.WriteFile(serviceUnitPath, []byte("[Service]\nExecStart="+InstalledBinaryPath()+" --server\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeExe(t, InstalledBinaryPath(), "old", time.Now().Add(-time.Hour))
	repairInstallation(cfg, runPrivilegedQuiet, &out)
	if !sys.ran("systemctl try-restart cloudvault") {
		t.Fatalf("own service not restarted after an update: %v", sys.cmds)
	}

	// The old version runs, and the new one could not: it is left running.
	sys.cmds, cfg.MasterPassword = nil, ""
	writeExe(t, InstalledBinaryPath(), "old", time.Now().Add(-time.Hour))
	problems := repairInstallation(cfg, runPrivilegedQuiet, &out)
	if sys.ran("systemctl try-restart") || !strings.Contains(fmt.Sprint(problems), "old version goes on running") {
		t.Fatalf("a server that could not start again was stopped: %v, %v", problems, sys.cmds)
	}
	cfg.MasterPassword = "test-password"

	// Who runs it as a service of their own account gets the new version, too.
	user := userUnit(t)
	if err := os.WriteFile(UserServiceUnitPath(), []byte("[Service]\nExecStart="+InstalledBinaryPath()+" --server\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prev := queryUserSystemctl
	t.Cleanup(func() { queryUserSystemctl = prev })
	queryUserSystemctl = func(string) bool { return true }
	writeExe(t, InstalledBinaryPath(), "old", time.Now().Add(-time.Hour))
	repairInstallation(cfg, runPrivilegedQuiet, &out)
	if !slices.Contains(*user, "try-restart cloudvault") {
		t.Fatalf("the user's service still runs the old version: %v", *user)
	}
}

func TestRepairUpgradesLegacySimpleUnitAndFixesPermissions(t *testing.T) {
	cfg := freshConfig(t)
	sys := installFakeSystem(t)
	installed := InstalledBinaryPath()
	writeExe(t, installed, "cur", time.Now())

	// 1. Legacy Type=simple unit belonging to this home gets upgraded to Type=notify.
	if err := os.MkdirAll(filepath.Dir(serviceUnitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := "[Service]\nType=simple\nEnvironment=HOME=" + testHome + "\nExecStart=" + installed + " --server\n"
	if err := os.WriteFile(serviceUnitPath, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if problems := repairInstallation(cfg, runPrivilegedQuiet, &out); len(problems) != 0 {
		t.Fatalf("legacy upgrade problems: %v", problems)
	}
	data, err := os.ReadFile(serviceUnitPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Type=notify") || !sys.ran("install -m 0644") {
		t.Fatalf("unit was not upgraded via install -m 0644:\ncmds=%v\nunit=%s", sys.cmds, data)
	}

	// 2. Unreadable 0000 unit (simulating root:root 0600 EACCES) is repaired to 0644.
	if os.Geteuid() != 0 {
		sys.cmds = nil
		if err := os.Chmod(serviceUnitPath, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(serviceUnitPath, 0o644) })
		out.Reset()
		if problems := repairInstallation(cfg, runPrivilegedQuiet, &out); len(problems) != 0 {
			t.Fatalf("permission repair problems: %v", problems)
		}
		info, err := os.Stat(serviceUnitPath)
		if err != nil || info.Mode().Perm() != 0o644 {
			t.Fatalf("repaired mode = %v err=%v, want 0644", info, err)
		}
	}
}

func TestListServerPIDsFiltersByUIDAndFlag(t *testing.T) {
	fakeProc := t.TempDir()
	mk := func(pid, cmd string) {
		dir := filepath.Join(fakeProc, pid)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(cmd), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("10", "/usr/bin/cloudvault\x00--server\x00")
	mk("20", "/opt/cloudvault\x00--debug\x00--server\x00")
	mk("30", "/opt/cloudvault\x00--tray\x00")
	mk("40", "/usr/bin/vim\x00cloudvault --server\x00")
	mk("50", "/usr/bin/cloudvault\x00--server\x00") // self

	got := listServerPIDs(fakeProc, 50, uint32(os.Geteuid()))
	if len(got) != 2 || !((got[0] == 10 && got[1] == 20) || (got[0] == 20 && got[1] == 10)) {
		t.Fatalf("listServerPIDs = %v, want [10 20]", got)
	}
	// Wrong UID filters everything out.
	if empty := listServerPIDs(fakeProc, 50, uint32(os.Geteuid()+1)); len(empty) != 0 {
		t.Fatalf("UID filter failed: %v", empty)
	}
}
