package tui

// Keyboard navigation and input routing for the dashboard engine.
//
// Ctrl+Q is checked first and works everywhere, including over a pop-up. A
// pop-up takes every other key. Otherwise the active page or sub-view decides,
// on top of the navigation every menu page shares: arrows or j/k move the
// cursor, left/right move between panels, Tab moves between pages, Enter opens,
// and a number moves the cursor to that item.

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// btKeyName is the key as a lower-case name: "a", "1", "enter", "esc", "up",
// "tab", "shift+tab", "ctrl+q", "space".
func btKeyName(msg tea.KeyPressMsg) string {
	return strings.ToLower(msg.String())
}

// onKey routes one keypress.
func (m *btModel) onKey(msg tea.KeyPressMsg) tea.Cmd {
	key := btKeyName(msg)
	if key == "ctrl+q" {
		m.digits = ""
		if m.ctrlQHandler != nil {
			return m.ctrlQHandler(m)
		}
		return m.quit()
	}
	if m.modal != btModalNone && m.activeModal != nil {
		return m.modalKey(msg)
	}
	if m.view != btViewDash {
		if sv, ok := m.subViews[m.view]; ok && sv != nil {
			return sv.HandleKey(m, key)
		}
		return m.pageKey(key)
	}
	return m.dashKey(key)
}

// modalKey routes a keypress to the active pop-up modal, handling scroll keys
// first when the modal implements ScrollableModal.
func (m *btModel) modalKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.activeModal == nil {
		m.closeModal()
		return nil
	}
	if m.btScrollKey(btKeyName(msg)) {
		return nil
	}
	return m.activeModal.HandleKey(m, msg)
}

// navKey handles the navigation every menu page shares. It reports whether
// the key was used.
func (m *btModel) navKey(key string) (tea.Cmd, bool) {
	switch key {
	case "up", "k":
		m.moveCursor(-1)
	case "down", "j":
		m.moveCursor(1)
	case "right":
		m.movePanel(1)
	case "left":
		m.movePanel(-1)
	case "pgdown":
		m.moveCursor(5)
	case "pgup":
		m.moveCursor(-5)
	case "home":
		m.setCursor(m.sect, 0)
	case "end":
		m.setCursor(m.sect, len(m.items())-1)
	case "enter", "space":
		return m.activate(), true
	default:
		if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
			return m.typeDigit(rune(key[0])), true
		}
		return nil, false
	}
	return nil, true
}

// dashKey handles the main dashboard.
func (m *btModel) dashKey(key string) tea.Cmd {
	switch key {
	case "tab":
		m.nextDashPage(1)
		return nil
	case "shift+tab":
		m.nextDashPage(-1)
		return nil
	}
	if cmd, ok := m.navKey(key); ok {
		return cmd
	}
	switch key {
	case "q", "ctrl+c":
		return m.quit()
	case "esc":
		m.digits, m.flash = "", ""
		return nil
	case "m":
		return btRefreshCmd(m.b)
	case "+", "=", "kp+", "numpad+":
		return m.changeRefreshRate(1)
	case "-", "_", "kp-", "numpad-":
		return m.changeRefreshRate(-1)
	case "?":
		m.setFlash("Tab switches page · ↑↓ move · Enter opens · +/- rate · numbers jump · q quits", false, btFlashResult)
		return nil
	}
	if fn, ok := m.shortcuts[key]; ok && fn != nil {
		return fn(m)
	}
	m.setFlash(m.invalidHint(key), true, btFlashHint)
	return nil
}

// pageKey handles menu sub-pages where q/Esc/b returns to the previous view.
func (m *btModel) pageKey(key string) tea.Cmd {
	if cmd, ok := m.navKey(key); ok {
		return cmd
	}
	switch key {
	case "esc", "q", "b":
		m.back()
	case "ctrl+c":
		return m.quit()
	case "m":
		return btRefreshCmd(m.b)
	case "+", "=", "kp+", "numpad+":
		return m.changeRefreshRate(1)
	case "-", "_", "kp-", "numpad-":
		return m.changeRefreshRate(-1)
	default:
		m.setFlash(m.invalidHint(key), true, btFlashHint)
	}
	return nil
}

// textPageKey handles scrolling text sub-pages (such as live logs and active streams).
func (m *btModel) textPageKey(key string) tea.Cmd {
	if m.btScrollKey(key) {
		return nil
	}
	switch key {
	case "esc", "q", "b", "enter", "space":
		m.back()
	case "ctrl+c":
		return m.quit()
	}
	return nil
}

// invalidHint explains what keys work when an unmapped key is pressed.
func (m *btModel) invalidHint(key string) string {
	if m.invalidKeyHint != nil {
		return m.invalidKeyHint(m, key)
	}
	shown := key
	if shown == "" {
		shown = "that key"
	}
	if m.view == btViewDash {
		return fmt.Sprintf("No shortcut for %q. Use ↑↓, Enter, Tab (next page) or q (quit).", shown)
	}
	return fmt.Sprintf("No shortcut for %q. Use ↑↓, Enter or Esc/b (back).", shown)
}

// btScroll is one scrollable surface: where its offset lives, how far it may
// go, and which end it is anchored to.
type btScroll struct {
	at   *int
	max  int
	tail bool
}

// modalScrollMax returns the maximum scroll offset for the active scrollable modal.
func (m *btModel) modalScrollMax() int {
	if m.modal != btModalNone && m.activeModal != nil {
		if sm, ok := m.activeModal.(ScrollableModal); ok {
			return sm.ScrollMax(m, m.cols, m.rows)
		}
	}
	return 0
}

// pageScrollMax returns the maximum scroll offset for the active sub-view.
func (m *btModel) pageScrollMax() int {
	if m.view != btViewDash {
		if sv, ok := m.subViews[m.view]; ok && sv != nil {
			if s, ok := sv.ScrollSurface(m); ok {
				return s.max
			}
		}
	}
	return 0
}

// scrollSurface returns the active scrollable surface (pop-up or sub-view).
func (m *btModel) scrollSurface() (btScroll, bool) {
	if m.modal != btModalNone && m.activeModal != nil {
		if _, ok := m.activeModal.(ScrollableModal); ok {
			return btScroll{at: &m.modalScroll, max: m.modalScrollMax()}, true
		}
		return btScroll{}, false
	}
	if m.view != btViewDash {
		if sv, ok := m.subViews[m.view]; ok && sv != nil {
			return sv.ScrollSurface(m)
		}
	}
	return btScroll{}, false
}

// btScrollKey moves the current scroll surface and reports whether the key
// was used.
func (m *btModel) btScrollKey(key string) bool {
	s, ok := m.scrollSurface()
	if !ok || s.at == nil {
		return false
	}
	step := func(lines int) {
		if s.tail {
			lines = -lines
		}
		*s.at += lines
	}
	switch key {
	case "up", "k":
		step(-1)
	case "down", "j":
		step(1)
	case "pgup":
		step(-10)
	case "pgdown":
		step(10)
	case "home":
		if s.tail {
			*s.at = s.max
			break
		}
		*s.at = 0
	case "end":
		if s.tail {
			*s.at = 0
			break
		}
		*s.at = s.max
	default:
		return false
	}
	*s.at = min(max(*s.at, 0), max(s.max, 0))
	return true
}

// quit leaves the dashboard; the service keeps running.
func (m *btModel) quit() tea.Cmd {
	m.quitting = true
	return tea.Quit
}
