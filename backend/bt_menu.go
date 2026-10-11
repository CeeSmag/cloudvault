package main

// Menus: the cursor, the number shortcuts and how a menu panel is drawn.
//
// Unlike the dashboard this replaces, there is a visible cursor. A row is
// highlighted, the arrow keys (or j/k) move it, Enter opens it, and Tab moves
// between panels. Typing a number moves the cursor to that item instead of
// acting at once, which is what lets [1] and [10]-[13] coexist without the
// old guess-the-next-keystroke timer.

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// btMenuGap is the space between the two columns of a wide menu.
const btMenuGap = 3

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

// movePanel moves the cursor to the next menu panel, keeping each panel's own
// row, so Tab between Setup and Quick Actions returns where it was.
func (m *btModel) movePanel(delta int) {
	secs := m.sections()
	if len(secs) < 2 {
		return
	}
	m.digits = ""
	m.sect = (m.sect + delta) % len(secs)
	if m.sect < 0 {
		m.sect += len(secs)
	}
	m.setCursor(m.sect, m.cursorAt())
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
	if sect, idx, ok := m.findByPrefix(want); ok {
		m.digits = want
		m.setCursor(sect, idx)
		return nil
	}
	// The digits so far cannot be continued; treat this one as a fresh start.
	if sect, idx, ok := m.findByPrefix(string(d)); ok {
		m.digits = string(d)
		m.setCursor(sect, idx)
		return nil
	}
	m.digits = ""
	m.setFlash(m.invalidHint(string(d)), true, btFlashHint)
	return nil
}

// findByPrefix finds the first item whose number begins with prefix.
func (m *btModel) findByPrefix(prefix string) (int, int, bool) {
	for si, sec := range m.sections() {
		for ii, it := range sec.items {
			if strings.HasPrefix(strconv.Itoa(it.num), prefix) {
				return si, ii, true
			}
		}
	}
	return 0, 0, false
}

// invalidHint names the keys that do work on this page.
func (m *btModel) invalidHint(key string) string {
	switch m.view {
	case btViewDash:
		return fmt.Sprintf("Nothing on [%s]. Use [1-6] for setup, [7-13] for actions, [99], or [q].", key)
	case btViewDiag:
		return fmt.Sprintf("Nothing on [%s]. Choose [1-6], or Esc to go back.", key)
	default:
		return fmt.Sprintf("Nothing on [%s]. Choose a listed number, or Esc to go back.", key)
	}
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
// Lining the badges up on that column keeps them next to what they describe
// instead of stranding them at the right-hand edge of a wide panel.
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
		// No room for the state; the label is the part worth keeping.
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

// btMenuBody lays a panel's items out as body rows and reports where each row
// landed so a click can find it. One item per row where they all fit, two
// columns where that is the only way to show them all, and a window around
// the cursor when even that is not enough. The y values are relative to the
// first body row; the caller shifts them onto the screen.
func (m *btModel) btMenuBody(sec btSection, sectIdx, w, h int) ([]string, []btZone) {
	items := sec.items
	if len(items) == 0 || w <= 0 || h <= 0 {
		return nil, nil
	}
	numW := btNumTagWidth(items)
	labelW := btLabelWidth(items)
	selSect, selIdx := m.sect, m.cursorAt()
	selected := func(i int) bool { return sectIdx == selSect && i == selIdx }

	if !sec.oneCol && btTwoColumn(w) && len(items) > h && (len(items)+1)/2 <= h {
		// Two columns: the first half down the left, the rest down the right.
		half := (len(items) + 1) / 2
		colW := (w - btMenuGap) / 2
		rightW := w - btMenuGap - colW
		lines := make([]string, 0, half)
		hits := make([]btZone, 0, len(items))
		for r := 0; r < half; r++ {
			left := m.btMenuRow(items[r], colW, numW, labelW, selected(r))
			hits = append(hits, btZone{y: r, x0: 0, x1: colW, sect: sectIdx, idx: r})
			right := strings.Repeat(" ", max(rightW, 0))
			if j := r + half; j < len(items) {
				right = m.btMenuRow(items[j], rightW, numW, labelW, selected(j))
				hits = append(hits, btZone{y: r, x0: colW + btMenuGap, x1: w, sect: sectIdx, idx: j})
			}
			lines = append(lines, left+stBorder.Render(" │ ")+right)
		}
		return lines, hits
	}

	// One column, scrolled to keep the cursor in view.
	start := 0
	if len(items) > h {
		if sectIdx == selSect {
			start = min(max(selIdx-h/2, 0), len(items)-h)
		}
		items = items[start : start+h]
	}
	lines := make([]string, 0, len(items))
	hits := make([]btZone, 0, len(items))
	for i, it := range items {
		lines = append(lines, m.btMenuRow(it, w, numW, labelW, selected(start+i)))
		hits = append(hits, btZone{y: i, x0: 0, x1: w, sect: sectIdx, idx: start + i})
	}
	return lines, hits
}

// btMenuPanel frames a menu panel and returns the clickable rows in panel
// coordinates (the top border is row 0, so body rows start at 1).
func (m *btModel) btMenuPanel(sec btSection, sectIdx, w, h int) ([]string, []btZone) {
	body, hits := m.btMenuBody(sec, sectIdx, w-4, h-2)
	for i := range hits {
		hits[i].y++
		hits[i].x0 += 2
		hits[i].x1 += 2
	}
	return btPanel(sec.title, sec.badge, sec.subtitle, w, h, body), hits
}

// btShiftZones moves zones onto the screen.
func btShiftZones(hits []btZone, dx, dy int) []btZone {
	out := make([]btZone, 0, len(hits))
	for _, z := range hits {
		z.y += dy
		z.x0 += dx
		z.x1 += dx
		out = append(out, z)
	}
	return out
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
