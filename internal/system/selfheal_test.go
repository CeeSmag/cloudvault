package system

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
		case "cp":
			data, err := os.ReadFile(args[1])
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(args[2]), 0o755); err != nil {
				return err
			}
			return os.WriteFile(args[2], data, 0o644)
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
	stopped, err := stopAndCheck(cfg, runPrivilegedQuiet)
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
	if !strings.Contains(out.String(), "systemctl start failed") {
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
	if !sys.ran("systemctl restart cloudvault") {
		t.Fatalf("own service not restarted after an update: %v", sys.cmds)
	}
}
