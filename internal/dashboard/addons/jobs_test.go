package addons

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/CeeSmag/dashygotui/dashtest"

	"cloudvault/internal/dashboard"
	"cloudvault/internal/dashboard/fakebackend"
	"cloudvault/internal/rows"
	"cloudvault/internal/system"
)

func bootOff(s *dashboard.Snapshot) {
	s.Setup.Boot, s.Service.Unit.Enabled = system.Step{State: system.StepTodo, Detail: "Off"}, false
}

func portShut(s *dashboard.Snapshot) {
	s.Service.Firewall.Allowed, s.Setup.Network = nil, system.Step{State: system.StepWrong, Detail: "Port blocked"}
}

func letters(word string) []string { return append(strings.Split(word, ""), "enter") }

// jobs are the actions that leave something broken when they are stopped halfway:
// the call, how the machine is before, the keys that lead there, and those that
// answer the question, which comes again before a second try.
var jobs = map[string]struct {
	before       func(*dashboard.Snapshot)
	keys, answer []string
	window       bool // the row is in one
}{
	"start":         {before: stopped, keys: []string{"s"}},
	"boot_on":       {before: bootOff, keys: []string{"4", "enter"}},
	"restart":       {keys: []string{"r"}},
	"stop":          {keys: []string{"x"}, answer: []string{"enter"}},
	"stop_for_exit": {keys: []string{"9", "7", "enter"}, answer: []string{"enter"}},
	"ts_forget":     {keys: []string{"t", "6", "enter"}, answer: []string{"enter"}, window: true},
	"empty_trash":   {keys: []string{"1", "2", "enter"}, answer: letters("delete")},
	"reset_all":     {keys: []string{"9", "8", "enter"}, answer: letters("reset")},
}

func jobBackend(t *testing.T, call string) (*fakebackend.Backend, *dashtest.Driver) {
	t.Helper()
	b := fakebackend.New()
	b.SudoOK = true
	if before := jobs[call].before; before != nil {
		b.Update(before)
	}
	return b, start(t, b)
}

// Who leaves while one of them is under way can only wait for its end.
func TestNoJobIsStoppedHalfway(t *testing.T) {
	for call, job := range jobs {
		t.Run(call, func(t *testing.T) {
			b, d := jobBackend(t, call)
			seen := ""
			b.During = func(name string) {
				if name != call {
					return
				}
				b.During = nil
				d.Advance(3 * time.Second)
				d.Press("esc") // the pop-up, where it has opened
				if job.window {
					d.Press("q") // out of the window first
				}
				d.Press("q")
				seen = d.Screen()
				d.Press("x", "enter", "esc")
				if d.Quit() {
					t.Error("the dashboard closed in the middle")
				}
			}
			d.Press(job.keys...)
			d.Press(job.answer...)
			if !strings.Contains(seen, "must not be stopped") {
				t.Errorf("nobody was told to wait:\n%s", seen)
			}
			requireCalls(t, b, call)
		})
	}
}

// When one fails a pop-up says why, the dashboard stays, and r tries again.
func TestAFailedJobSaysWhy(t *testing.T) {
	for call, job := range jobs {
		t.Run(call, func(t *testing.T) {
			b, d := jobBackend(t, call)
			b.Fail[call] = errors.New("no luck today; use " + rows.Restart)
			d.Press(job.keys...)
			d.Press(job.answer...)
			if d.Quit() {
				t.Fatal("the dashboard closed")
			}
			d.RequireContains("It failed: no luck today; use", "[8] Restart Service", "Try again")
			requireCalls(t, b, call)

			delete(b.Fail, call)
			d.Press("r")
			if job.answer != nil {
				requireCalls(t, b, call) // it asks again first
			}
			d.Press(job.answer...)
			requireCalls(t, b, call, call)
		})
	}
}

// Refusing the password is no failure, and nothing has run.
func TestARefusedPasswordIsNoFailure(t *testing.T) {
	b, d := jobBackend(t, "stop")
	b.SudoOK = false
	d.Press("x", "enter")
	d.FinishExec(errors.New("exit status 1"))
	requireCalls(t, b)
	requireSaid(t, d, "No changes made: the password of this computer was not given, or")
	d.RequireAbsent("It failed", "failed]")
}

// What needs no rights asks for none.
func TestNoPasswordForNothing(t *testing.T) {
	b := fakebackend.New()
	b.Update(stopped)
	d := start(t, b)
	d.Press("x") // stopped already
	b.Update(func(s *dashboard.Snapshot) { s.Service.Firewall = system.FirewallState{} })
	d.Tick()
	d.Press("5", "enter", "2", "enter", "2", "enter")
	d.RequireContains("No supported firewall found (ufw, firewalld).")
	if got := d.Execs(); len(got) != 0 {
		t.Errorf("asked for a password: %q", got)
	}
	requireCalls(t, b)
}

func TestTurningOffStartAtBoot(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Press("4", "enter")
	if got := d.Execs(); len(got) != 1 {
		t.Fatalf("Execs = %q, want the password first", got)
	}
	requireCalls(t, b)
	d.FinishExec(nil) // and sudo need not remember it: SudoOK stays false
	requireCalls(t, b, "boot_off")
	d.RequireContains("Disabled: start the service manually after a reboot.")
}

// Every row that a message can name is there, under that name.
func TestMessagesNameRowsThatThereAre(t *testing.T) {
	for _, id := range rows.IDs() {
		b := fakebackend.New()
		b.Fail["open_web"] = errors.New("first: {row:" + id + "}")
		d := start(t, b)
		d.Press("o")
		if screen := d.Screen(); !strings.Contains(screen, "first: [") {
			t.Errorf("no row has the ID %q:\n%s", id, screen)
		}
	}
}

// So are those in an error that a window shows by itself.
func TestTheRemoteAccessWindowNamesRows(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Press("t", "2", "enter") // the login is open when the server goes away
	b.Update(func(s *dashboard.Snapshot) { s.Tailscale.Err = "not running; start it first: " + rows.Start })
	d.Tick()
	d.RequireContains("Waiting for the server", "[3] Start Service")
	d.RequireAbsent("{row:")
	d.Press("esc")
	d.RequireContains("Login", "start it first:", "[3] Start Service")
	d.RequireAbsent("{row:")
}
