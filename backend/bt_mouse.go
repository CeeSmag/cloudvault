package main

// The mouse.
//
// The dashboard this replaces turned mouse reporting off, because a touchpad
// scroll leaked arrow-key bytes into its own escape parser. Bubble Tea parses
// mouse reports itself, so the dashboard can use them: click a menu row to
// open it, and scroll where there is something to scroll.
//
// Hit testing re-runs the same pure screen function the renderer uses, so
// what is clickable is always exactly what was drawn.

import tea "charm.land/bubbletea/v2"

// btWheelStep is how many rows one notch of the wheel scrolls.
const btWheelStep = 3

// onClick opens the menu row under the pointer.
func (m *btModel) onClick(e tea.Mouse) tea.Cmd {
	if e.Button != tea.MouseLeft || m.modal != btModalNone {
		return nil
	}
	for _, z := range m.screen(m.cols, m.rows).zones {
		if e.Y == z.y && e.X >= z.x0 && e.X < z.x1 {
			m.digits = ""
			m.setCursor(z.sect, z.idx)
			return m.activate()
		}
	}
	return nil
}

// onWheel scrolls whatever is in front: the open pop-up, a scrolling page, or
// the menu cursor.
func (m *btModel) onWheel(e tea.Mouse) tea.Cmd {
	up := e.Button == tea.MouseWheelUp
	switch {
	case m.modal != btModalNone:
		if up {
			m.modalScroll = max(m.modalScroll-btWheelStep, 0)
			return nil
		}
		m.modalScroll = min(m.modalScroll+btWheelStep, m.modalScrollMax())
	case m.view == btViewLogs || m.view == btViewStreams:
		if up {
			m.scroll = max(m.scroll-btWheelStep, 0)
			return nil
		}
		m.scroll = min(m.scroll+btWheelStep, m.pageScrollMax())
	default:
		if up {
			m.moveCursor(-1)
			return nil
		}
		m.moveCursor(1)
	}
	return nil
}
