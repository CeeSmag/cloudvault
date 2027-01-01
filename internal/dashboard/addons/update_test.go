package addons

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/CeeSmag/dashygotui/dashtest"
	"github.com/CeeSmag/dashygotui/store"

	"cloudvault/internal/dashboard"
	"cloudvault/internal/dashboard/fakebackend"
	"cloudvault/internal/system"
)

const nextVersion = "2027.1.5.2"

// withNew is a computer that knows of a new version, as change says.
func withNew(change func(*system.Update)) *fakebackend.Backend {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) {
		s.Service.Update = system.Update{Now: "2027.1.1.1", New: nextVersion, On: true, Size: "38.2 MB", Looked: time.Now().Add(-3*time.Hour - time.Minute),
			News: []string{"Videos from an iPhone start sooner.", "The trash shows who deleted a file."}}
		if change != nil {
			change(&s.Service.Update)
		}
	})
	return b
}

func none(u *system.Update) { u.New, u.News, u.Size = "", nil, "" }

// It is told where nobody can miss it, below everything that is wrong, and leads to the question.
func TestANewVersionIsTold(t *testing.T) {
	b := withNew(nil)
	b.Update(func(s *dashboard.Snapshot) { s.Setup.Boot = system.Step{State: system.StepTodo, Detail: "Off"} })
	d := start(t, b)
	d.Resize(80, 24)
	d.RequireContains("v2027.1.1.1, new: "+nextVersion, "Start on boot disabled", "! New release: "+nextVersion, "Install update", "2 issues")
	if screen := d.Screen(); strings.Index(screen, "! New release") < strings.Index(screen, "! Start on boot") {
		t.Errorf("it comes before what is wrong:\n%s", screen)
	}
	if colourOf(t, d, "new: "+nextVersion) != colourOf(t, d, "! New release") || colourOf(t, d, "new: "+nextVersion) == colourOf(t, d, "v2027.1.1.1") {
		t.Errorf("the new version is not yellow in the top line: %q", d.Raw())
	}
	d.Press("end", "enter")
	requireSaid(t, d, "Release notes: Videos from an iPhone start sooner. The trash shows")
	d.Press("f")
	d.RequireContains("Install " + nextVersion + "?")
	requireCalls(t, b)
}

// colourOf is the colour that text has on the screen.
func colourOf(t *testing.T, d *dashtest.Driver, text string) string {
	t.Helper()
	before, _, ok := strings.Cut(d.Raw(), text)
	if !ok {
		t.Fatalf("no %q in %q", text, d.Raw())
	}
	return before[strings.LastIndex(before, "\x1b["):]
}

// Who does not want to hear of it does not, and can still look and install.
func TestUpdateCheckOff(t *testing.T) {
	b := withNew(func(u *system.Update) { u.On = false })
	d := start(t, b)
	d.Resize(80, 24)
	d.RequireContains("No issues detected.")
	d.RequireAbsent("new: ", "New release", "1 issue")
	d.Press("tab")
	requireSaid(t, d, "[27] Update [! "+nextVersion+"]", "[28] Update Check [Off]")
	d.Type("28")
	d.Press("enter", "home", "enter")
	requireCalls(t, b, "set_update_check on")
}

func TestTheRowsOfUpdates(t *testing.T) {
	for name, tt := range map[string]struct {
		change       func(*system.Update)
		row27, row28 string
	}{
		"there is one":  {nil, "[! " + nextVersion + "]", "[✓ On]"},
		"none":          {none, "[- Up to date]", "[✓ On]"},
		"nobody looked": {func(u *system.Update) { none(u); u.Looked, u.On = time.Time{}, false }, "[- Unknown]", "[Off]"},
	} {
		t.Run(name, func(t *testing.T) {
			d := start(t, withNew(tt.change))
			d.Resize(80, 24)
			d.Press("tab")
			requireSaid(t, d, "[27] Update "+tt.row27, "[28] Update Check "+tt.row28)
		})
	}
}

// One that did not work here is not offered as if nothing had happened.
func TestAVersionThatDidNotWorkHere(t *testing.T) {
	d := start(t, withNew(func(u *system.Update) { u.Failed = true }))
	d.RequireContains("! New release: "+nextVersion, "Retry the update")
	d.Press("enter")
	requireSaid(t, d, "This version was installed before and failed to start.", "A power loss during the update", "You can install it again. Release notes: Videos")
	d.Press("f")
	d.RequireContains("Install "+nextVersion+"?", "This version was installed before and failed to start.")
}

