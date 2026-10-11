package main

// The shared skeleton for the pages behind a menu entry: a header naming the
// page, one status panel, one menu panel, and a footer whose back hint can
// never be dropped - a page you cannot leave is worse than a cramped one.

import "fmt"

// btPageChrome is what a sub-page contributes to the shared skeleton.
type btPageChrome struct {
	title    string
	badge    string
	subtitle string
	status   []string
	mode     string
}

// subScreen draws a sub-page from its chrome and its single menu panel.
func (m *btModel) subScreen(cols, rows int) btScreen {
	ch := m.pageChrome()
	secs := m.sections()
	if len(secs) == 0 {
		secs = []btSection{{title: ch.title}}
	}
	body := rows - 2

	// The status panel takes what it needs and the menu takes the rest, so
	// the page fills the window instead of trailing off into blank rows.
	statusH := min(len(ch.status)+2, max(body-5, 3))
	menuH := max(body-statusH, 3)
	if len(secs[0].items)+2 <= menuH {
		secs[0].oneCol = true
	}

	status := btPanel(ch.title, ch.badge, ch.subtitle, cols, statusH, ch.status)
	menu, hits := m.btMenuPanel(secs[0], 0, cols, menuH)
	lines := btVStack(status, menu)

	segs := []btSegment{
		{text: stWhite.Render("CloudVault v" + Version), prio: 100},
		{text: stTitle.Render(ch.title), prio: 90},
		{text: stMuted.Render(m.clock()), prio: 40},
	}
	hints := []btHint{
		{key: "↑↓", label: "Move", style: stKey, prio: 60},
		{key: "↵", label: "Open", style: stKey, prio: 55},
		{key: "Ctrl+Q", label: "Stop & Exit", style: stRed, prio: 25},
		{key: "Esc/b", label: "Back", style: stKey, prio: 1000},
	}
	out := append([]string{m.header(cols, segs)}, btFrame(lines, cols, body)...)
	return btScreen{
		rows:  append(out, m.footer(cols, ch.mode, hints)),
		zones: btShiftZones(hits, 0, len(status)+1),
	}
}

// pageChrome is the open sub-page's own content.
func (m *btModel) pageChrome() btPageChrome {
	switch m.view {
	case btViewTS:
		return m.tsChrome()
	default:
		return m.netChrome()
	}
}

// btOnOff is a small state badge for a setting that is simply on or off.
func btOnOff(on bool) string {
	if on {
		return stGreen.Render("[ON ✓]")
	}
	return stRed.Render("[OFF ✗]")
}

// btState is a plain state badge.
func btState(text string) string { return stWhite.Render("[" + text + "]") }

// btCount is a muted count badge.
func btCount(n int, what string) string {
	return stMuted.Render(fmt.Sprintf("[%d %s]", n, what))
}
