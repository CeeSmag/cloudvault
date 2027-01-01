package system

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/fsatomic"
	"cloudvault/internal/release"
	"cloudvault/internal/release/fakegithub"
	"cloudvault/internal/rows"
)

// webapp is a computer with the version there, "" for none, and a CloudVault that wants 2.0.0.
func webapp(t *testing.T, there string) *fakegithub.GitHub {
	t.Helper()
	savedConfig(t)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	g := fakegithub.New(t)
	for _, version := range []string{there, "2.0.0"} {
		if version == "" {
			continue
		}
		g.OfferWeb(t, version, map[string]string{"index.html": version})
		if version == there {
			if err := release.InstallWeb(t.Context(), io.Discard); err != nil {
				t.Fatal(err)
			}
		}
	}
	return g
}

func browsers(t *testing.T, on bool) {
	t.Helper()
	if err := config.Update(func(c *config.Config) { c.WebappEnabled = on }); err != nil {
		t.Fatal(err)
	}
}

func TestWebStep(t *testing.T) {
	for _, tt := range []struct {
		there string
		on    bool
		want  Step
	}{
		{"", true, Step{StepTodo, "Not installed"}}, {"1.0.0", true, Step{StepWrong, "Update"}}, {"2.0.0", true, Step{StepDone, "Installed"}},
		// Who lets no browser in needs none.
		{"", false, Step{StepOptional, "Not installed"}}, {"1.0.0", false, Step{StepOptional, "Update"}}, {"2.0.0", false, Step{StepDone, "Installed"}},
	} {
		webapp(t, tt.there)
		browsers(t, tt.on)
		cfg := *config.LoadConfig()
		svc := ReadServiceState(t.Context(), cfg)
		if got := ReadSetup(cfg, svc, RemoteStatus{}, false).Web; got != tt.want || svc.Web != tt.there {
			t.Errorf("%q, browsers %v: %+v, and %q is there", tt.there, tt.on, got, svc.Web)
		}
	}
}

// Who installs it wants to use it, also after browsers were switched off, and who removes it does
// not want to be told that it is missing.
func TestInstallAndRemoveTheWebApp(t *testing.T) {
	g := webapp(t, "1.0.0")
	browsers(t, false)
	var shown strings.Builder
	prev := TaskOutput
	t.Cleanup(func() { TaskOutput = prev })
	TaskOutput = func(context.Context) io.Writer { return &shown }
	msg, err := (Settings{}).InstallWebapp(t.Context())
	if !strings.HasPrefix(shown.String(), "Downloading from github.com") {
		t.Errorf("who waits sees %q", &shown)
	}
	if err != nil || msg != "The web app is installed. On: any browser can open your cloud, with the password." || !config.LoadConfig().WebappEnabled || release.InstalledWeb() != "2.0.0" {
		t.Errorf("%q, %v", msg, err)
	}
	msg, err = (Settings{}).InstallWebapp(t.Context())
	if err != nil || msg != "The web app is installed." || len(g.Asked()) != 2 {
		t.Errorf("once more: %q, %v, asked for %q", msg, err, g.Asked())
	}
	msg, err = (Settings{}).RemoveWebapp(t.Context())
	if err != nil || msg != "The web app is removed, and browsers are switched off. VaultDrive goes on working." || config.LoadConfig().WebappEnabled || release.InstalledWeb() != "" {
		t.Errorf("%q, %v", msg, err)
	}
}

// One that cannot be fetched changes no setting.
func TestAWebAppThatDoesNotComeChangesNothing(t *testing.T) {
	g := webapp(t, "1.0.0")
	browsers(t, false)
	g.Answer = func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(http.StatusBadGateway); return true }
	msg, err := (Settings{}).InstallWebapp(t.Context())
	if msg != "" || err == nil || !strings.Contains(err.Error(), "502 Bad Gateway") || config.LoadConfig().WebappEnabled || release.InstalledWeb() != "1.0.0" {
		t.Errorf("%q, %v", msg, err)
	}
}

// Who gives up waiting for another CloudVault is told that nothing was changed, and that is so.
func TestARemovalThatIsStoppedChangesNothing(t *testing.T) {
	webapp(t, "1.0.0")
	unlock, err := fsatomic.LockDir(t.Context(), release.WebDir(""))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	_, err = (Settings{}).RemoveWebapp(ctx)
	if err == nil || !strings.Contains(err.Error(), "nothing was changed") || !config.LoadConfig().WebappEnabled || release.InstalledWeb() != "1.0.0" {
		t.Errorf("it says %v, browsers %v, and there is %q", err, config.LoadConfig().WebappEnabled, release.InstalledWeb())
	}
}

func TestOpenWebNeedsTheWebApp(t *testing.T) {
	webapp(t, "")
	serviceOnlineIs(t, true)
	if _, err := (Service{}).OpenWeb(t.Context()); err == nil || err.Error() != "the web app is not installed. Install it first: "+rows.Webapp {
		t.Errorf("without one: %v", err)
	}
	webapp(t, "1.0.0") // until the new one is there
	if _, err := (Service{}).OpenWeb(t.Context()); err == nil || !strings.Contains(err.Error(), "blocked in tests: [http://127.0.0.1:1") {
		t.Errorf("with one: %v", err)
	}
}

func serviceOnlineIs(t *testing.T, online bool) {
	prev := serviceOnline
	t.Cleanup(func() { serviceOnline = prev })
	serviceOnline = func(string) bool { return online }
}

func TestResetKeepsTheWebAppAndUninstallRemovesIt(t *testing.T) {
	webapp(t, "2.0.0")
	commands(t)
	if _, err := (Settings{}).ResetAll(t.Context()); err != nil || release.InstalledWeb() != "2.0.0" {
		t.Errorf("after a reset there is %q: %v", release.InstalledWeb(), err)
	}
	photo := filepath.Join(release.WebDir(""), "holiday", "photo.jpg") // of somebody who keeps their files there
	if err := errors.Join(os.MkdirAll(filepath.Dir(photo), 0o700), os.WriteFile(photo, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	Uninstall(loadConfig(), "", nil, io.Discard)
	if fileExists(release.WebDir("2.0.0")) || !fileExists(photo) {
		t.Error("after an uninstall the web app is still there, or the photo is gone")
	}
	_ = os.RemoveAll(filepath.Dir(photo))
	Uninstall(loadConfig(), "", nil, io.Discard)
	if fileExists(config.DataDir()) {
		t.Error("an empty folder is left")
	}
}

// The service looks for the web app where the dashboard has put it.
func TestTheServiceKnowsTheDataFolder(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "/srv/data")
	for _, scope := range []ServiceScope{ScopeSystem, ScopeUser} {
		if unit, err := RenderUnitForScope(scope); err != nil || !strings.Contains(unit, "\nEnvironment=XDG_DATA_HOME=/srv/data\n") {
			t.Errorf("%v\n%s", errors.Join(err), unit)
		}
	}
}
