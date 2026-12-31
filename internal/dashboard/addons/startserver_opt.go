package addons

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [3] Start CloudVault: repairs the installation and starts the service.
var startserverOpt = dashboard.Job{
	ID: "start", Label: "Start CloudVault",
	Help:       "Switches your cloud on, so that you can reach your files. It also mends an installation that is broken.",
	Status:     func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Server) },
	Rights:     func(_ context.Context, s dashboard.State) error { return s.Rights("start") },
	Pending:    "Starting CloudVault...",
	Work:       func(ctx context.Context, s dashboard.State) (string, error) { return s.Service.Start(ctx) },
	MustFinish: true, // it may be repairing the service's files
	WhenDone: func(c *dashboard.Ctx) tea.Cmd {
		c.Flash("Your cloud is on already. To restart it: " + c.RowRef("restart") + ".")
		return nil
	},
}
