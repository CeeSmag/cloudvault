package addons

import (
	"fmt"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [11] Keep Deleted Files: how many days a deleted file waits in the trash
// before the server removes it for good. A running server is told at once; the
// row says so when it was not.
var trashdaysOpt = dashboard.Option{
	Label: "Keep Deleted Files",
	Badge: func(c *dashboard.Ctx) string {
		s := c.State().Snap
		badge := c.Badge(fmt.Sprintf("%d days", s.Settings.TrashDays))
		if s.Service.Pending.TrashDays {
			badge += " " + c.Theme().Amber.Render("[not applied]")
		}
		return badge
	},
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		return &modal.Edit[dashboard.State]{
			Title:   "Keep Deleted Files",
			Current: fmt.Sprintf("%d days", c.State().Snap.Settings.TrashDays),
			Help: "Days a deleted file waits in the trash before it is removed for good (1 to 3650). " +
				"More days also count for what is in the trash already; with fewer, a file keeps the days it had when it was deleted.",
			Pending: "Saving...",
			Save:    c.State().Settings.SetTrashDays,
		}
	},
}
