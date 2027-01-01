package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// Ctrl+Q: stop the service and exit, which is the row [97]. q leaves the
// dashboard and keeps the service running.
var quitShortcut = dashboard.Shortcut{
	Key:     "ctrl+q",
	Display: "Ctrl+Q",
	Label:   "Stop & Exit",
	Tone:    dashygotui.ToneDanger,
	Prio:    25,
	Scope:   dashygotui.ScopeEverywhere,
	Run:     func(c *dashboard.Ctx) tea.Cmd { return c.RunRow("stopexit") },
}
