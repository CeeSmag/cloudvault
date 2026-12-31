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
	Help: "Switches your cloud off for everybody and closes this window. To leave and keep it running, press q instead.",
	Ask: func(*dashboard.Ctx) dashboard.Modal {
		return &modal.Confirm[dashboard.State]{
			Title: "Stop CloudVault and Exit?",
			Lines: []string{
				"Your cloud stops for everybody, not just this window. Your files stay as they are.",
				"",
				"Nobody can open them, at home or away, until you open CloudVault here again. If it starts with the PC, that starts it too. What is being uploaded now is cut off.",
				"",
				"To leave and keep your cloud running, press q instead.",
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
