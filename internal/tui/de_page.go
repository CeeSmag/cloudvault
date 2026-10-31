package tui

// Page: one screen in the dashboard, composed of 1, 2, 3, or 4 sections.
//
// Each page declares its sections and an optional SectionLayoutMode so a
// developer can switch between side-by-side columns, stacked rows, 1-top +
// 2-bottom, 2-top + 1-bottom, or a 2x2 grid by changing a single field on the
// page definition.

import (
	"fmt"
	"strings"
)

// SectionLayoutMode tells the page layout engine how to arrange a page's
// sections when the terminal has enough room. On narrow terminals every
// arrangement gracefully degrades to vertical stacking.
type SectionLayoutMode int

const (
	// LayoutAuto picks the natural arrangement for the section count:
	// 1 -> full, 2 -> 2 columns, 3 -> 1 top + 2 bottom, 4 -> 2x2 grid.
	LayoutAuto SectionLayoutMode = iota
	// LayoutColumns places all sections side by side in columns (1x2, 1x3, 1x4).
	LayoutColumns
	// LayoutRows stacks all sections vertically one on top of another (2x1, 3x1, 4x1).
	LayoutRows
	// Layout1Top2Bottom places 1 full-width section on top and 2 side-by-side below (for 3 sections).
	Layout1Top2Bottom
	// Layout2Top1Bottom places 2 side-by-side sections on top and 1 full-width below (for 3 sections).
	Layout2Top1Bottom
	// LayoutGrid2x2 places 4 sections in a 2x2 grid (2 on top, 2 below).
	LayoutGrid2x2
)

// btPage describes one page in the dashboard tab bar.
type btPage struct {
	id         btDashPage
	title      string
	shortTitle string // fallback title on narrower terminals
	tinyTitle  string // fallback title on very narrow terminals
	tabBadge   func(*btModel) string
	badgeKey   string
	order      int
	layout     SectionLayoutMode
	hints      func(*btModel, string) []btHint
	sections   func(*btModel) []btSection
	// fallback renders a compact single-panel summary when the terminal is too
	// short to show all sections (optional; used by Monitor).
	fallback func(m *btModel, cols, body int) []string
}

// WithOrder sets the page's ordering in the dashboard tab bar.
func (p btPage) WithOrder(order int) btPage {
	p.order = order
	return p
}

// WithBadgeKey sets the key to look up this page's tab badge in m.tabBadges.
func (p btPage) WithBadgeKey(key string) btPage {
	p.badgeKey = key
	return p
}

// WithHints sets a custom footer hint generator callback for this page.
func (p btPage) WithHints(hints func(*btModel, string) []btHint) btPage {
	p.hints = hints
	return p
}

// tabLabel returns the label for the page in the top tab bar at width cols.
func (p btPage) tabLabel(m *btModel, cols int, active bool) string {
	if active {
		var b string
		if p.tabBadge != nil {
			b = p.tabBadge(m)
		} else if p.badgeKey != "" && m.tabBadges != nil {
			if fn := m.tabBadges[p.badgeKey]; fn != nil {
				b = fn(m)
			}
		}
		if b != "" {
			base := p.shortTitle
			if base == "" {
				base = p.title
			}
			return base + " " + b
		}
	}
	if cols < 75 && p.tinyTitle != "" {
		return p.tinyTitle
	}
	if cols < 100 && p.shortTitle != "" {
		return p.shortTitle
	}
	return p.title
}

// interactiveSections filters secs down to those that hold selectable items,
// preserving their order so m.sect indexes into the interactive list.
func (m *btModel) interactiveSections(secs []btSection) []btSection {
	var out []btSection
	for _, s := range secs {
		if len(s.items) > 0 {
			out = append(out, s)
		}
	}
	return out
}

// pageSections returns the full slice of sections for p on m, including
// any sections dynamically attached via m.RegisterPageSection.
func (m *btModel) pageSections(p btPage) []btSection {
	var base []btSection
	if p.sections != nil {
		base = p.sections(m)
	}
	if len(m.registeredPageSections) > 0 && len(m.registeredPageSections[p.id]) > 0 {
		out := append([]btSection(nil), base...)
		for _, id := range m.registeredPageSections[p.id] {
			out = append(out, m.section(id))
		}
		return out
	}
	return base
}

