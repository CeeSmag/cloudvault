package main

// The mouse.
//
// Mouse reporting is off almost everywhere, on purpose: with it off the
// terminal keeps the mouse, so a drag selects text out of the dashboard and
// the usual copy, double-click-a-word and middle-click-paste all work without
// the dashboard doing anything at all. Nothing in the UI needs a click —
// every row has a number and the cursor keys reach all of them.
//
// The one exception is the two scrolling pages (Live Logs and Active
// Streams), where reporting is on so the wheel and a two-finger gesture can
// move the log. There the scroll follows the fingers: a gesture upwards walks
// towards the newest lines. Holding Shift still selects text on those pages
// in every terminal that honours it (Konsole, kitty, GNOME Terminal, foot,
// Alacritty).

import tea "charm.land/bubbletea/v2"

// btWheelStep is how many rows one notch of the wheel scrolls.
const btWheelStep = 3

// mouseMode asks for mouse reports only where the wheel has something to
// scroll, so everywhere else the terminal's own text selection keeps working.
func (m *btModel) mouseMode() tea.MouseMode {
	if m.modal != btModalNone {
		return tea.MouseModeNone
	}
	switch m.view {
	case btViewLogs, btViewStreams:
		return tea.MouseModeCellMotion
	}
	return tea.MouseModeNone
}

// onWheel scrolls the open log page. The direction is reversed from the raw
// wheel report so the view follows the gesture rather than opposing it.
func (m *btModel) onWheel(e tea.Mouse) tea.Cmd {
	if m.mouseMode() == tea.MouseModeNone {
		return nil
	}
	step := 0
	switch e.Button {
	case tea.MouseWheelUp:
		step = btWheelStep
	case tea.MouseWheelDown:
		step = -btWheelStep
	default:
		return nil
	}
	m.scroll = min(max(m.scroll+step, 0), m.pageScrollMax())
	return nil
}
