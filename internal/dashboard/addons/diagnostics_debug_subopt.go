package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// Detailed Log: verbose tracing in the server's log.
var diagnosticsDebugSubopt = dashboard.Option{
	Label: "Detailed Log",
	Help:  "Writes much more into the log, for somebody who looks for a fault (debug). Switch it off again afterwards: it takes space and time.",
	Status: func(s dashboard.State) dashygotui.Status {
		if s.Snap.Diag.Ready {
			return s.OnOff(s.Snap.Diag.Debug, false)
		}
		return s.OnOff(s.Snap.Settings.Debug, false)
	},
	Run: func(c *dashboard.Ctx) tea.Cmd {
		return c.RunTask("debug", "Switching the detailed log...", c.State().Diag.ToggleDebug)
	},
}
