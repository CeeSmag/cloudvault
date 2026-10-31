package addons

// [15] Web App self-contained add-on: registers option [15] in Settings,
// restart-required setting key, and two-choice selector modal.

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

func init() {
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterRestartSettings(tui.SetWebapp)
		m.RegisterAddon("settings", tui.NewItem(15, "Web App", func(m *tui.Model) string {
			return m.WithNotApplied(WebappBadge(m), tui.SetWebapp)
		}, OpenWebapp))
	})
}

// WebappModal is the Web App pop-up: ON or OFF.
type WebappModal struct {
	Cursor int // 0 = ON, 1 = OFF
}

func (w *WebappModal) Kind() tui.ModalKind { return tui.ModalWebapp }

// WebappBadge says whether the web app is served.
func WebappBadge(m *tui.Model) string {
	if m.Cfg().WebappEnabled {
		return tui.StGreen.Render("[ON]")
	}
	return tui.StMuted.Render("[OFF]")
}

// OpenWebapp opens the Web App pop-up with the current setting highlighted.
func OpenWebapp(m *tui.Model) tea.Cmd {
	cur := 0
	if !m.Cfg().WebappEnabled {
		cur = 1
	}
	m.OpenModal(&WebappModal{Cursor: cur})
	return nil
}

func (w *WebappModal) HandleKey(m *tui.Model, msg tea.KeyPressMsg) tea.Cmd {
	switch tui.KeyName(msg) {
	case "up", "k", "down", "j", "tab", "shift+tab":
		w.Cursor = 1 - w.Cursor
	case "1":
		w.Cursor = 0
	case "2":
		w.Cursor = 1
	case "esc", "q":
		m.CloseModal()
	case "enter", "space":
		return applyWebappChoice(m, w.Cursor == 0)
	}
	return nil
}

func applyWebappChoice(m *tui.Model, on bool) tea.Cmd {
	m.CloseModal()
	if on == m.Cfg().WebappEnabled {
		word := "OFF"
		if on {
			word = "ON"
		}
		m.SetFlash("The web app is already "+word+".", false, tui.FlashHint)
		return nil
	}
	value := "off"
	if on {
		value = "on"
	}
	return m.Set(tui.SetWebapp, value)
}

func (w *WebappModal) Render(m *tui.Model, cols, rows int) []string {
	width := tui.ModalWidth(cols, 68)
	inner := max(width-4, 1)
	on := m.Cfg().WebappEnabled

	topBadge := tui.StMuted.Render("OFF")
	if on {
		topBadge = tui.StGreen.Render("ON")
	}

	body := tui.Wrap("The web app provides the browser-based file manager interface (Vue 3 SPA) over HTTP and Tailscale.", inner)
	body = append(body, "")
	body = append(body, tui.Wrap(tui.StGreen.Render("ON")+"  serves the single-page web app and assets to browsers.", inner)...)
	body = append(body, tui.Wrap(tui.StWhite.Render("OFF")+" disables the web UI entirely (returns 404 Not Found to browsers).", inner)...)
	body = append(body, tui.Wrap(tui.StMuted.Render("Desktop and mobile clients (such as VaultDrive) continue to operate normally."), inner)...)
	body = append(body, "")

	onBadge, offBadge := "", ""
	if on {
		onBadge = tui.StGreen.Render("[✓ current]")
	} else {
		offBadge = tui.StWhite.Render("[✓ current]")
	}
	body = append(body, tui.ChoiceRows(1, "ON (Recommended)", onBadge, "Serve web application in browser", inner, w.Cursor == 0)...)
	body = append(body, "")
	body = append(body, tui.ChoiceRows(2, "OFF", offBadge, "Disable web UI (VaultDrive & API continue working)", inner, w.Cursor == 1)...)
	body = append(body, "", tui.Trunc(tui.StMuted.Render("↑↓")+" Move    "+tui.StMuted.Render("Enter")+" Select    "+tui.StMuted.Render("Esc")+" Cancel", inner))
	return tui.ClipHeight(tui.Popup("Web App", topBadge, width, body), rows)
}
