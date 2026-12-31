package addons

import (
	"context"
	"fmt"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// [12] Trash: what the trash holds, and deleting it for good.
var trashOpt = dashboard.Job{
	ID: "trash", Label: "Trash",
	Status: func(s dashboard.State) dashygotui.Status {
		v := s.Snap.Settings.Vault
		switch {
		case !v.Ready:
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "measuring..."}
		case v.TrashCount == 0:
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "empty"}
		}
		return dashygotui.Status{Text: fmt.Sprintf("%s, %d items", text.Bytes(v.TrashBytes), v.TrashCount)}
	},
	Ask: func(c *dashboard.Ctx) dashboard.Modal {
		set, what := c.State().Snap.Settings, "everything in the trash"
		if v := set.Vault; v.Ready {
			if v.TrashCount == 0 {
				return nil // Work says so, and deletes nothing
			}
			what += fmt.Sprintf(" (%d items, %s when last measured)", v.TrashCount, text.Bytes(v.TrashBytes))
		}
		return &modal.Typed[dashboard.State]{
			Title: "Delete the Trash",
			Lines: []string{
				"This deletes " + what + " for good. The files cannot be brought back afterwards. Files that are not in the trash are not touched.",
				"",
				fmt.Sprintf("Without this the server removes a deleted file after %d days. Until then the web app can bring it back.", set.TrashDays),
			},
			Word: "delete", Prompt: "Type delete and press Enter to confirm:",
		}
	},
	Pending: "Emptying the trash...",
	Work: func(ctx context.Context, s dashboard.State) (string, error) {
		if v := s.Snap.Settings.Vault; v.Ready && v.TrashCount == 0 {
			return "The trash was empty when it was last measured. If you deleted something since, try again in half a minute.", nil
		}
		return s.Settings.EmptyTrash(ctx)
	},
	MustFinish: true,
}
