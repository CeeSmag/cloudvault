package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// Debug Logging: verbose tracing in the server's log.
var diagnosticsDebugSubopt = dashboard.Option{
	Label: "Debug Logging",
	Help:  "Sets the log level to debug. Increases log size and I/O; turn it off after troubleshooting.",
	Status: func(s dashboard.State) dashygotui.Status {
		if s.Snap.Diag.Ready {
			return s.OnOff(s.Snap.Diag.Debug, false)
		}
		return s.OnOff(s.Snap.Settings.Debug, false)
	},
	Run: func(c *dashboard.Ctx) tea.Cmd {
		return c.RunTask("debug", "Changing the log level...", c.State().Diag.ToggleDebug)
	},
}
