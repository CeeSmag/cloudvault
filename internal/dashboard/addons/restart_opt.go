package addons

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/dashboard"
)

// [8] Restart Server: restarts the service, which applies saved settings it
// only reads when it starts.
var restartOpt = dashboard.Option{
	Label: "Restart Server",
	Badge: func(c *dashboard.Ctx) string {
		if c.State().Snap.Service.Pending.Any() {
			return c.Theme().Amber.Render("[restart to apply]")
		}
		return ""
	},
	Run: func(c *dashboard.Ctx) tea.Cmd {
		s := c.State()
		return s.Privileged(c, "restart", "Restarting CloudVault...", s.Service.Restart)
	},
}
