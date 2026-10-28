package addons

// [14] Junk File Filter self-contained add-on: registers option [14] in Settings,
// restart-required setting key, and two-choice selector modal.

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

func init() {
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterRestartSettings(tui.SetIgnoreJunk)
		m.RegisterAddon("settings", tui.NewItem(14, "Junk File Filter", func(m *tui.Model) string {
			return m.WithNotApplied(JunkBadge(m), tui.SetIgnoreJunk)
		}, OpenJunkFilter))
	})
}

// JunkFilterModal is the Junk File Filter pop-up: ON or OFF.
type JunkFilterModal struct {
	Cursor int // 0 = ON, 1 = OFF
}

func (j *JunkFilterModal) Kind() tui.ModalKind { return tui.ModalJunk }

// JunkBadge says whether desktop junk files are filtered.
func JunkBadge(m *tui.Model) string {
	if m.Cfg().IgnoreOSJunk {
		return tui.StGreen.Render("[ON]")
	}
	return tui.StMuted.Render("[OFF]")
}

// OpenJunkFilter opens the Junk File Filter pop-up with the current setting
// highlighted.
func OpenJunkFilter(m *tui.Model) tea.Cmd {
	cur := 0
	if !m.Cfg().IgnoreOSJunk {
		cur = 1
	}
	m.OpenModal(&JunkFilterModal{Cursor: cur})
	return nil
}

func (j *JunkFilterModal) HandleKey(m *tui.Model, msg tea.KeyPressMsg) tea.Cmd {
	switch tui.KeyName(msg) {
	case "up", "k", "down", "j", "tab", "shift+tab":
		j.Cursor = 1 - j.Cursor
	case "1":
		j.Cursor = 0
	case "2":
		j.Cursor = 1
	case "esc", "q":
		m.CloseModal()
	case "enter", "space":
		return applyJunkFilter(m, j.Cursor == 0)
	}
	return nil
}

func applyJunkFilter(m *tui.Model, on bool) tea.Cmd {
	m.CloseModal()
	if on == m.Cfg().IgnoreOSJunk {
		word := "OFF"
		if on {
			word = "ON"
		}
		m.SetFlash("The junk file filter is already "+word+".", false, tui.FlashHint)
		return nil
	}
	value := "off"
	if on {
		value = "on"
	}
	return m.Set(tui.SetIgnoreJunk, value)
}

func (j *JunkFilterModal) Render(m *tui.Model, cols, rows int) []string {
	w := tui.ModalWidth(cols, 68)
	inner := max(w-4, 1)
	on := m.Cfg().IgnoreOSJunk

	topBadge := tui.StMuted.Render("OFF")
	if on {
		topBadge = tui.StGreen.Render("ON")
	}

	body := tui.Wrap("Windows and macOS drop hidden helper files into folders by themselves: Thumbs.db, .DS_Store, files starting with ._ and a few more.", inner)
	body = append(body, "")
	body = append(body, tui.Wrap(tui.StGreen.Render("ON")+"  hides them from lists and search, and throws them away when they are uploaded.", inner)...)
	body = append(body, tui.Wrap(tui.StWhite.Render("OFF")+" stores and shows them like any other file.", inner)...)
	body = append(body, tui.Wrap(tui.StMuted.Render("Files that are already stored are never deleted. Saving restarts the server."), inner)...)
	body = append(body, "")

	onBadge, offBadge := "", ""
	if on {
		onBadge = tui.StGreen.Render("[✓ current]")
	} else {
		offBadge = tui.StWhite.Render("[✓ current]")
	}
	body = append(body, tui.ChoiceRows(1, "ON (Recommended)", onBadge, "Hide junk files and discard them on upload", inner, j.Cursor == 0)...)
	body = append(body, "")
	body = append(body, tui.ChoiceRows(2, "OFF", offBadge, "Keep every file exactly as it is uploaded", inner, j.Cursor == 1)...)
	body = append(body, "", tui.Trunc(tui.StMuted.Render("↑↓")+" Move    "+tui.StMuted.Render("Enter")+" Select    "+tui.StMuted.Render("Esc")+" Cancel", inner))
	return tui.ClipHeight(tui.Popup("Junk File Filter", topBadge, w, body), rows)
}
