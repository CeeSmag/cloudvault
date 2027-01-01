package addons

import (
	"context"
	"fmt"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// [12] Empty Trash: what the trash holds, and deleting it permanently.
var trashOpt = dashboard.Job{
	ID: "trash", Label: "Empty Trash",
	Help: "Size of the trash. Emptying it permanently deletes all items and frees the disk space. To restore single files, use Trash in the web app.",
	Status: func(s dashboard.State) dashygotui.Status {
		v := s.Snap.Settings.Vault
		switch {
		case !v.Ready:
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "Unknown"}
		case v.TrashCount == 0:
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "Empty"}
		}
		return dashygotui.Status{Text: text.Bytes(v.TrashBytes)}
	},
	Ask: func(c *dashboard.Ctx) dashboard.Modal {
		set, what := c.State().Snap.Settings, "everything in the trash"
		if v := set.Vault; v.Ready {
			if v.TrashCount == 0 {
				return nil // Work says so, and deletes nothing
			}
			what += fmt.Sprintf(" (%d items, %s at the last measurement)", v.TrashCount, text.Bytes(v.TrashBytes))
		}
		return &modal.Typed[dashboard.State]{
			Title: "Empty Trash?",
			Lines: []string{
				"Permanently deletes " + what + ". This cannot be undone. Files outside the trash are not affected.",
				"",
				fmt.Sprintf("To restore single files, use Trash in the web app. Retention: items are permanently deleted after %d days.", set.TrashDays),
			},
			Word: "delete", Prompt: "Type delete and press Enter:",
		}
	},
	Pending: "Emptying the trash...",
	Work: func(ctx context.Context, s dashboard.State) (string, error) {
		if v := s.Snap.Settings.Vault; v.Ready && v.TrashCount == 0 {
			return "The trash was empty at the last measurement. If you deleted files since then, retry in 30 seconds.", nil
		}
		return s.Settings.EmptyTrash(ctx)
	},
	MustFinish: true,
}