// renderPage renders a btPage into body rows of width cols, inset on all 4
// sides (top, bottom, left, right) by m.pageSectionGap().
func (m *btModel) renderPage(p btPage, cols, body int) []string {
	if body <= 0 {
		return nil
	}
	secs := m.pageSections(p)
	if len(secs) == 0 {
		return nil
	}
	hPad := m.pageSectionGap()
	if cols-2*hPad < btMinCols {
		hPad = max((cols-btMinCols)/2, 0)
	}
	vPad := m.pageSectionGap()
	if body-2*vPad < 5 {
		vPad = max((body-5)/2, 0)
	}
	secCols := cols - 2*hPad
	secBody := max(body-2*vPad, 1)

	var lines []string
	if p.fallback != nil && secCols < btTightCols && secBody < 2*btStatusPanelH {
		lines = p.fallback(m, secCols, secBody)
	} else if p.fallback != nil && secBody < 8 {
		lines = p.fallback(m, secCols, secBody)
	} else {
		lines = m.renderPageSections(secs, p.layout, secCols, secBody)
	}
	lines = btFrame(lines, secCols, secBody)
	if hPad > 0 {
		margin := strings.Repeat(" ", hPad)
		for i, line := range lines {
			lines[i] = btFit(margin+btFit(line, secCols)+margin, cols)
		}
	}
	if vPad > 0 {
		blankRow := strings.Repeat(" ", max(cols, 0))
		out := make([]string, 0, body)
		for i := 0; i < vPad; i++ {
			out = append(out, blankRow)
		}
		out = append(out, lines...)
		for i := 0; i < vPad; i++ {
			out = append(out, blankRow)
		}
		return out
	}
	return lines
}

// renderPageSections arranges 1, 2, 3, or 4 (or more) sections in cols x body
// according to mode, using m.sectionGap() for horizontal spacing between
// adjacent panels.
//
// Each interactive section receives its 0-based interactive index so cursor
// highlighting matches m.sect.
func (m *btModel) renderPageSections(secs []btSection, mode SectionLayoutMode, cols, body int) []string {
	n := len(secs)
	if n == 0 || body <= 0 || cols <= 0 {
		return nil
	}

	interIdx := make([]int, n)
	nextInter := 0
	for i := range secs {
		secs[i].oneCol = true
		if len(secs[i].items) > 0 {
			interIdx[i] = nextInter
			nextInter++
		} else {
			interIdx[i] = -1
		}
	}

	draw := func(idx, w, h int) []string {
		return m.renderSectionPanel(secs[idx], interIdx[idx], w, h)
	}

	if n == 1 {
		return draw(0, cols, body)
	}

	gap := m.sectionGap()
	wideEnough := cols >= btTightCols && body >= 8

	switch n {
	case 2:
		if mode != LayoutRows && wideEnough {
			w0, w1 := splitWidths2(cols, gap)
			return btHJoin(gap, draw(0, w0, body), draw(1, w1, body))
		}
		return m.stackSections(secs, interIdx, cols, body)

	case 3:
		effective := mode
		if effective == LayoutAuto {
			effective = Layout1Top2Bottom
		}
		switch effective {
		case LayoutColumns:
			if cols >= btTightCols && body >= 8 {
				w0, w1, w2 := splitWidths3(cols, gap)
				return btHJoin(gap, draw(0, w0, body), draw(1, w1, body), draw(2, w2, body))
			}
		case Layout1Top2Bottom:
			if wideEnough && body >= 6 {
				topH, botH := m.splitHeights2(secs[0], secs[1], cols, body)
				w1, w2 := splitWidths2(cols, gap)
				top := draw(0, cols, topH)
				bot := btHJoin(gap, draw(1, w1, botH), draw(2, w2, botH))
				return btVStack(top, bot)
			}
		case Layout2Top1Bottom:
			if wideEnough && body >= 6 {
				topH, botH := m.splitHeights2(secs[0], secs[2], cols, body)
				w0, w1 := splitWidths2(cols, gap)
				top := btHJoin(gap, draw(0, w0, topH), draw(1, w1, topH))
				bot := draw(2, cols, botH)
				return btVStack(top, bot)
			}
		case LayoutRows:
			return m.stackSections(secs, interIdx, cols, body)
		}
		return m.stackSections(secs, interIdx, cols, body)

	case 4:
		effective := mode
		if effective == LayoutAuto || effective == Layout2Top1Bottom || effective == Layout1Top2Bottom {
			effective = LayoutGrid2x2
		}
		switch effective {
		case LayoutColumns:
			if cols >= btWideCols && body >= 8 {
				ws := splitWidthsN(cols, gap, 4)
				return btHJoin(gap,
					draw(0, ws[0], body),
					draw(1, ws[1], body),
					draw(2, ws[2], body),
					draw(3, ws[3], body),
				)
			}
		case LayoutGrid2x2:
			if wideEnough && body >= 6 {
				topH := max(body/2, 3)
				botH := max(body-topH, 3)
				w0, w1 := splitWidths2(cols, gap)
				top := btHJoin(gap, draw(0, w0, topH), draw(1, w1, topH))
				bot := btHJoin(gap, draw(2, w0, botH), draw(3, w1, botH))
				return btVStack(top, bot)
			}
		case LayoutRows:
			return m.stackSections(secs, interIdx, cols, body)
		}
		return m.stackSections(secs, interIdx, cols, body)

	default:
		if mode == LayoutColumns && cols >= btWideCols && body >= 8 {
			ws := splitWidthsN(cols, gap, n)
			blocks := make([][]string, n)
			for i := 0; i < n; i++ {
				blocks[i] = draw(i, ws[i], body)
			}
			return btHJoin(gap, blocks...)
		}
		return m.stackSections(secs, interIdx, cols, body)
	}
}

