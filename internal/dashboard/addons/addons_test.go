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
	d.RequireContains("Your Cloud", "What To Do")
	for n, label := range map[int]string{7: "Open in the Browser", 8: "Restart CloudVault", 9: "Stop CloudVault"} {
		requireRow(t, d, n, label)
	}
	d.Press("tab")
	for n, label := range map[int]string{
		1: "Master Password", 2: "Files Folder", 3: "Start CloudVault", 4: "Start With the PC",
		5: "At Home", 6: "Away From Home",
		10: "Storage Limits", 11: "Keep Deleted Files", 12: "Trash", 13: "Video Playback", 14: "Hide Junk Files",
		15: "Browser Access", 16: "Health and Logs", 17: "Set Up or Check", 18: "Files at Once", 25: "Video Tools", 26: "Stay Awake", 27: "New Version", 28: "Look for Updates",
		97: "Stop CloudVault and Exit", 98: "Reset All Settings", 99: "Uninstall CloudVault",
	} {
		requireRow(t, d, n, label)
	}
	d.RequireContains("7/7 ready")
	small := start(t, fakebackend.New())
	small.Press("tab")
	small.Resize(80, 24)
	small.RequireContains("[6] Away", "[17] Set Up or Check", "[28] Look for Updates", "[99] Uninstall") // without scrolling
	small.RequireAbsent("rows 1-")
	d.Press("tab")
	d.RequireContains("This Computer", "Away From Home", "Remote Traffic", "Disk Traffic")
	d.Press("tab")
	for n, label := range map[int]string{19: "Section Gap", 20: "Color Theme", 21: "Refresh Rate", 22: "Display Mode", 23: "Background", 24: "Transparent Background"} {
		requireRow(t, d, n, label)
	}
}
