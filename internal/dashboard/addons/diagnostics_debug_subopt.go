package addons

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/dashboard"
)

// Detailed Debug Logging On / Off: verbose tracing in the server's log.
var diagnosticsDebugSubopt = dashboard.Option{
	Label: "Detailed Debug Logging On / Off",
	Badge: func(c *dashboard.Ctx) string {
		s := c.State().Snap
		if s.Diag.Ready {
			return c.OnOff(s.Diag.Debug)
		}
		return c.OnOff(s.Settings.Debug)
	},
	Run: func(c *dashboard.Ctx) tea.Cmd {
		return c.RunTask("debug", "Switching debug logging...", c.State().Diag.ToggleDebug)
	},
}
