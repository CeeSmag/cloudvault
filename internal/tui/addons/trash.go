package addons

// [12] Trash add-on: a pop-up that says what is in the trash and offers to
// delete it for good.

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

// TrashModal is the Trash pop-up.
type TrashModal struct {
	Cursor int // 0 = delete the trash, 1 = restore it
}

func (t *TrashModal) Kind() tui.ModalKind { return tui.ModalTrash }

// TrashSizeBadge is how much the trash holds, for its menu row.
func TrashSizeBadge(m *tui.Model) string {
	v := m.Snap().Vault
	switch {
	case !v.Ready:
		return tui.StMuted.Render("[measuring…]")
	case v.TrashCount == 0:
		return tui.StMuted.Render("[empty]")
	default:
		return tui.StWhite.Render("[" + tui.Bytes(v.TrashBytes) + "]")
	}
}

// OpenTrash opens the Trash pop-up on its first choice ([12]).
func OpenTrash(m *tui.Model) tea.Cmd {
	m.OpenModal(&TrashModal{})
	return nil
}

func (t *TrashModal) HandleKey(m *tui.Model, msg tea.KeyPressMsg) tea.Cmd {
	switch tui.KeyName(msg) {
	case "up", "k", "down", "j", "tab", "shift+tab":
		t.Cursor = 1 - t.Cursor
	case "1":
		t.Cursor = 0
	case "2":
		t.Cursor = 1
	case "esc", "q":
		m.CloseModal()
	case "enter", "space":
		if t.Cursor == 0 {
			return askDeleteTrash(m)
		}
		// Restoring is not built yet: choosing it changes nothing.
	}
	return nil
}

func askDeleteTrash(m *tui.Model) tea.Cmd {
	v := m.Snap().Vault
	if v.Ready && v.TrashCount == 0 {
		m.CloseModal()
		m.SetFlash("The trash is already empty.", false, tui.FlashHint)
		return nil
	}
	m.CloseModal()
	what := "everything in the trash"
	if v.Ready {
		what = fmt.Sprintf("%d items (%s)", v.TrashCount, tui.Bytes(v.TrashBytes))
	}
	return OpenTyped(m, &TypedModal{
		Title: "Delete the Trash",
		Lines: []string{
			"This deletes " + tui.StWhite.Render(what) + " for good.",
			"",
			tui.StAmber.Render("The files cannot be brought back afterwards."),
			tui.StMuted.Render("Files that are not in the trash are not touched."),
		},
		Word:   "delete",
		Prompt: "Type delete and press Enter to confirm:",
		Action: func(m *tui.Model) tea.Cmd {
			return m.Do(tui.ActTrashEmpty, "", "Emptying the trash…")
		},
	})
}

func (t *TrashModal) Render(m *tui.Model, cols, rows int) []string {
	w := tui.ModalWidth(cols, 68)
	inner := max(w-4, 1)
	v := m.Snap().Vault

	topBadge := tui.StMuted.Render("measuring…")
	switch {
	case v.Ready && v.TrashCount == 0:
		topBadge = tui.StMuted.Render("empty")
	case v.Ready:
		topBadge = tui.StWhite.Render(fmt.Sprintf("%s · %d items", tui.Bytes(v.TrashBytes), v.TrashCount))
	}

	choice := func(num int, label, detail string, selected bool) []string {
		mark := "  "
		if selected {
			mark = tui.StKey.Render("❯") + " "
			label = tui.StWhite.Render(label)
		}
		line := mark + tui.StKey.Render(fmt.Sprintf("[%d]", num)) + " " + label
		return []string{tui.Trunc(line, inner), tui.StMuted.Render(tui.Trunc("      "+detail, inner))}
	}

	body := tui.Wrap("When a file or folder is deleted in the web app or in VaultDrive it is not erased at once: it moves to the trash and waits there.", inner)
	body = append(body, "")
	body = append(body, tui.Wrap(fmt.Sprintf("After %d days the server removes it for good. Until then it still takes up disk space.", m.Cfg().TrashTTLDays), inner)...)
	body = append(body, "")
	body = append(body, choice(1, "Delete Trash", "Delete everything in the trash for good (asks to confirm)", t.Cursor == 0)...)
	body = append(body, "")
	body = append(body, choice(2, "Restore Trash", "Put the deleted files back (not available yet)", t.Cursor == 1)...)
	body = append(body, "", tui.Trunc(tui.StMuted.Render("↑↓")+" Move    "+tui.StMuted.Render("Enter")+" Select    "+tui.StMuted.Render("Esc")+" Close", inner))
	return tui.ClipHeight(tui.Popup("Trash", topBadge, w, body), rows)
}
