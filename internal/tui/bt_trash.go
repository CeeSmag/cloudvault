package tui

// The Trash action: a pop-up that says what is in the trash and offers to
// delete it for good. Restoring is listed but does nothing yet.

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
)

// btTrash is the Trash pop-up: which of its two choices has the cursor.
type btTrash struct {
	cursor int // 0 = delete the trash, 1 = restore it
}

// trashSizeBadge is how much the trash holds, for its menu row.
func (m *btModel) trashSizeBadge() string {
	v := m.snap.Vault
	switch {
	case !v.Ready:
		return stMuted.Render("[measuring…]")
	case v.TrashCount == 0:
		return stMuted.Render("[empty]")
	default:
		return stWhite.Render("[" + btBytes(v.TrashBytes) + "]")
	}
}

// openTrash opens the Trash pop-up on its first choice.
func (m *btModel) openTrash() tea.Cmd {
	m.modal = btModalTrash
	m.trash = &btTrash{}
	return nil
}

// trashKey handles the Trash pop-up.
func (m *btModel) trashKey(msg tea.KeyPressMsg) tea.Cmd {
	t := m.trash
	if t == nil {
		m.closeModal()
		return nil
	}
	switch btKeyName(msg) {
	case "up", "k", "down", "j", "tab", "shift+tab":
		t.cursor = 1 - t.cursor
	case "1":
		t.cursor = 0
	case "2":
		t.cursor = 1
	case "esc", "q":
		m.closeModal()
	case "enter", "space":
		if t.cursor == 0 {
			return m.askDeleteTrash()
		}
		// Restoring is not built yet: choosing it changes nothing.
	}
	return nil
}

// askDeleteTrash makes the user type a word before the trash is emptied,
// because nothing brings the files back afterwards.
func (m *btModel) askDeleteTrash() tea.Cmd {
	v := m.snap.Vault
	if v.Ready && v.TrashCount == 0 {
		m.closeModal()
		m.setFlash("The trash is already empty.", false, btFlashHint)
		return nil
	}
	m.closeModal()
	what := "everything in the trash"
	if v.Ready {
		what = fmt.Sprintf("%d items (%s)", v.TrashCount, btBytes(v.TrashBytes))
	}
	return m.openTyped(&btTyped{
		title: "Delete the Trash",
		lines: []string{
			"This deletes " + stWhite.Render(what) + " for good.",
			"",
			stAmber.Render("The files cannot be brought back afterwards."),
			stMuted.Render("Files that are not in the trash are not touched."),
		},
		word:   "delete",
		prompt: "Type delete and press Enter to confirm:",
		action: func(m *btModel) tea.Cmd {
			return m.do(actTrashEmpty, "", "Emptying the trash…")
		},
	})
}

// trashBox draws the Trash pop-up.
func (m *btModel) trashBox(cols, rows int) []string {
	t := m.trash
	if t == nil {
		return nil
	}
	w := btModalWidth(cols, 68)
	inner := max(w-4, 1)
	v := m.snap.Vault

	topBadge := stMuted.Render("measuring…")
	switch {
	case v.Ready && v.TrashCount == 0:
		topBadge = stMuted.Render("empty")
	case v.Ready:
		topBadge = stWhite.Render(fmt.Sprintf("%s · %d items", btBytes(v.TrashBytes), v.TrashCount))
	}

	choice := func(num int, label, detail string, selected bool) []string {
		mark := "  "
		if selected {
			mark = stKey.Render("❯") + " "
			label = stWhite.Render(label)
		}
		line := mark + stKey.Render(fmt.Sprintf("[%d]", num)) + " " + label
		return []string{btTrunc(line, inner), stMuted.Render(btTrunc("      "+detail, inner))}
	}

	body := btWrap("When a file or folder is deleted in the web app, in VaultDrive or over WebDAV it is not erased at once: it moves to the trash and waits there.", inner)
	body = append(body, "")
	body = append(body, btWrap(fmt.Sprintf("After %d days the server removes it for good. Until then it still takes up disk space.", m.cfg.TrashTTLDays), inner)...)
	body = append(body, "")
	body = append(body, choice(1, "Delete Trash", "Delete everything in the trash for good (asks to confirm)", t.cursor == 0)...)
	body = append(body, "")
	body = append(body, choice(2, "Restore Trash", "Put the deleted files back (not available yet)", t.cursor == 1)...)
	body = append(body, "", btTrunc(stMuted.Render("↑↓")+" Move    "+stMuted.Render("Enter")+" Select    "+stMuted.Render("Esc")+" Close", inner))
	return btClipHeight(btPopup("Trash", topBadge, w, body), rows)
}