// splitWidths2 divides cols into 2 widths separated by gap.
func splitWidths2(cols, gap int) (int, int) {
	avail := max(cols-gap, 0)
	lw := avail / 2
	rw := avail - lw
	return lw, rw
}

// splitWidths3 divides cols into 3 widths separated by 2 gaps.
func splitWidths3(cols, gap int) (int, int, int) {
	ws := splitWidthsN(cols, gap, 3)
	return ws[0], ws[1], ws[2]
}

// splitWidthsN divides cols into n widths separated by (n-1) gaps.
func splitWidthsN(cols, gap, n int) []int {
	if n <= 0 {
		return nil
	}
	avail := max(cols-gap*(n-1), 0)
	base := avail / n
	rem := avail % n
	out := make([]int, n)
	for i := 0; i < n; i++ {
		out[i] = base
		if i < rem {
			out[i]++
		}
	}
	return out
}

// splitHeights2 chooses top and bottom row counts for two stacked groups.
func (m *btModel) splitHeights2(topSec, _ btSection, cols, body int) (int, int) {
	wantTop := m.sectionRows(topSec, cols)
	topH := min(wantTop, max(body/2, 3))
	botH := max(body-topH, 3)
	return topH, botH
}

// stackSections stacks n sections vertically within body rows.
func (m *btModel) stackSections(secs []btSection, interIdx []int, cols, body int) []string {
	n := len(secs)
	if n == 2 {
		if secs[0].render != nil && secs[1].render != nil {
			topH := min(btStatusPanelH+2, body/2)
			botH := body - topH
			return btVStack(
				m.renderSectionPanel(secs[0], interIdx[0], cols, topH),
				m.renderSectionPanel(secs[1], interIdx[1], cols, botH),
			)
		}
		h1 := min(btMenuRows(secs[0], cols), max(body/2, 3))
		h2 := max(body-h1, 3)
		return btVStack(
			m.renderSectionPanel(secs[0], interIdx[0], cols, h1),
			m.renderSectionPanel(secs[1], interIdx[1], cols, h2),
		)
	}

	heights := make([]int, n)
	rem := body
	for i := 0; i < n; i++ {
		if i == n-1 {
			heights[i] = max(rem, 3)
			break
		}
		fair := max(rem/(n-i), 3)
		want := m.sectionRows(secs[i], cols)
		h := min(want, fair)
		heights[i] = max(h, 3)
		rem -= heights[i]
	}

	blocks := make([][]string, 0, n)
	for i := 0; i < n; i++ {
		blocks = append(blocks, m.renderSectionPanel(secs[i], interIdx[i], cols, heights[i]))
	}
	return btVStack(blocks...)
}

// --- Sub-page chrome skeleton ---

// btPageChrome is what a sub-page contributes to the shared sub-page skeleton.
type btPageChrome struct {
	title    string
	badge    string
	subtitle string
	status   []string
	mode     string
}

// renderSubScreen draws a sub-page from its chrome and its menu panel(s).
func (m *btModel) renderSubScreen(cols, rows int, ch btPageChrome) []string {
	secs := m.sections()
	if len(secs) == 0 {
		secs = []btSection{{title: ch.title}}
	}
	body := rows - 2

	statusH := min(len(ch.status)+2, max(body-5, 3))
	menuH := max(body-statusH, 3)
	if len(secs[0].items)+2 <= menuH {
		secs[0].oneCol = true
	}

	status := btPanel(ch.title, ch.badge, ch.subtitle, cols, statusH, ch.status)
	lines := btVStack(status, m.btMenuPanel(secs[0], 0, cols, menuH))

	appTitle := m.windowTitle
	if appTitle == "" {
		appTitle = "Dashboard"
	}
	segs := []btSegment{
		{text: stWhite.Render(appTitle + " v" + Version), prio: 100},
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
	return append(out, m.footer(cols, ch.mode, hints))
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
