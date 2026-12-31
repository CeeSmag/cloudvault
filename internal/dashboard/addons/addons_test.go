package addons

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/dashtest"
	"github.com/CeeSmag/dashygotui/store"

	"cloudvault/internal/dashboard"
	"cloudvault/internal/dashboard/fakebackend"
)

// TestMain points HOME, the XDG folders and TMPDIR at a temporary directory
// and clears the display variables. The dashboard under test only talks to
// the fake backend; this keeps anything that slips through away from the real
// config, service and desktop.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "cloudvault-dashboard-test-home-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "TestMain:", err)
		os.Exit(1)
	}
	for k, v := range map[string]string{
		"HOME":            dir,
		"XDG_CONFIG_HOME": filepath.Join(dir, ".config"),
		"XDG_DATA_HOME":   filepath.Join(dir, ".local", "share"),
		"XDG_CACHE_HOME":  filepath.Join(dir, ".cache"),
		"XDG_STATE_HOME":  filepath.Join(dir, ".local", "state"),
		"TMPDIR":          dir,
		"SUDO_USER":       "",
		"DISPLAY":         "",
		"WAYLAND_DISPLAY": "",
	} {
		if err := os.Setenv(k, v); err != nil {
			fmt.Fprintln(os.Stderr, "TestMain:", err)
			os.Exit(1)
		}
	}
	code := m.Run()
	_ = os.RemoveAll(dir) // best effort: a leftover temp dir is harmless
	os.Exit(code)
}

// testConfig is the whole dashboard over a fake backend and a memory store.
func testConfig(b *fakebackend.Backend) dashygotui.Config[dashboard.State] {
	return dashboard.Config(store.NewMemory(), b.Deps(), Map())
}

// start drives the dashboard at 140x45 with one poll done.
func start(t *testing.T, b *fakebackend.Backend) *dashtest.Driver {
	t.Helper()
	d := dashtest.New(t, testConfig(b), 140, 45)
	d.Tick()
	return d
}

// row matches a numbered menu row whatever the spacing.
func row(n int, label string) *regexp.Regexp {
	return regexp.MustCompile(fmt.Sprintf(`\[%d\]\s+%s`, n, regexp.QuoteMeta(label)))
}

func requireRow(t *testing.T, d *dashtest.Driver, n int, label string) {
	t.Helper()
	if !row(n, label).MatchString(d.Screen()) {
		t.Fatalf("no row [%d] %s on screen:\n%s", n, label, d.Screen())
	}
}

// TestAudit draws every page, window, view and option at every terminal size,
// in Unicode and in TTY mode.
func TestAudit(t *testing.T) {
	dashtest.Audit(t, testConfig(fakebackend.New()), dashtest.WalkOptions())
}

func TestMapIsValid(t *testing.T) {
	if _, err := dashygotui.New(testConfig(fakebackend.New())); err != nil {
		t.Fatal(err)
	}
}

func TestNumbersAndTabs(t *testing.T) {
	d := start(t, fakebackend.New())
	d.RequireContains("CloudVault System", "Tailscale status", "Network Monitor", "Disk I/O Activity")
	d.Press("tab")
	for n, label := range map[int]string{
		1: "Set Master Password", 2: "Choose Storage Folder", 3: "Start the Server", 4: "Start Automatically at Boot",
		5: "Local Network Access", 6: "Remote Access (Tailscale)", 7: "Open Web App", 8: "Restart Server", 9: "Stop Server",
		10: "Storage Limits", 11: "Keep Deleted Files", 12: "Trash", 13: "Video Transcoding", 14: "Junk File Filter",
		15: "Web App", 16: "Diagnostics & Logs", 18: "Upload Workers", 97: "Stop CloudVault and Exit", 98: "Reset All Settings", 99: "Uninstall CloudVault",
	} {
		requireRow(t, d, n, label)
	}
	d.RequireContains("6/6 ready")
	d.Press("tab")
	for n, label := range map[int]string{19: "Section Gap", 20: "Color Theme", 21: "Refresh Rate", 22: "Display Mode", 23: "Background", 24: "Transparent Background"} {
		requireRow(t, d, n, label)
	}
}
