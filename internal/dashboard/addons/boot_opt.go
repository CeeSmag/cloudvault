package addons

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [4] Start With the PC: turns the service's start at boot on or off.
var bootOpt = dashboard.Job{
	ID: "boot", Label: "Start With the PC",
	Help:       "Your cloud starts by itself when this computer does, also after a reboot or a power cut. Without it somebody has to start it by hand.",
	Status:     func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Boot) },
	Rights:     func(_ context.Context, s dashboard.State) error { return s.Rights("boot") },
	Pending:    "Switching the start with the PC on...",
	Work:       func(ctx context.Context, s dashboard.State) (string, error) { return s.Service.SetBoot(ctx, true) },
	MustFinish: true, // it may install the service first
	WhenDone: func(c *dashboard.Ctx) tea.Cmd {
		s := c.State()
		off := func(ctx context.Context) (string, error) { return s.Service.SetBoot(ctx, false) }
		return c.RunTask("boot", "Switching the start with the PC off...", s.Privileged("boot", off))
	},
}
