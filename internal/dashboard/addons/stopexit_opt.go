package addons

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [97] Stop Service and Exit, also on Ctrl+Q. When it fails the dashboard stays open and says why.
var stopexitOpt = dashboard.Job{
	ID: "stopexit", Label: "Stop Service and Exit",
	Help: "Stops the service and closes the dashboard. To close only the dashboard, press q.",
	Ask: func(*dashboard.Ctx) dashboard.Modal {
		return &modal.Confirm[dashboard.State]{
			Title: "Stop Service and Exit?",
			Lines: []string{
				"All clients are disconnected and active uploads are aborted. Stored files are not affected.",
				"",
				"The server is unreachable through LAN and Tailscale until you open CloudVault here again. If start on boot is enabled, a reboot starts it too.",
				"",
				"To close only the dashboard, press q.",
			},
			Accept: "Stop & exit",
		}
	},
	Rights:     func(_ context.Context, s dashboard.State) error { return s.Rights("stop_for_exit") },
	Pending:    "Stopping the service...",
	Work:       func(ctx context.Context, s dashboard.State) (string, error) { return s.Service.StopForExit(ctx) },
	MustFinish: true,
	OnSuccess:  func(c *dashboard.Ctx, message string) tea.Cmd { return c.Quit("stop", message) },
}
