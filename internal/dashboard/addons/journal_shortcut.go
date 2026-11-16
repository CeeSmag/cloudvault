package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// l: follow the service's journal in the terminal (journalctl -f); Ctrl+C
// returns to the dashboard.
var journalShortcut = dashboard.Shortcut{
	Key:   "l",
	Label: "Journal",
	Prio:  30,
	Run: func(c *dashboard.Ctx) tea.Cmd {
		c.Flash("Following the journal; press Ctrl+C to come back.")
		return c.Exec(c.State().Service.JournalCommand(), "journal")
	},
}

// journalHook takes the journal's end: leaving it with Ctrl+C is the normal
// way out, not a failure.
var journalHook = dashboard.Hook{
	Result: func(c *dashboard.Ctx, r dashygotui.TaskResult) (bool, tea.Cmd) {
		if r.Tag != "journal" {
			return false, nil
		}
		c.Flash("Back from the journal.")
		return true, nil
	},
}
