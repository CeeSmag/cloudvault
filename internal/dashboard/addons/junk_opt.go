package addons

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [14] Junk File Filter: hides the helper files Windows and macOS drop into
// folders (Thumbs.db, .DS_Store, ._ files) and throws them away on upload.
// Saving restarts a running server.
var junkOpt = dashboard.Option{
	Label: "Junk File Filter",
	Badge: func(c *dashboard.Ctx) string {
		s := c.State().Snap
		badge := c.OnOff(s.Settings.Junk)
		if s.Service.Pending.Junk {
			badge += " " + c.Theme().Amber.Render("[not applied]")
		}
		return badge
	},
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		on := c.State().Snap.Settings.Junk
		onBadge, offBadge, cursor := "[current]", "", 0
		if !on {
			onBadge, offBadge, cursor = "", "[current]", 1
		}
		return &modal.Choice[dashboard.State]{
			Title: "Junk File Filter",
			Badge: func(c *dashboard.Ctx) string { return c.OnOff(c.State().Snap.Settings.Junk) },
			Help: "Windows and macOS drop hidden helper files into folders by themselves: Thumbs.db, .DS_Store, files starting with ._ and a few more. " +
				"ON hides them from lists and search, and throws them away when they are uploaded. OFF stores and shows them like any other file. " +
				"Files that are already stored are never deleted. Saving restarts the server.",
			Items: []modal.Item{
				{Label: "ON (Recommended)", Badge: onBadge, Detail: "Hide junk files and discard them on upload"},
				{Label: "OFF", Badge: offBadge, Detail: "Keep every file exactly as it is uploaded"},
			},
			Cursor: cursor,
			OnSelect: func(c *dashboard.Ctx, i int) tea.Cmd {
				value := "on"
				if i == 1 {
					value = "off"
				}
				save := c.State().Settings.SetJunk
				return c.RunTask("junk", "Saving the junk file filter...", func(ctx context.Context) (string, error) { return save(ctx, value) })
			},
		}
	},
}