// The row looks at once when there is nothing to install.
func TestLookNow(t *testing.T) {
	for name, looked := range map[string]time.Time{"again": time.Now(), "for the first time": {}} {
		t.Run(name, func(t *testing.T) {
			b := withNew(func(u *system.Update) { none(u); u.Looked = looked })
			d := start(t, b)
			d.Press("tab")
			d.Type("27")
			d.Press("enter")
			requireCalls(t, b, "look_for_update")
			d.RequireContains("CloudVault is up to date.")
			if d.Quit() {
				t.Error("the dashboard ends")
			}
		})
	}
}

// What is new, how large it is and what it means is said first, and the new dashboard comes after it.
func TestInstallANewVersion(t *testing.T) {
	b := withNew(nil)
	d := start(t, b)
	d.Resize(80, 24)
	d.Press("tab")
	d.Type("27")
	d.Press("enter")
	d.RequireContains("Install 2027.1.5.2?", "│ - Videos from an iPhone start sooner. ", "│ - The trash shows who deleted a file. ", "Download: 38.2 MB from github.com", "a few seconds of downtime", "streams are interrupted", "rolls back to", "2027.1.1.1 automatically")
	d.Press("esc")
	requireCalls(t, b)
	d.Press("enter")
	b.Update(func(s *dashboard.Snapshot) { s.Service.Update.New = "2027.1.6.1" }) // while the question stands
	d.Tick()
	d.Press("enter")
	requireCalls(t, b, "install_update "+nextVersion)
	if len(d.Execs()) != 0 {
		t.Errorf("it asks for a password: %q", d.Execs())
	}
	if !d.Quit() || d.Exit().Reason != "update" || d.Exit().Message != "CloudVault "+nextVersion+" is installed." {
		t.Errorf("quit %v, %+v", d.Quit(), d.Exit())
	}
}

// One that did not work says so, and trying again asks again.
func TestAnUpdateThatWentBack(t *testing.T) {
	b := withNew(nil)
	b.Fail["install_update"] = errors.New("version 2027.1.5.2 did not start on this computer, so 2027.1.1.1 is back and runs. {row:diagnostics} says why")
	d := start(t, b)
	d.Press("tab")
	d.Type("27")
	d.Press("enter", "enter")
	requireSaid(t, d, "It failed: version 2027.1.5.2 did not start", "2027.1.1.1 is back", "[16] Diagnostics says why")
	b.Update(func(s *dashboard.Snapshot) { s.Service.Update.New = "2027.1.6.1" })
	d.Tick()
	d.Press("r")
	d.RequireContains("Install 2027.1.6.1?")
	d.Press("enter")
	requireCalls(t, b, "install_update "+nextVersion, "install_update 2027.1.6.1")
	if d.Quit() {
		t.Error("the dashboard ends")
	}
}

// From Overview it ends in the same window, and nothing else stands in front of it or behind it.
func TestAnUpdateFromTheOverviewThatFails(t *testing.T) {
	b := withNew(nil)
	b.Fail["install_update"] = errors.New("what came is not the right file and was thrown away; try again later")
	d := start(t, b)
	d.Resize(80, 24)
	d.Press("enter", "f", "enter")
	d.RequireContains("Update", "✗ It failed: what came is not the right file", "Try again")
	d.Press("esc")
	d.RequireAbsent("It failed", "Details", "[f]")
}

// Where CloudVault does not install it by itself it says what to do, and Enter does nothing.
func TestAnUpdateByHand(t *testing.T) {
	b := withNew(func(u *system.Update) { u.ByHand = "This CloudVault came with a package of this system." })
	d := start(t, b)
	d.RequireContains("See instructions")
	d.Press("tab")
	d.Type("27")
	d.Press("enter")
	requireSaid(t, d, "Update Available: "+nextVersion, "- Videos from an iPhone start sooner.", "came with a package")
	d.RequireAbsent("Install 2027")
	d.Press("enter")
	requireCalls(t, b)
}

// The new version says that it is installed, in a pop-up that stays until it was read, and once.
func TestTheNewVersionSaysThatItIsInstalled(t *testing.T) {
	const news = "Version " + nextVersion + " is installed and the service is running it."
	b := fakebackend.New()
	b.Fail["read"] = errors.New("line 3 has a comma too many") // also when nothing else is known
	deps := b.Deps()
	deps.Installed = news
	d := dashtest.New(t, dashboard.Config(store.NewMemory(), deps, Map()), 80, 24)
	d.RequireContains(news)
	d.Tick()
	d.Advance(time.Minute)
	d.RequireContains(news)
	d.Press("enter")
	d.RequireAbsent(news)
	d.Press("tab", "shift+tab")
	d.RequireContains("[● Overview]")
	d.RequireAbsent(news)
	start(t, fakebackend.New()).RequireAbsent("is installed.")
}
