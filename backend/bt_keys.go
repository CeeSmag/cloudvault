package main

// Keys.
//
// Ctrl+Q is checked first and works everywhere, including over a pop-up. A
// pop-up takes every other key. Otherwise the page decides, on top of the
// navigation every page shares: arrows or j/k move the cursor, Tab moves
// between panels, Enter opens, and a number moves the cursor to that item.
//
// The scroll keys are also the mouse: the dashboard never captures the mouse,
// so the terminal turns wheel notches and two-finger gestures into arrow keys
// (see btEnableAltScroll). Everything long scrolls through one place,
// scrollSurface, so a new long page only has to name its offset there to be
// scrollable by the keyboard and by the wheel at once.

import (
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
		// Stopping the service is reachable from anywhere, even mid-pop-up.
		m.digits = ""
		return m.openStop()
	}
	if m.modal != btModalNone {
		return m.modalKey(msg)
	}
	switch m.view {
	case btViewLogs, btViewStreams:
		return m.textPageKey(key)
	case btViewNet, btViewTS, btViewDiag:
		return m.pageKey(key)
	default:
		return m.dashKey(key)
	}
}

// navKey handles the navigation every menu page shares. It reports whether
// the key was used.
func (m *btModel) navKey(key string) (tea.Cmd, bool) {
	switch key {
	case "up", "k":
		m.moveCursor(-1)
	case "down", "j":
		m.moveCursor(1)
	case "tab", "right":
		m.movePanel(1)
	case "shift+tab", "left":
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
	if cmd, ok := m.navKey(key); ok {
		return cmd
	}
	switch key {
	case "q", "ctrl+c":
		return m.quit()
	case "esc":
		m.digits, m.flash = "", ""
	case "s":
		return m.startServer()
	case "t":
		m.setView(btViewTS)
	case "o":
		return m.openWeb()
	case "r":
		return m.restartServer()
	case "x":
		return m.stopServer()
	case "d":
		m.setView(btViewDiag)
	case "l":
		return m.followJournal()
	case "m":
		return btRefreshCmd(m.b)
	case "?":
		m.setFlash("↑↓ move · Enter opens · Tab switches panel · numbers jump · q quits", false, btFlashResult)
	default:
		m.setFlash(m.invalidHint(key), true, btFlashHint)
	}
	return nil
}

// pageKey handles the menu pages behind [5], [6] and [12], where q goes back
// to the dashboard instead of leaving.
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
	default:
		m.setFlash(m.invalidHint(key), true, btFlashHint)
	}
	return nil
}

// scrollSurface is the offset the scroll keys move right now, with how far
// it may go: the open pop-up when it has more lines than it can show, the
// open long page otherwise. A new scrolling view belongs here.
func (m *btModel) scrollSurface() (*int, int, bool) {
	if m.modal != btModalNone {
		switch m.modal {
		case btModalDoctor, btModalErrors, btModalExport:
			return &m.modalScroll, m.modalScrollMax(), true
		}
		return nil, 0, false
	}
	switch m.view {
	case btViewLogs, btViewStreams:
		return &m.scroll, m.pageScrollMax(), true
	}
	return nil, 0, false
}

// btScrollKey moves the current scroll surface and reports whether the key
// was used. One line for an arrow (so one line per wheel notch), ten for a
// page key, and Home/End reach the ends.
func (m *btModel) btScrollKey(key string) bool {
	at, limit, ok := m.scrollSurface()
	if !ok {
		return false
	}
	switch key {
	case "up", "k":
		*at--
	case "down", "j":
		*at++
	case "pgup":
		*at -= 10
	case "pgdown":
		*at += 10
	case "home":
		*at = 0
	case "end":
		*at = limit
	default:
		return false
	}
	*at = min(max(*at, 0), max(limit, 0))
	return true
}

// textPageKey handles the scrolling pages (live logs, active streams).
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

// quit leaves the dashboard; the service keeps running.
func (m *btModel) quit() tea.Cmd {
	m.quitting = true
	return tea.Quit
}
