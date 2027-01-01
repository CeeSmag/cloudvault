package addons

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [26] Disable Sleep: a host that is suspended serves nobody. Opened when it is on,
// it asks whether to enable sleep again.
var awakeOpt = dashboard.Job{
	ID: "awake", Label: "Disable Sleep",
	Help:   "Disables suspend and hibernation in systemd (sleep.conf.d), also with the lid closed, so the server stays reachable. Not recommended for laptops.",
	Status: func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Awake) },
	Changes: func(dashboard.State) []string {
		return []string{"Adds a systemd override (sleep.conf.d) that disables suspend and hibernation, also with the lid closed. The screen still turns off."}
	},
	Rights:  func(_ context.Context, s dashboard.State) error { return s.Rights("awake") },
	Pending: "Disabling system sleep...",
	Work:    func(ctx context.Context, s dashboard.State) (string, error) { return s.Service.KeepAwake(ctx, true) },
	WhenDone: func(c *dashboard.Ctx) tea.Cmd {
		return c.Ask(&modal.Confirm[dashboard.State]{
			Title: "Enable Sleep?", Accept: "Enable sleep",
			Lines: []string{"Removes the systemd override (sleep.conf.d). The server is unreachable while the host is suspended."},
		}, func(c *dashboard.Ctx) tea.Cmd {
			s := c.State()
			off := func(ctx context.Context) (string, error) { return s.Service.KeepAwake(ctx, false) }
			return c.RunTask("awake", "Enabling system sleep...", s.Privileged("awake", off))
		})
	},
}
