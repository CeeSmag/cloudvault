package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// l: follow the service's journal in the terminal (journalctl -f).
var journalShortcut = dashboard.Shortcut{
	Key: "l", Label: "Journal", Prio: 30,
	Run: func(c *dashboard.Ctx) tea.Cmd {
		c.Flash("Following the journal; press Ctrl+C to come back.")
		return c.Exec(c.State().Service.JournalCommand(), "journal", func(c *dashboard.Ctx, _ dashygotui.TaskResult) tea.Cmd {
			c.Flash("Back from the journal.")
			return nil
		})
	},
}
