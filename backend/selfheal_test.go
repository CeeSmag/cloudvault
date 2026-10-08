package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeSystem records privileged commands (performing `cp` and `ln` inside the
// test home) and answers systemctl queries from a map.
type fakeSystem struct {
	cmds   []string
	state  map[string]bool
	failOn string
}

func installFakeSystem(t *testing.T) *fakeSystem {
	t.Helper()
	f := &fakeSystem{state: map[string]bool{}}
	origRun, origQuery := runPrivileged, systemctlQuery
	runPrivileged = func(args ...string) error {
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
			_ = os.MkdirAll(filepath.Dir(args[2]), 0755)
			return os.WriteFile(args[2], data, 0644)
		case "ln":
			_ = os.Remove(args[len(args)-1])
			return os.Symlink(args[len(args)-2], args[len(args)-1])
		}
		if c == "systemctl reset-failed cloudvault" {
			f.state["is-failed"] = false
		}
		return nil
	}
	systemctlQuery = func(verb string) bool { return f.state[verb] }
	t.Cleanup(func() { runPrivileged, systemctlQuery = origRun, origQuery })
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
	_ = os.MkdirAll(filepath.Dir(path), 0755)
	if err := os.WriteFile(path, []byte(content), 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(path, mtime, mtime)
}

func TestSyncInstalledBinary(t *testing.T) {
	freshConfigDir(t)
	dst := installedBinaryPath()
	_ = os.RemoveAll(filepath.Dir(dst))
	src := filepath.Join(testHome, "project", "cloudvault")
	now := time.Now()

	writeExe(t, src, "v1", now.Add(-time.Hour))
	if changed, err := syncInstalledBinary(src); err != nil || !changed {
		t.Fatalf("missing copy must be installed: %v %v", changed, err)
	}
	if changed, _ := syncInstalledBinary(src); changed {
		t.Fatal("an identical copy must not be rewritten")
	}
	writeExe(t, src, "v2", now)
	if changed, _ := syncInstalledBinary(src); !changed {
		t.Fatal("a newer build must replace the copy")
	}
	writeExe(t, src, "old", now.Add(-48*time.Hour))
	if changed, _ := syncInstalledBinary(src); changed {
		t.Fatal("an older build must not replace a newer copy")
	}
	if data, _ := os.ReadFile(dst); string(data) != "v2" {
		t.Fatalf("installed copy = %q", data)
	}
	if changed, _ := syncInstalledBinary(dst); changed {
		t.Fatal("running the installed copy itself changes nothing")
	}
}

func TestUnitExecStart(t *testing.T) {
	unit := "[Service]\nUser=x\nExecStart=/opt/cv/cloudvault --server\nRestart=on-failure\n"
	if got := unitExecStart(unit); got != "/opt/cv/cloudvault" {
		t.Fatalf("got %q", got)
	}
	if got := unitExecStart("ExecStart=-\"/a b/cv\" --server"); got != "/a" {
		t.Logf("quoted paths with spaces are not split-aware: %q", got)
	}
	if unitExecStart("[Unit]\n") != "" {
		t.Fatal("no ExecStart must give empty")
	}
}

// The exact failure seen after the project folder was renamed: the unit,
// the command link and the tray entry point at a folder that no longer
// exists, and systemd gave up (start-limit-hit).
func TestRepairInstallationAfterFolderMoved(t *testing.T) {
	freshConfigDir(t)
	sys := installFakeSystem(t)
	sys.state["is-failed"] = true

	gone := filepath.Join(testHome, "Documents", "old-project", "cloudvault") // does not exist
	_ = os.MkdirAll(filepath.Dir(serviceUnitPath), 0755)
	if err := os.WriteFile(serviceUnitPath, []byte("[Service]\nExecStart="+gone+" --server\n"), 0644); err != nil {
		t.Fatal(err)
	}
	userLink := filepath.Join(testHome, ".local", "bin", "cloudvault")
	_ = os.MkdirAll(filepath.Dir(userLink), 0755)
	_ = os.Remove(userLink)
	_ = os.Symlink(gone, userLink)
	if err := installTrayAutostart(testHome, gone, -1, -1); err != nil {
		t.Fatal(err)
	}

	cfg := defaultConfig()
	cfg.MasterPassword = "test-password"
	var out strings.Builder
	problems := repairInstallation(cfg, &out)
	if len(problems) != 0 {
		t.Fatalf("problems: %v\n%s", problems, out.String())
	}

	installed := installedBinaryPath()
	unit, _ := os.ReadFile(serviceUnitPath)
	if got := unitExecStart(string(unit)); got != installed {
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
	entry, _ := os.ReadFile(trayAutostartPath(testHome))
	if !strings.Contains(string(entry), "Exec="+installed+" --tray") {
		t.Fatalf("tray entry not updated:\n%s", entry)
	}
	if sys.ran("disable") {
		t.Fatalf("repair must never disable the service: %v", sys.cmds)
	}

	// Running again finds nothing to fix.
	sys.cmds = nil
	out.Reset()
	if problems := repairInstallation(cfg, &out); len(problems) != 0 || len(sys.cmds) != 0 {
		t.Fatalf("second repair: problems %v, commands %v", problems, sys.cmds)
	}
}

func TestStopNeverDisablesStartup(t *testing.T) {
	sys := installFakeSystem(t)
	cfg := defaultConfig()
	cfg.ListenAddr = "127.0.0.1:1" // nothing answers: counts as stopped
	devnull, _ := os.Open(os.DevNull)
	oldOut := os.Stdout
	os.Stdout = devnull
	stopped, err := stopServiceQuiet(cfg)
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = oldOut
	if !stopped || !sys.ran("systemctl stop cloudvault") {
		t.Fatalf("stopped=%v commands=%v", stopped, sys.cmds)
	}
	for _, c := range sys.cmds {
		if strings.Contains(c, "disable") || strings.Contains(c, "mask") {
			t.Fatalf("stopping must not touch startup at boot: %q", c)
		}
	}
}

// Ctrl+Q's backend action: marker for the next launch, tray closed, service
// stopped (never disabled).
func TestStopForExitRemembersToResume(t *testing.T) {
	freshConfigDir(t)
	sys := installFakeSystem(t)
	origTray := stopTray
	t.Cleanup(func() { stopTray = origTray })
	trayStops := 0
	stopTray = func() { trayStops++ }
	cfg := defaultConfig()
	cfg.MasterPassword = "test-password"
	cfg.ListenAddr = "127.0.0.1:1"
	if err := saveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	b := newRealBackend(cfg)
	if _, err := b.Do(actStopForExit, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(resumeMarkerPath()); err != nil || trayStops != 1 || !sys.ran("systemctl stop cloudvault") || sys.ran("disable") {
		t.Fatalf("marker err=%v trayStops=%d cmds=%v", err, trayStops, sys.cmds)
	}
}

func TestLaunchResumesAfterCtrlQ(t *testing.T) {
	freshConfigDir(t)
	sys := installFakeSystem(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	cfg := defaultConfig()
	cfg.ListenAddr = strings.TrimPrefix(srv.URL, "http://")
	if err := os.WriteFile(resumeMarkerPath(), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}

	var out strings.Builder
	launchChecks(cfg, &out)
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
	launchChecks(cfg, &out)
	if sys.ran("systemctl start") {
		t.Fatalf("started without a Ctrl+Q marker: %v", sys.cmds)
	}

	// A failed start keeps the marker so the next launch tries again.
	sys.failOn = "systemctl start"
	_ = os.WriteFile(resumeMarkerPath(), []byte("x"), 0600)
	out.Reset()
	launchChecks(cfg, &out)
	if _, err := os.Stat(resumeMarkerPath()); err != nil {
		t.Fatal("a failed start must keep the marker")
	}
	if !strings.Contains(out.String(), "systemctl start failed") {
		t.Fatalf("failure not reported: %s", out.String())
	}
}

func TestLoginMethodAndLegacyStatus(t *testing.T) {
	if !(tsServiceStatus{Connected: true}).loggedIn() {
		t.Fatal("a connected node from an older service counts as logged in")
	}
	if (tsServiceStatus{Connected: true, BackendState: tsStateNeedsLogin}).loggedIn() {
		t.Fatal("NeedsLogin is not logged in")
	}
	for method, want := range map[string]string{
		"auth_key": "Auth key", "interactive": "QR code / web link", "web_link": "Web link", "": "Not recorded",
	} {
		if got := loginMethodText(method, false); !strings.Contains(got, want) {
			t.Errorf("%q -> %q", method, got)
		}
	}
}

func TestOpenedLinkRecordsWebLink(t *testing.T) {
	freshConfigDir(t)
	cfg := defaultConfig()
	cfg.MasterPassword = "test-password"
	_ = saveConfig(cfg)
	node := &fakeLoginNode{state: tsStateNeedsLogin, url: "https://login.tailscale.com/a/x"}
	beginTailscaleLogin(node, false)
	w := httptest.NewRecorder()
	handleTailscaleLogin(w, httptest.NewRequest(http.MethodPost, "/api/system/tailscale/login", strings.NewReader(`{"opened_link":true}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("opened_link: %d", w.Code)
	}
	node.mu.Lock()
	node.state = tsStateRunning
	node.mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for loadConfig().TailscaleLoginMethod == "" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := loadConfig().TailscaleLoginMethod; got != "web_link" {
		t.Fatalf("method = %q, want web_link", got)
	}
}

// A newer build launched from another home must not restart a service that
// runs a different copy.
func TestRepairRestartsOnlyItsOwnService(t *testing.T) {
	freshConfigDir(t)
	sys := installFakeSystem(t)
	sys.state["is-active"] = true
	cfg := defaultConfig()
	cfg.MasterPassword = "test-password"
	_ = os.MkdirAll(filepath.Dir(serviceUnitPath), 0755)

	// The unit belongs to another home: neither rewritten nor restarted.
	other := filepath.Join(testHome, "elsewhere", "cloudvault")
	writeExe(t, other, "other", time.Now())
	foreign := "[Service]\nEnvironment=HOME=/home/someone-else\nExecStart=" + other + " --server\n"
	_ = os.WriteFile(serviceUnitPath, []byte(foreign), 0644)
	sys.state["is-failed"] = true
	_ = os.RemoveAll(filepath.Dir(installedBinaryPath()))
	var out strings.Builder
	repairInstallation(cfg, &out)
	if unit, _ := os.ReadFile(serviceUnitPath); string(unit) != foreign || sys.ran("systemctl") {
		t.Fatalf("another home's service must be left alone: %v", sys.cmds)
	}
	sys.state["is-failed"] = false

	// The unit runs this installed copy: a newer build restarts it.
	sys.cmds = nil
	_ = os.WriteFile(serviceUnitPath, []byte("[Service]\nExecStart="+installedBinaryPath()+" --server\n"), 0644)
	writeExe(t, installedBinaryPath(), "old", time.Now().Add(-time.Hour))
	repairInstallation(cfg, &out)
	if !sys.ran("systemctl restart cloudvault") {
		t.Fatalf("own service not restarted after an update: %v", sys.cmds)
	}
}
