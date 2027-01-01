package cli_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/cli"
	"cloudvault/internal/config"
	"cloudvault/internal/rows"
	"cloudvault/internal/system"
)

// A message that names a row of the dashboard says at a command line what to do
// there, whichever command it comes from.
func TestMessagesNameNoRowsAtTheCommandLine(t *testing.T) {
	said, failed := "Done. Now: "+rows.Start, errors.New("no luck; try "+rows.Start)
	for _, command := range []string{
		"start", "stop", "restart", "reload", "service boot on", "service install", "service uninstall", "status",
		"tailscale status", "tailscale url", "tailscale enable", "tailscale https on", "config set tailscale_https true", "config set debug true", "config set listen_addr 127.0.0.1:9000", "doctor", "webapp install", "webapp remove",
	} {
		for _, err := range []error{nil, failed} {
			t.Run(command, func(t *testing.T) {
				d, out, errOut := testDeps(t, config.DefaultConfig(), &fakeLocalClient{updateErr: err, tailscaleErr: err})
				action := func(context.Context, system.ServiceScope) (string, error) { return said, err }
				d.StartService, d.StopService, d.RestartService = action, action, action
				d.ReloadService = func(context.Context) (string, error) { return said, err }
				d.SetBootEnabled = func(system.ServiceScope, bool) (string, error) { return said, err }
				d.InstallService = func(system.ServiceScope, config.Config, io.Writer) error { return err }
				d.UninstallService = func(system.ServiceScope, io.Writer) error { return err }
				d.CheckStorage = func(config.Config) error { return err }
				d.CheckListen = func(string) error { return err }
				d.InstallWebapp, d.RemoveWebapp = d.ReloadService, d.ReloadService
				cli.Run(t.Context(), strings.Fields(command), d)
				all := out.String() + errOut.String()
				if strings.Contains(all, "{row:") {
					t.Errorf("it says %q", all)
				}
				if err != nil && !strings.Contains(all, "no luck; try cloudvault start") {
					t.Errorf("it does not say what to do: %q", all)
				}
			})
		}
	}
	for _, err := range []error{localapi.ErrServiceDown, localapi.ErrStalePassword} {
		if plain := rows.Plain(err.Error()); !strings.Contains(plain, ": cloudvault ") {
			t.Errorf("%q names no command", plain)
		}
	}
}
