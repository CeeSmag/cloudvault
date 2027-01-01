package cli_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"cloudvault/internal/cli"
	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/release"
	"cloudvault/internal/release/fakegithub"
	"cloudvault/internal/rows"
)

func TestWebappCommand(t *testing.T) {
	g := fakegithub.New(t)
	cfg := config.DefaultConfig()
	fc := &fakeLocalClient{}
	d, out, errOut := testDeps(t, cfg, fc)
	g.OfferWeb(t, "1.0.0", map[string]string{"index.html": "x"})
	d.InstallWebapp = func(ctx context.Context) (string, error) { return "It is there.", release.InstallWeb(ctx, io.Discard) }
	d.RemoveWebapp = func(ctx context.Context) (string, error) { return "It is gone.", release.RemoveWeb(ctx) }
	run := func(command, want string, code int) {
		t.Helper()
		out.Reset()
		errOut.Reset()
		if got := cli.Run(t.Context(), strings.Fields(command), d); got != code || !strings.Contains(out.String()+errOut.String(), want) {
			t.Errorf("%s = %d %s%s", command, got, out, errOut)
		}
	}
	version := func(want string) {
		t.Helper()
		var status struct {
			Version string `json:"webapp_version"`
		}
		if run("status --json", "", cli.ExitOK); json.Unmarshal(out.Bytes(), &status) != nil || status.Version != want {
			t.Errorf("status --json names %q: %s", status.Version, out)
		}
	}
	const usage = "Usage: cloudvault webapp <install|remove>"
	run("webapp", usage, cli.ExitUsage)
	run("webapp status", usage, cli.ExitUsage)
	run("webapp install now", usage, cli.ExitUsage)
	run("help webapp", usage, cli.ExitOK)
	for _, shell := range []string{"bash", "zsh", "fish"} {
		run("completion "+shell, "install remove", cli.ExitOK)
	}

	fc.doctor = diag.DoctorReport{OverallStatus: "HEALTHY"}
	run("doctor", "[WARN] Web App                Not installed\n         error: cloudvault webapp install helps", cli.ExitError)
	run("status", "Web app:    Not installed", cli.ExitOK)
	version("")
	run("webapp install", "It is there.", cli.ExitOK)
	run("doctor", "[PASS] Web App                Installed", cli.ExitOK)
	run("status", "Web app:    Installed", cli.ExitOK)
	version("1.0.0")

	g.OfferWeb(t, "2.0.0", map[string]string{"index.html": "x"})
	run("doctor", "[WARN] Web App                Update", cli.ExitError)
	run("status", "Web app:    Update", cli.ExitOK)
	cfg.WebappEnabled = false // who lets no browser in misses nothing
	run("doctor", "[PASS] Web App                Update", cli.ExitOK)

	run("webapp remove", "It is gone.", cli.ExitOK)
	d.InstallWebapp = func(context.Context) (string, error) { return "", errors.New("no luck; try " + rows.Start) }
	run("webapp install", "Error: no luck; try cloudvault start", cli.ExitError)
}

// Who installs or restarts CloudVault at a command line hears that browsers find nothing yet.
func TestInstallAndRestartNameTheMissingWebApp(t *testing.T) {
	g, cfg := fakegithub.New(t), config.DefaultConfig()
	d, out, _ := testDeps(t, cfg, &fakeLocalClient{})
	g.OfferWeb(t, "1.0.0", map[string]string{"index.html": "x"})
	says := func(want bool) {
		t.Helper()
		for _, command := range []string{"install", "restart"} {
			out.Reset()
			if code := cli.Run(t.Context(), []string{command}, d); code != cli.ExitOK || strings.Contains(out.String(), "Browsers need the web app, which is not installed: cloudvault webapp install\n") != want {
				t.Errorf("%s = %d %s", command, code, out)
			}
		}
	}
	says(true)
	cfg.WebappEnabled = false
	says(false)
	cfg.WebappEnabled = true
	if err := release.InstallWeb(t.Context(), io.Discard); err != nil {
		t.Fatal(err)
	}
	says(false)
}
