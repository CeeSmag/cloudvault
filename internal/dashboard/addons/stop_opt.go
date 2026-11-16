package addons

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/dashboard"
)

// [9] Stop Server: stops the service and leaves the dashboard open; start at
// boot is unchanged.
var stopOpt = dashboard.Option{
	Label: "Stop Server",
	Badge: func(c *dashboard.Ctx) string {
		if !c.State().Snap.Service.Online {
			return c.Theme().Muted.Render("[already stopped]")
		}
		return ""
	},
	Run: func(c *dashboard.Ctx) tea.Cmd {
		s := c.State()
		return s.Privileged(c, "stop", "Stopping CloudVault...", s.Service.Stop)
	},
}
