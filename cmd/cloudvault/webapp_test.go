package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/CeeSmag/dashygotui/dashtest"
	"github.com/CeeSmag/dashygotui/store"

	"cloudvault/internal/api"
	"cloudvault/internal/api/localapi"
	"cloudvault/internal/cli"
	"cloudvault/internal/config"
	"cloudvault/internal/dashboard"
	"cloudvault/internal/dashboard/addons"
	"cloudvault/internal/release"
	"cloudvault/internal/release/fakegithub"
	"cloudvault/internal/system"
)

// webServer is the real server over a home of its own, which runs to the end of the test. It
// returns what a browser gets at path, and the server itself.
func webServer(t *testing.T) (get func(path string) (status int, body string), server *api.Server) {
	t.Helper()
	cfg, _ := diskCloud(t)
	t.Setenv("XDG_DATA_HOME", filepath.Join(config.GetUserHome(), ".local", "share"))
	t.Setenv("PATH", t.TempDir()) // no systemctl, and no sudo
	srv := httptest.NewUnstartedServer(nil)
	cfg.ListenAddr = srv.Listener.Addr().String()
	hash, err := config.HashPassword("test-password")
	if err != nil {
		t.Fatal(err)
	}
	cfg.MasterPassword = hash
	// The server measures another number of files at once than the saved one, as on most computers.
	cfg.UploadWorkers = system.Evaluate(cfg.StorageDir).OptimalWorkers%runtime.NumCPU() + 1
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	st, _, err := initServerStorage(cfg)
	if err != nil {
		t.Fatal(err)
	}
	server, tailnet, err := buildServerRuntime(cfg, st)
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = server.Routes()
	srv.Start()
	t.Cleanup(func() {
		srv.Close()
		teardownServerResources(st, server, tailnet, make(chan struct{}), &sync.WaitGroup{})
	})
	return func(path string) (int, string) {
		t.Helper()
		resp, err := srv.Client().Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(body)
	}, server
}

// Every "config set" has the server read its settings again. The number of files at once that it
// has measured stays, until the user chooses one.
func TestFilesAtOnceAfterAReload(t *testing.T) {
	_, server := webServer(t)
	uses := func(want int) {
		t.Helper()
		a, err := localapi.NewClient().GetSettings(t.Context(), *config.LoadConfig())
		if err != nil || a.UploadWorkers != want {
			t.Errorf("the server uses %d, %v, want %d", a.UploadWorkers, err, want)
		}
	}
	saved := config.LoadConfig()
	measured := system.Evaluate(saved.StorageDir).OptimalWorkers
	uses(measured)
	reloadSettings(server)
	uses(measured)
	d := cli.DefaultDeps()
	d.Stdout, d.Stderr = io.Discard, io.Discard
	// The real one signals every CloudVault that runs on this computer.
	d.ReloadService = func(context.Context) (string, error) { reloadSettings(server); return "", nil }
	if code := cli.Run(t.Context(), []string{"config", "set", "upload_workers", strconv.Itoa(saved.UploadWorkers)}, d); code != cli.ExitOK {
		t.Fatalf("config set = %d", code)
	}
	uses(saved.UploadWorkers)
}

// The whole way of the web app over the real server, dashboard and commands. Only GitHub is a
// stand-in.
func TestTheWholeWayOfTheWebApp(t *testing.T) {
	get, _ := webServer(t)
	g := fakegithub.New(t)
	page := func(when string, wantStatus int, want string) {
		t.Helper()
		if status, body := get("/"); status != wantStatus || !strings.Contains(body, want) {
			t.Fatalf("%s a browser gets %d %s", when, status, body)
		}
		if status, _ := get("/api/ping"); status != http.StatusOK {
			t.Fatalf("%s VaultDrive gets %d", when, status)
		}
	}
	command := func(line, want string, code int) {
		t.Helper()
		var out bytes.Buffer
		d := cli.DefaultDeps()
		d.Stdout, d.Stderr = &out, &out
		if got := cli.Run(t.Context(), strings.Fields(line), d); got != code || !strings.Contains(out.String(), want) {
			t.Fatalf("cloudvault %s = %d\n%s", line, got, &out)
		}
	}
	d := dashtest.New(t, dashboard.Config(store.NewMemory(), newDashboardDeps(false), addons.Map()), 120, 45)
	g.OfferWeb(t, "1.0.0", map[string]string{"index.html": "<html>the first one</html>", "assets/app.js": "x"})

	d.Tick()
	page("before", http.StatusOK, "The web app is not installed")
	d.RequireContains("Web app not installed", "Install it")
	command("doctor", "[WARN] Web App                Not installed", cli.ExitError)

	d.Press("enter", "f")
	d.RequireContains("Browser Access", "Downloads it from github.com")
	d.Press("enter")
	d.Tick()
	d.RequireContains("The web app is installed.", "This PC  http://127.0.0.1:")
	d.Press("esc")
	page("then", http.StatusOK, "the first one")
	if status, body := get("/assets/app.js"); status != http.StatusOK || body != "x" {
		t.Errorf("its script is %d %s", status, body)
	}
	command("doctor", "[PASS] Web App                Installed", cli.ExitError) // there is no ffmpeg

	// A new CloudVault, and one more try than it needs.
	g.OfferWeb(t, "2.0.0", map[string]string{"index.html": "<html>the second one</html>"})
	d.Tick()
	d.RequireContains("Web app of another version", "Get the new one")
	page("until the new one is there", http.StatusOK, "the first one")
	answer := g.Answer
	g.Answer = func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(http.StatusTeapot); return true }
	command("webapp install", "Error: github.com does not give it out now (418 I'm a teapot); try again later", cli.ExitError)
	page("after a download that failed", http.StatusOK, "the first one")
	g.Answer = answer
	command("webapp install", "Download the web app...\nFrom github.com (0.0 MB)\nInstall the web app...\nThe web app is installed.", cli.ExitOK)
	page("after the command", http.StatusOK, "the second one")

	// Off and on reach the server at once, and so does the end.
	d.Press("tab")
	d.Tick()
	d.RequireContains("[✓ On]")
	d.Type("15")
	d.Press("enter", "2", "enter")
	page("switched off", http.StatusNotFound, "404 Not Found")
	command("webapp install", "The web app is installed. On: any browser can open your cloud", cli.ExitOK)
	page("installed again", http.StatusOK, "the second one")
	d.Tick()
	d.Type("15")
	d.Press("enter", "3", "enter")
	page("removed", http.StatusNotFound, "404 Not Found")
	if release.InstalledWeb() != "" || len(g.Asked()) != 2 {
		t.Errorf("there is %q, and GitHub was asked for %q", release.InstalledWeb(), g.Asked())
	}
	if _, err := (system.Settings{}).SetWebapp(t.Context(), "on"); err != nil {
		t.Fatal(err)
	}
	page("let in without it", http.StatusOK, "The web app is not installed")
}
