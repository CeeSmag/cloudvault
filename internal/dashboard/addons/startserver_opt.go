package addons

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [3] Start Service: installs CloudVault where it is not yet, or mends that, and
// starts the service. One that runs with changed settings is restarted.
var startserverOpt = dashboard.Job{
	ID: "start", Label: "Start Service",
	Help:   "Installs, repairs and starts the systemd service. It keeps running after you close the dashboard or log out.",
	Status: func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Server) },
	Changes: func(s dashboard.State) (changes []string) {
		svc := s.Snap.Service
		switch {
		case startserverRestarts(s):
			return []string{"Restarts the service to apply pending configuration changes. Active uploads and streams are interrupted."}
		case svc.Installed:
			return nil // it is only stopped
		}
		changes = []string{"Installs the binary to ~/.local/lib/cloudvault, the cloudvault command and its man page. The downloaded file can then be deleted.",
			"Creates a systemd service that listens on port " + svc.Port + " on " +
				map[bool]string{true: "all network interfaces.", false: "localhost only."}[svc.OnNetwork],
			"Adds a desktop entry and a system tray icon that starts at login."}
		if s.Snap.Service.Update.On {
			changes = append(changes, "Checks the GitHub releases once every 24 hours. Update Check in Settings turns this off.")
		}
		if svc.AsRoot {
			changes = append(changes, "Running as root: the service will also run as root. A dedicated non-root user account is recommended.")
		}
		if svc.OnNetwork && len(svc.LAN) == 0 {
			changes = append(changes, "No private LAN address found. On a public server (VPS) the HTTP port is exposed to the internet, protected only by the master password. "+
				"To prevent this, set Listen Address to 127.0.0.1:"+svc.Port+" and use Tailscale.")
		}
		return changes
	},
	Rights: func(_ context.Context, s dashboard.State) error {
		return s.Rights(map[bool]string{true: "restart", false: "start"}[startserverRestarts(s)])
	},
	Pending: "Starting the service...",
	Work: func(ctx context.Context, s dashboard.State) (string, error) {
		if startserverRestarts(s) {
			return s.Service.Restart(ctx)
		}
		return s.Service.Start(ctx)
	},
	MustFinish: true, // it may be repairing the service's files
	WhenDone: func(c *dashboard.Ctx) tea.Cmd {
		c.Flash("Service is already running. To restart it: " + c.RowRef("restart") + ".")
		return nil
	},
}

// startserverRestarts reports whether the service runs and does not use the settings of now.
func startserverRestarts(s dashboard.State) bool {
	return s.Snap.Service.Unit.Active && s.Snap.Service.Pending.Any()
}
