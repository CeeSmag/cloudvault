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
			d.RequireContains("Stop CloudVault?", "web app stops working on every device", "Your files", "are untouched", "[3] Start the Server")

			d.Press("esc")
			requireCalls(t, b)
			d.RequireAbsent("Stop CloudVault?")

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
		d.RequireContains("for everybody", "files", "untouched")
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
	d.RequireContains("CloudVault is stopped already.")
	d.RequireAbsent("Stop CloudVault?")
}

// A service that runs but does not answer is not stopped.
func TestStopAsksWhenTheServiceHangs(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Service.Online = false })
	d := start(t, b)
	d.Press("x")
	d.RequireContains("Stop CloudVault?")
}

func TestStopAsksBeforeTheFirstLook(t *testing.T) {
	d := startUnknown(t, fakebackend.New())
	d.Press("x")
	d.RequireContains("Stop CloudVault?")
}

// A step that nobody has looked at yet is not done: the key starts the server.
func TestStartBeforeTheFirstLook(t *testing.T) {
	b := fakebackend.New()
	d := startUnknown(t, b)
	d.Press("s")
	requireCalls(t, b, "start")
	d.RequireAbsent("already running")
}

// Until the first look has ended nothing is known, so nothing is claimed.
func TestNothingIsClaimedBeforeTheFirstLook(t *testing.T) {
	d := startUnknown(t, fakebackend.New())
	d.RequireAbsent("Running", "Stopped", "stopped", "Connected", "disconnected", "Off - optional", "not readable", "None", "Inactive", "0.0%", "B/s", "IDLE")
	d.Press("tab")
	d.RequireAbsent("ready", "✓", "already stopped", "server stopped", "disabled")
	requireRow(t, d, 1, "Set Master Password")
	d.Press("t")
	d.RequireAbsent("Connected", "Off - optional", "[✓ logged in]", "Not logged in")
	d.Press("esc", "5", "enter")
	d.RequireAbsent("ufw", "no local network address")
	d.Press("2", "enter", "1", "enter")
	d.RequireContains("Nobody has looked at the firewall yet.")
	d.Press("esc", "d")
	d.RequireAbsent("All clear")
	d.Press("3", "enter")
	d.RequireAbsent("All Clear", "Nothing has gone wrong")

	d = startUnknown(t, fakebackend.New())
	d.Resize(40, 12)
	d.RequireContains("CloudVault S", "more") // the other panels are further down
	d.RequireAbsent("Running", "Stopped")
}

// The arrows of the graph mean what they mean in the line above it, and each
// direction is drawn on its own side.
func TestTrafficArrowsAgree(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Tailscale.Service.RxRate, s.Tailscale.Service.TxRate = 20_000, 0 })
	d := start(t, b)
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
