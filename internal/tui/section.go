package tui

// Section: one panel on a page.
//
// A section can be an interactive menu of options/add-ons (items) or a live
// status/telemetry panel (render), or both. The cursor and number-shortcut
// navigation operate uniformly across all interactive sections on the active
// page.

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// btMenuGap is the space between the two columns of a wide menu.
const btMenuGap = 3

// btItem is one selectable option, add-on, plugin, or extension in a section.
type btItem struct {
	num   int                    // the number that selects it: 1-19, 99, etc.
	order int                    // optional sort key within the section (0 = use num)
	label string                 // what it is called
	badge func(*btModel) string  // its current state, already styled
	run   func(*btModel) tea.Cmd // what pressing Enter does
}

func (it btItem) effectiveOrder() int {
	if it.order != 0 {
		return it.order
	}
	return it.num
}

// WithOrder returns a copy of the item with an explicit sort order inside its section.
func (it btItem) WithOrder(order int) btItem {
	it.order = order
	return it
}

// btOption is an alias for btItem representing a section option/add-on.
type btOption = btItem

// btSection is one panel on a page: either a group of interactive options
// under one title, or a custom-rendered telemetry/status panel.
type btSection struct {
	id       string
	title    string
	badge    string
	subtitle string
	oneCol   bool // keep one item per row even where two columns would fit
	items    []btItem
	singular string
	plural   string
	// render draws a custom body of innerW x innerH cells when non-nil
	// (used by live telemetry panels such as CloudVault System and Tailscale).
	render func(m *btModel, innerW, innerH int) []string
	// minH is the preferred minimum height (including borders) when stacked.
	minH int
}

// isInteractive reports whether the section holds selectable menu items.
func (s btSection) isInteractive() bool {
	return len(s.items) > 0
}

// withSectionAddons appends any dynamically registered add-ons/plugins for sec.id
// and orders items deterministically by their effective order.
func (m *btModel) withSectionAddons(sec btSection) btSection {
	if m.addons != nil && len(m.addons[sec.id]) > 0 {
		merged := append(append([]btItem(nil), sec.items...), m.addons[sec.id]...)
		slices.SortStableFunc(merged, func(a, b btItem) int {
			return cmp.Compare(a.effectiveOrder(), b.effectiveOrder())
		})
		sec.items = merged
	}
	return sec
}

// registerAddon dynamically attaches one or more options/add-ons/plugins to a
// section identified by sectionID (e.g. "setup", "actions", "settings", "theme").
func (m *btModel) registerAddon(sectionID string, items ...btItem) {
	if m.addons == nil {
		m.addons = make(map[string][]btItem)
	}
	m.addons[sectionID] = append(m.addons[sectionID], items...)
}

// renderSectionPanel renders the section as a bordered panel of w x h cells.
func (m *btModel) renderSectionPanel(sec btSection, sectIdx, w, h int) []string {
	if w <= 0 || h <= 0 {
		return nil
	}
	if sec.render != nil {
		return btPanel(sec.title, sec.badge, sec.subtitle, w, h, sec.render(m, max(w-4, 0), max(h-2, 0)))
	}
	return m.btMenuPanel(sec, sectIdx, w, h)
}

// sectionRows returns how many rows a section needs to show all its content
// at width w (including the 2 border rows).
func (m *btModel) sectionRows(sec btSection, w int) int {
	if sec.minH > 0 {
		return sec.minH
	}
	if sec.render != nil {
		lines := sec.render(m, max(w-4, 0), 0)
		return max(len(lines)+2, 3)
	}
	return btMenuRows(sec, w) + 2*m.sectionOptionGap()
}

// items is the menu panel the cursor is in.
func (m *btModel) items() []btItem {
	secs := m.sections()
	if m.sect < 0 || m.sect >= len(secs) {
		return nil
	}
	return secs[m.sect].items
}

// cursorAt is the cursor row inside the current panel.
func (m *btModel) cursorAt() int {
	if m.sect < 0 || m.sect >= len(m.cur) {
		return 0
	}
	return m.cur[m.sect]
}

