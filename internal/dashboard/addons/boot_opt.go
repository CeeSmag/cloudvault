package addons

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [4] Start Automatically at Boot: turns the service's start at boot on or off.
var bootOpt = dashboard.Job{
	ID: "boot", Label: "Start Automatically at Boot",
	Status:     func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Boot) },
	Rights:     func(_ context.Context, s dashboard.State) error { return s.Rights("boot") },
	Pending:    "Turning on start at boot...",
	Work:       func(ctx context.Context, s dashboard.State) (string, error) { return s.Service.SetBoot(ctx, true) },
	MustFinish: true, // it may install the service first
	WhenDone: func(c *dashboard.Ctx) tea.Cmd {
		s := c.State()
		off := func(ctx context.Context) (string, error) { return s.Service.SetBoot(ctx, false) }
		return c.RunTask("boot", "Turning off start at boot...", s.Privileged("boot", off))
	},
}
