package addons

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [26] Stay Awake: a computer that sleeps serves nobody. Opened when it is on,
// it asks whether to let the computer sleep again.
var awakeOpt = dashboard.Job{
	ID: "awake", Label: "Stay Awake",
	Help:   "While this computer sleeps, nobody can open your cloud. For a computer that is only for this, and not for a laptop that you carry around.",
	Status: func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Awake) },
	Changes: func(dashboard.State) []string {
		return []string{"This computer no longer goes to sleep, also with the lid closed. The screen still turns off."}
	},
	Rights:  func(_ context.Context, s dashboard.State) error { return s.Rights("awake") },
	Pending: "Switching sleep off...",
	Work:    func(ctx context.Context, s dashboard.State) (string, error) { return s.Service.KeepAwake(ctx, true) },
	WhenDone: func(c *dashboard.Ctx) tea.Cmd {
		return c.Ask(&modal.Confirm[dashboard.State]{
			Title: "Let This Computer Sleep Again?", Accept: "Let it sleep",
			Lines: []string{"It goes to sleep as it did before. While it sleeps, nobody can open your cloud."},
		}, func(c *dashboard.Ctx) tea.Cmd {
			s := c.State()
			off := func(ctx context.Context) (string, error) { return s.Service.KeepAwake(ctx, false) }
			return c.RunTask("awake", "Switching sleep on again...", s.Privileged("awake", off))
		})
	},
}
