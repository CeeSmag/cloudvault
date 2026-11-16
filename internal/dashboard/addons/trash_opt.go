package addons

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// [12] Trash: what the trash holds, and deleting it for good (after typing
// the word delete).
var trashOpt = dashboard.Option{
	Label: "Trash",
	Badge: func(c *dashboard.Ctx) string {
		th, v := c.Theme(), c.State().Snap.Settings.Vault
		switch {
		case !v.Ready:
			return th.Muted.Render("[measuring...]")
		case v.TrashCount == 0:
			return th.Muted.Render("[empty]")
		}
		return th.White.Render("[" + text.Bytes(v.TrashBytes) + "]")
	},
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		set := c.State().Snap.Settings
		return &modal.Choice[dashboard.State]{
			Title: "Trash",
			Badge: trashSize,
			Help: "When a file or folder is deleted in the web app or in VaultDrive it is not erased at once: it moves to the trash and waits there. " +
				fmt.Sprintf("After %d days the server removes it for good. Until then it still takes up disk space.", set.TrashDays),
			Items: []modal.Item{
				{Label: "Delete Trash", Detail: "Delete everything in the trash for good (asks to confirm)"},
				{Label: "Restore Trash", Detail: "Put the deleted files back (not available yet)"},
			},
			FooterCancel: "Close",
			OnSelect: func(c *dashboard.Ctx, i int) tea.Cmd {
				if i == 0 {
					return trashAskDelete(c)
				}
				c.Flash("Restoring the trash is not available yet; restore single files in the web app.")
				return nil
			},
		}
	},
}

// trashSize is the pop-up's badge: the trash's size and item count.
func trashSize(c *dashboard.Ctx) string {
	th, v := c.Theme(), c.State().Snap.Settings.Vault
	switch {
	case !v.Ready:
		return th.Muted.Render("measuring...")
	case v.TrashCount == 0:
		return th.Muted.Render("empty")
	}
	return th.White.Render(fmt.Sprintf("%s %s %d items", text.Bytes(v.TrashBytes), th.G.Dot, v.TrashCount))
}

// trashAskDelete asks for the word delete before emptying the trash.
func trashAskDelete(c *dashboard.Ctx) tea.Cmd {
	v := c.State().Snap.Settings.Vault
	if v.Ready && v.TrashCount == 0 {
		c.Flash("The trash is already empty.")
		return nil
	}
	what := "everything in the trash"
	if v.Ready {
		what = fmt.Sprintf("%d items (%s)", v.TrashCount, text.Bytes(v.TrashBytes))
	}
	c.OpenModal(&modal.Typed[dashboard.State]{
		Title: "Delete the Trash",
		Lines: []string{
			"This deletes " + what + " for good.",
			"",
			"The files cannot be brought back afterwards.",
			"Files that are not in the trash are not touched.",
		},
		Word:   "delete",
		Prompt: "Type delete and press Enter to confirm:",
		OnConfirm: func(c *dashboard.Ctx) tea.Cmd {
			return c.RunTask("trash_empty", "Emptying the trash...", c.State().Settings.EmptyTrash)
		},
	})
	return nil
}