// setCursor puts the cursor on one row of one panel.
func (m *btModel) setCursor(sect, idx int) {
	secs := m.sections()
	if sect < 0 || sect >= len(secs) {
		return
	}
	for len(m.cur) < len(secs) {
		m.cur = append(m.cur, 0)
	}
	n := len(secs[sect].items)
	if n == 0 {
		return
	}
	m.sect = sect
	m.cur[sect] = (idx%n + n) % n
}

// moveCursor steps the cursor within its panel, wrapping at both ends.
func (m *btModel) moveCursor(delta int) {
	m.digits = ""
	m.setCursor(m.sect, m.cursorAt()+delta)
}

// movePanel moves the cursor to the next interactive menu panel on the page,
// keeping each panel's own row so switching back returns where it was.
func (m *btModel) movePanel(delta int) {
	secs := m.sections()
	if len(secs) < 2 {
		return
	}
	m.digits = ""
	n := len(secs)
	for step := 1; step <= n; step++ {
		cand := ((m.sect+delta*step)%n + n) % n
		if len(secs[cand].items) > 0 {
			m.sect = cand
			m.setCursor(m.sect, m.cursorAt())
			return
		}
	}
}

// activate opens the highlighted item.
func (m *btModel) activate() tea.Cmd {
	m.digits = ""
	items := m.items()
	idx := m.cursorAt()
	if idx < 0 || idx >= len(items) || items[idx].run == nil {
		return nil
	}
	return items[idx].run(m)
}

// typeDigit extends the number being typed and moves the cursor to the first
// item whose number starts with it. Enter then opens it, so "1" and "13" are
// both reachable with no timer and nothing opens by accident.
func (m *btModel) typeDigit(d rune) tea.Cmd {
	want := m.digits + string(d)
	if page, sect, idx, ok := m.findItemByPrefix(want); ok {
		m.digits = want
		if m.view == btViewDash && m.dashPage != page {
			m.setDashPage(page, sect, idx)
		} else {
			m.setCursor(sect, idx)
		}
		return nil
	}
	// The digits so far cannot be continued; treat this one as a fresh start.
	if page, sect, idx, ok := m.findItemByPrefix(string(d)); ok {
		m.digits = string(d)
		if m.view == btViewDash && m.dashPage != page {
			m.setDashPage(page, sect, idx)
		} else {
			m.setCursor(sect, idx)
		}
		return nil
	}
	m.digits = ""
	m.setFlash(m.invalidHint(string(d)), true, btFlashHint)
	return nil
}

// findItemByPrefix finds the first item whose number begins with prefix across
// views and all registered dashboard pages and their sections.
func (m *btModel) findItemByPrefix(prefix string) (btDashPage, int, int, bool) {
	if m.view != btViewDash {
		for si, sec := range m.sections() {
			for ii, it := range sec.items {
				if strings.HasPrefix(strconv.Itoa(it.num), prefix) {
					return 0, si, ii, true
				}
			}
		}
		return 0, 0, 0, false
	}

	// On dashboard: check active page's interactive sections first.
	for si, sec := range m.sections() {
		for ii, it := range sec.items {
			if strings.HasPrefix(strconv.Itoa(it.num), prefix) {
				return m.dashPage, si, ii, true
			}
		}
	}

	// Then walk every registered dashboard page and its interactive sections.
	for _, page := range m.dashPages() {
		for si, sec := range m.interactiveSections(m.pageSections(page)) {
			for ii, it := range sec.items {
				if strings.HasPrefix(strconv.Itoa(it.num), prefix) {
					return page.id, si, ii, true
				}
			}
		}
	}
	return 0, 0, 0, false
}

// btNumTagWidth is the width of the widest "[n]" in a panel, so every label
// in it starts in the same column.
func btNumTagWidth(items []btItem) int {
	w := 3
	for _, it := range items {
		if n := len(strconv.Itoa(it.num)) + 2; n > w {
			w = n
		}
	}
	return w
}

// btLabelWidth is the width of the longest label in a list, which is the
// column every badge in that list starts at.
func btLabelWidth(items []btItem) int {
	w := 0
	for _, it := range items {
		if n := btWidth(it.label); n > w {
			w = n
		}
	}
	return w
}

