package addons

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/CeeSmag/dashygotui/dashtest"

	"cloudvault/internal/dashboard"
	"cloudvault/internal/dashboard/fakebackend"
)

// startUnknown drives the dashboard while its first look has not brought
// anything yet, so no state is known.
func startUnknown(t *testing.T, b *fakebackend.Backend) *dashtest.Driver {
	t.Helper()
	cfg := testConfig(b)
	cfg.Initial.Service = b
	cfg.Poll = func(context.Context) (dashboard.State, error) {
		return dashboard.State{}, errors.New("not looked yet")
	}
	return dashtest.New(t, cfg, 140, 45)
}

// Stopping cuts everybody off, so it asks, whichever way it is reached.
func TestStopAsksFirst(t *testing.T) {
	for name, keys := range map[string][]string{"key": {"x"}, "row": {"9", "enter"}, "key on another tab": {"tab", "x"}} {
		t.Run(name, func(t *testing.T) {
			b := fakebackend.New()
			b.SudoOK = true
			d := start(t, b)
			d.Press(keys...)
			requireCalls(t, b)
			d.RequireContains("Stop Service?", "All clients are disconnected", "Stored files are not affected", "active uploads are aborted", "[3] Start Service")

			d.Press("esc")
			requireCalls(t, b)
			d.RequireAbsent("Stop Service?")

			d.Press("x", "enter")
			requireCalls(t, b, "stop")
			d.RequireContains("Stopped.")
		})
	}
}

// What is lost and what is not comes first: a small terminal cuts the rest off.
func TestStopSaysOnASmallTerminalThatTheFilesStay(t *testing.T) {
	for _, key := range []string{"x", "ctrl+q"} {
		d := start(t, fakebackend.New())
		d.Resize(40, 12)
		d.Press(key)
		d.RequireContains("All clients are", "Stored files", "not affected")
	}
}

// With Start on Boot enabled, everybody gets in again after a reboot.
func TestStopAndExitSaysWhatStartsItAgain(t *testing.T) {
	d := start(t, fakebackend.New())
	d.Press("ctrl+q")
	if said := oneLine(d.Screen()); !strings.Contains(said, "until you open CloudVault here again") || !strings.Contains(said, "start on boot is enabled, a reboot starts it too") {
		t.Errorf("%s", d.Screen())
	}
}

func TestStopAsksForSudoAfterTheQuestion(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Press("x")
	if got := d.Execs(); len(got) != 0 {
		t.Fatalf("asked for the password before the question was answered: %q", got)
	}
	d.Press("enter")
	d.FinishExec(nil)
	requireCalls(t, b, "stop")
}

func TestStopWhenStoppedSaysSo(t *testing.T) {
	b := fakebackend.New()
	b.Update(stopped)
	d := start(t, b)
	d.Press("x")
	requireCalls(t, b)
	d.RequireContains("Service is already stopped.")
	d.RequireAbsent("Stop Service?")
}

// A service that runs but does not answer is not stopped.
func TestStopAsksWhenTheServiceHangs(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Service.Online = false })
	d := start(t, b)
	d.Press("x")
	d.RequireContains("Stop Service?")
}

func TestStopAsksBeforeTheFirstLook(t *testing.T) {
	d := startUnknown(t, fakebackend.New())
	d.Press("x")
	d.RequireContains("Stop Service?")
}

// A step that nobody has looked at yet is not done: the key starts the server. As it may have
// to be installed for that, what this changes is read first.
func TestStartBeforeTheFirstLook(t *testing.T) {
	b := fakebackend.New()
	d := startUnknown(t, b)
	d.Press("s")
	requireCalls(t, b)
	d.RequireContains("This will happen:", "Creates a systemd service")
	d.Press("enter")
	requireCalls(t, b, "start")
	d.RequireAbsent("already running")
}

// Until the first look has ended nothing is known, so nothing is claimed.
func TestNothingIsClaimedBeforeTheFirstLook(t *testing.T) {
	d := startUnknown(t, fakebackend.New())
	d.RequireContains("CloudVault │ vdev", "Loading...")
	d.RequireAbsent("Running", "Stopped", "stopped", "No issues", "1 issue", "✓", "[✗", "LAN URL", "Web app disabled")
	d.Press("enter", "f") // on "Loading..." there is nothing to put right
	d.RequireAbsent("[f]", "nothing has")
	d.Press("esc", "tab")
	d.RequireAbsent("ready", "✓", "[✗", "[! ", "Off")
	requireRow(t, d, 1, "Master Password")
	d.Press("tab")
	d.RequireAbsent("Running", "Stopped", "stopped", "not readable", "none", "off", "0.0%", "B/s", "Idle")
	d.Press("t")
	d.RequireAbsent("[✓ On]", "[Off]", "Logged in", "Not logged in", "not set")
	d.Press("esc", "5", "enter")
	d.RequireAbsent("found", "no LAN interface", "[0.0.0.0", "[127.0.0.1")
	d.Press("2", "enter", "1", "enter")
	d.RequireContains("The firewall state is not loaded yet.")
	d.Press("esc", "d")
	d.RequireAbsent("[✓ None]", "Healthy")
	d.Press("3", "enter")
	d.RequireAbsent("None")

	d = startUnknown(t, fakebackend.New())
	d.Resize(40, 12)
	d.RequireContains("Server Status", "more") // the other panels are further down
	d.RequireAbsent("Running", "Stopped")
}

// The arrows of the graph mean what they mean in the line above it, and each
// direction is drawn on its own side.
func TestTrafficArrowsAgree(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Tailscale.Service.RxRate, s.Tailscale.Service.TxRate = 20_000, 0 })
	d := start(t, b)
	d.Press("tab", "tab")
	d.RequireContains("▼ 20.0 KB/s   ▲ 0 B/s", "▲ Upload", "▼ Download")
	for range 5 {
		d.Tick()
	}
	lines := d.Lines()
	axis := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "▲ Upload") })
	left, _, _ := strings.Cut(lines[axis], "▲ Upload")
	from := len([]rune(left))
	graph, _, _ := strings.Cut(strings.TrimPrefix(lines[axis], left), "│")
	drawn := func(line string) bool {
		cells := []rune(line)[from : from+len([]rune(graph))]
		return slices.ContainsFunc(cells, func(r rune) bool { return r > 0x2800 && r <= 0x28FF })
	}
	if drawn(lines[axis-1]) || !drawn(lines[axis+1]) {
		t.Fatalf("a download alone is not below the axis alone:\n%s", d.Screen())
	}
}
