package addons

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/dashboard"
)

// [4] Start Automatically at Boot: turns the service's start at boot on or off.
var bootOpt = dashboard.Option{
	Label: "Start Automatically at Boot",
	Badge: func(c *dashboard.Ctx) string { return c.State().StepBadge(c, c.State().Snap.Setup.Boot) },
	Run: func(c *dashboard.Ctx) tea.Cmd {
		s := c.State()
		pending := "Turning on start at boot..."
		if s.Snap.Service.Unit.Enabled {
			pending = "Turning off start at boot..."
		}
		return s.Privileged(c, "boot", pending, s.Service.ToggleBoot)
	},
}