// btMenuRow draws one menu row w cells wide: the cursor, the number, the
// label, and the item's state one space after the longest label in the list.
func (m *btModel) btMenuRow(it btItem, w, numW, labelW int, selected bool) string {
	if w <= 0 {
		return ""
	}
	badge := ""
	if it.badge != nil {
		badge = it.badge(m)
	}
	mark := "  "
	if selected {
		mark = stKey.Render("❯") + " "
	}
	head := mark + stKey.Render(btPad(fmt.Sprintf("[%d]", it.num), numW)) + " "
	avail := w - btWidth(head)
	if avail <= 0 {
		return btFit(head, w)
	}
	bw := btWidth(badge)
	if badge == "" || bw+2 > avail {
		return btFit(head+m.btLabelText(it.label, avail, selected), w)
	}
	col := min(max(labelW, 1), avail-bw-1)
	return btFit(head+m.btLabelText(it.label, col, selected)+" "+badge, w)
}

// btLabelText fits a label to exactly w cells and highlights it when the
// cursor is on it.
func (m *btModel) btLabelText(label string, w int, selected bool) string {
	text := btPad(btTrunc(label, w), w)
	if selected {
		return stWhite.Render(text)
	}
	return text
}

// btMenuBody lays a panel's items out as body rows: one item per row where
// they all fit, two columns where that is the only way to show them all, and
// a window around the cursor when even that is not enough. It insets the
// options on all 4 sides (top, bottom, left, right) by m.sectionOptionGap().
func (m *btModel) btMenuBody(sec btSection, sectIdx, w, h int) []string {
	items := sec.items
	if len(items) == 0 || w <= 0 || h <= 0 {
		return nil
	}
	hPad := m.sectionOptionGap()
	if w-2*hPad < 16 {
		hPad = max((w-16)/2, 0)
	}
	vPad := m.sectionOptionGap()
	if h-2*vPad < 1 {
		vPad = max((h-1)/2, 0)
	}
	innerW := max(w-2*hPad, 1)
	innerH := max(h-2*vPad, 1)
	padStr := strings.Repeat(" ", hPad)

	topPad := make([]string, vPad)

	numW := btNumTagWidth(items)
	labelW := btLabelWidth(items)
	selSect, selIdx := m.sect, m.cursorAt()
	selected := func(i int) bool { return sectIdx == selSect && i == selIdx }

	if !sec.oneCol && btTwoColumn(innerW) && len(items) > innerH && (len(items)+1)/2 <= innerH {
		half := (len(items) + 1) / 2
		colW := (innerW - btMenuGap) / 2
		rightW := innerW - btMenuGap - colW
		lines := make([]string, 0, vPad+half)
		lines = append(lines, topPad...)
		for r := 0; r < half; r++ {
			left := m.btMenuRow(items[r], colW, numW, labelW, selected(r))
			right := strings.Repeat(" ", max(rightW, 0))
			if j := r + half; j < len(items) {
				right = m.btMenuRow(items[j], rightW, numW, labelW, selected(j))
			}
			lines = append(lines, btFit(padStr+left+stBorder.Render(" │ ")+right, w))
		}
		return lines
	}

	start := 0
	if len(items) > innerH {
		if sectIdx == selSect {
			start = min(max(selIdx-innerH/2, 0), len(items)-innerH)
		}
		items = items[start : start+innerH]
	}
	lines := make([]string, 0, vPad+len(items))
	lines = append(lines, topPad...)
	for i, it := range items {
		lines = append(lines, btFit(padStr+m.btMenuRow(it, innerW, numW, labelW, selected(start+i)), w))
	}
	return lines
}

// btMenuPanel frames a menu panel.
func (m *btModel) btMenuPanel(sec btSection, sectIdx, w, h int) []string {
	return btPanel(sec.title, sec.badge, sec.subtitle, w, h, m.btMenuBody(sec, sectIdx, w-4, h-2))
}

// btTwoColumn reports whether a menu of the given inner width is wide enough
// to be read in two columns.
func btTwoColumn(innerW int) bool { return innerW >= btMenu2Cols-4 }

// btMenuRows is how many rows a panel needs to show every item: one per item,
// or half that in two columns, plus the two borders.
func btMenuRows(sec btSection, w int) int {
	if len(sec.items) == 0 {
		return 2
	}
	if !sec.oneCol && btTwoColumn(w-4) {
		return (len(sec.items)+1)/2 + 2
	}
	return len(sec.items) + 2
}
