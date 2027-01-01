package addons

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"cloudvault/internal/config"
	"cloudvault/internal/dashboard"
	"cloudvault/internal/dashboard/fakebackend"
	"cloudvault/internal/release"
	"cloudvault/internal/system"
)

// webAt is a computer with the web app like this: the version that is there, "" for none, and
// whether browsers are let in. What is done to it can be seen at the next look.
func webAt(version string, on bool) *fakebackend.Backend {
	b := fakebackend.New()
	set := func(version string, on bool) {
		b.Update(func(s *dashboard.Snapshot) {
			s.Service.Web, s.Settings.Webapp = version, on
			s.Setup.Web = system.ReadSetup(config.Config{WebappEnabled: on}, s.Service, system.RemoteStatus{}, false).Web
		})
	}
	set(version, on)
	b.During = func(call string) {
		switch call {
		case "install_webapp":
			set(release.Web.Version, true)
		case "remove_webapp":
			set("", false)
		}
	}
	return b
}

const oldWeb = "0.1"

// Row [15] says how it stands and offers what fits, each with one number and Enter.
func TestBrowserAccess(t *testing.T) {
	const install, update, on, off, remove = "Install the web app", "Install the new web app", "On (recommended)", "[2] Off", "Remove the web app"
	for name, tt := range map[string]struct {
		version string
		on      bool
		says    string
		offers  []string
		not     []string
		calls   []string // of each offer
	}{
		"not installed":      {"", true, "[- Not installed]", []string{install, off}, []string{on, remove}, []string{"install_webapp", "set_webapp off"}},
		"off, and not there": {"", false, "[Off]", []string{install}, []string{on, off, remove}, []string{"install_webapp"}},
		"on":                 {release.Web.Version, true, "[✓ On]", []string{on, off, remove}, []string{install, update}, []string{"set_webapp on", "set_webapp off", "remove_webapp"}},
		"off":                {release.Web.Version, false, "[Off]", []string{on, off, remove}, []string{install, update}, []string{"set_webapp on", "set_webapp off", "remove_webapp"}},
		"an old one":         {oldWeb, true, "[! Update]", []string{update, off, remove}, []string{on}, []string{"install_webapp", "set_webapp off", "remove_webapp"}},
		"an old one, off":    {oldWeb, false, "[Off]", []string{on, off, remove}, []string{update}, []string{"set_webapp on", "set_webapp off", "remove_webapp"}},
	} {
		t.Run(name, func(t *testing.T) {
			for i, call := range tt.calls {
				b := webAt(tt.version, tt.on)
				d := start(t, b)
				d.Press("tab")
				if screen := oneLine(d.Screen()); !strings.Contains(screen, "Browser Access "+tt.says) {
					t.Fatalf("no %q in\n%s", tt.says, d.Screen())
				}
				d.Type("15")
				d.Press("enter")
				requireCalls(t, b)
				d.RequireContains(tt.offers...)
				d.RequireAbsent(tt.not...)
				if strings.Contains(call, "install_") {
					d.RequireContains("Downloads it from " + release.WebSource())
				}
				d.Type(fmt.Sprint(i + 1))
				d.Press("enter")
				requireCalls(t, b, call)
			}
		})
	}
}

// A download that failed says why, in the list, where the next Enter tries again.
func TestADownloadThatFails(t *testing.T) {
	b := webAt("", true)
	b.Fail["install_webapp"] = errors.New("github.com could not be reached")
	d := start(t, b)
	d.Press("tab")
	d.Type("15")
	d.Press("enter", "enter")
	d.RequireContains("github.com could not be reached", "Install the web app", release.WebSource())
	delete(b.Fail, "install_webapp")
	d.Press("enter")
	requireCalls(t, b, "install_webapp", "install_webapp")
	d.RequireContains("[✓ On]")
	if len(d.Execs()) != 0 {
		t.Errorf("it asks for a password: %q", d.Execs())
	}
}

// My Cloud says that it is missing, leads there, and does not show an address that nobody can use.
func TestMyCloudSaysThatTheWebAppIsMissing(t *testing.T) {
	d, b := startWith(t, func(c *config.Config, s *dashboard.Snapshot, _ *system.RemoteStatus) {
		c.WebappEnabled, s.Service.Web = true, ""
	})
	d.RequireContains("Web app not installed", "Install it", "the web app is not installed, VaultDrive works", "[- Web app not installed]", "http://192.0.2.10:8080  (VaultDrive only)")
	d.RequireAbsent("http://127.0.0.1:8080")
	d.Press("enter")
	requireSaid(t, d, "Browsers find only a page that says so")
	d.Press("f")
	d.RequireContains("Browser Access", "Downloads it from "+release.WebSource())
	d.Press("enter")
	requireCalls(t, b, "install_webapp")
}

// The step of the setup is ticked, and who uses only VaultDrive can leave it out.
func TestTheStepOfTheWebApp(t *testing.T) {
	b := newComputer()
	d := setupWindow(t, b, 80, 60)
	requireSaid(t, d, "5. Let Phones at Home In", "6. Web App", "Downloads it from "+release.WebSource()+", so that phones and computers can open your files in a browser.", "7. Video Tools")
	b.SudoOK = true
	for range 6 {
		d.Press("down")
	}
	d.Press("space", "home")
	requireSaid(t, d, "Left out: Web App")
	answerQuestions(t, d)
	for range 12 {
		d.Tick()
	}
	if b.Called("install_webapp") {
		t.Errorf("it was left out: %q", b.Calls())
	}
	d.RequireContains("1 left out")
}
