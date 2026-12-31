package addons

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [97] Stop CloudVault and Exit, also on Ctrl+Q. When it fails the dashboard stays open and says why.
var stopexitOpt = dashboard.Job{
	ID: "stopexit", Label: "Stop CloudVault and Exit",
	Ask: func(*dashboard.Ctx) dashboard.Modal {
		return &modal.Confirm[dashboard.State]{
			Title: "Stop CloudVault and Exit?",
			Lines: []string{
				"This stops the CloudVault service for everybody, not just this dashboard. Your files are untouched.",
				"",
				"- The web app stops working on every device.",
				"- VaultDrive disconnects and uploads in progress fail.",
				"- Remote access over Tailscale stops.",
				"- The tray icon closes.",
				"",
				"Start at boot stays as it is set. The next time you open the dashboard, the service and the tray icon start again.",
				"",
				"To leave the dashboard and keep CloudVault running, press q instead.",
			},
			Accept: "Stop & exit",
		}
	},
	Rights:     func(_ context.Context, s dashboard.State) error { return s.Rights("stop_for_exit") },
	Pending:    "Stopping CloudVault...",
	Work:       func(ctx context.Context, s dashboard.State) (string, error) { return s.Service.StopForExit(ctx) },
	MustFinish: true,
	OnSuccess:  func(c *dashboard.Ctx, message string) tea.Cmd { return c.Quit("stop", message) },
}
