package tui

// Layout: how the dashboard arranges itself in the space it is given.
//
// The terminal can be anything from a 40x10 corner of a tiling window manager
// to a 250x80 full screen, so the header, the footer and the body each have a
// rule for giving things up in a sensible order: the header drops its least
// useful segment, the footer drops hints but never the quit key, and the body
// switches between three arrangements.

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
)

// Hard floor. Below this the dashboard says so instead of drawing a frame
// nothing could be read from.
const (
	btMinCols = 40
	btMinRows = 10
)

// Body sizes, in rows and columns.
const (
	btStatusPanelH = 11  // 9 status rows plus the two borders
	btMenuH2       = 13  // two-column menus: 3 + 6 rows plus borders
	btMenuH1       = 22  // one-column menus: 6 + 12 rows plus borders
	btWideCols     = 100 // side-by-side status panels from here up
	btTightCols    = 80  // still side by side when stacking does not fit
	btMenu2Cols    = 76  // a two-column menu needs this much width
)

// Theme spacing bounds and defaults for the 4 dashboard spacing layers:
//  1. Terminal <-> Page:    0..6  (default 0)
//  2. Page <-> Section:     0..6  (default 0)
//  3. Section <-> Section:  0..10 (default 2)
//  4. Section <-> Option:   0..6  (default 0)
const (
	btTerminalPageGapMin     = 0
	btTerminalPageGapMax     = 6
	btTerminalPageGapDefault = 0

	btPageSectionGapMin     = 0
	btPageSectionGapMax     = 6
	btPageSectionGapDefault = 0

	btSectionGapMin     = 0
	btSectionGapMax     = 10
	btSectionGapDefault = 2

	btSectionOptionGapMin     = 0
	btSectionOptionGapMax     = 6
	btSectionOptionGapDefault = 0
)

// Package-level runtime spacing overrides (synced with user config).
var (
	btTerminalPageGap  = btTerminalPageGapDefault
	btPageSectionGap   = btPageSectionGapDefault
	btSectionPadding   = btSectionGapDefault
	btSectionGap       = btSectionGapDefault
	btSectionOptionGap = btSectionOptionGapDefault
)

// btSectionPad returns the configured padding between section panels, clamped to [0, 10].
func btSectionPad() int {
	if btSectionPadding != btSectionGapDefault {
		return min(max(btSectionPadding, btSectionGapMin), btSectionGapMax)
	}
	if btSectionGap != btSectionGapDefault {
		return min(max(btSectionGap, btSectionGapMin), btSectionGapMax)
	}
	return btSectionGapDefault
}

// terminalPageGap returns the active horizontal space between the terminal edge and the page.
func (m *btModel) terminalPageGap() int {
	if m.cfg.TerminalPageGap != nil {
		return m.cfg.EffectiveTerminalPageGap()
	}
	return min(max(btTerminalPageGap, btTerminalPageGapMin), btTerminalPageGapMax)
}

// pageSectionGap returns the active horizontal space between the page and its sections.
func (m *btModel) pageSectionGap() int {
	if m.cfg.PageSectionGap != nil {
		return m.cfg.EffectivePageSectionGap()
	}
	return min(max(btPageSectionGap, btPageSectionGapMin), btPageSectionGapMax)
}

// sectionGap returns the active horizontal gap between side-by-side panels:
// the user's saved theme setting when present, or the package-level default/override.
func (m *btModel) sectionGap() int {
	if m.cfg.SectionGap != nil {
		return m.cfg.EffectiveSectionGap()
	}
	return btSectionPad()
}

// sectionOptionGap returns the active horizontal space between a section border and its options/add-ons.
func (m *btModel) sectionOptionGap() int {
	if m.cfg.SectionOptionGap != nil {
		return m.cfg.EffectiveSectionOptionGap()
	}
	return min(max(btSectionOptionGap, btSectionOptionGapMin), btSectionOptionGapMax)
}

// btLayout is which arrangement the dashboard body uses.
type btLayout int

const (
	btLayoutWide    btLayout = iota // status panels side by side
	btLayoutStacked                 // status panels one above the other
	btLayoutCompact                 // one merged summary panel
)

// btChooseLayout picks the arrangement for a body of cols x h, where h is the
// rows left after the header and footer. A terminal wide and tall enough gets
// the panels side by side; a tall but narrow one stacks them at full width
// instead of truncating every row; anything shorter gets the merged summary.
func btChooseLayout(cols, h int) btLayout {
	menuH := btMenuH1
	if cols >= btMenu2Cols {
		menuH = btMenuH2
	}
	switch {
	case cols >= btWideCols && h >= 21:
		return btLayoutWide
	case h >= 2*btStatusPanelH+menuH:
		return btLayoutStacked
	case cols >= btTightCols && h >= 21:
		return btLayoutWide
	default:
		return btLayoutCompact
	}
}

// btSegment is one piece of the header strip. Lower priorities are dropped
// first when the strip does not fit.
type btSegment struct {
	text string
	prio int
}

// btFitSegments joins the segments with " │ " separators, dropping the least
// important ones until the strip fits in budget cells. The first segment is
// never dropped, so the header always says which program this is.
func btFitSegments(segs []btSegment, budget int) string {
	keep := make([]bool, len(segs))
	for i := range keep {
		keep[i] = true
	}
	for {
		strip := btJoinSegments(segs, keep)
		if btWidth(strip) <= budget || !btDropWeakest(segs, keep) {
			return strip
		}
	}
}

// btJoinSegments renders the kept segments in order.
func btJoinSegments(segs []btSegment, keep []bool) string {
	parts := make([]string, 0, len(segs))
	for i, s := range segs {
		if keep[i] && s.text != "" {
			parts = append(parts, s.text)
		}
	}
	return strings.Join(parts, stBorder.Render(" │ "))
}

// btDropWeakest drops the lowest-priority segment still kept, except the
// first one. It reports whether anything was dropped.
func btDropWeakest(segs []btSegment, keep []bool) bool {
	worst, found := 0, false
	for i := 1; i < len(segs); i++ {
		if !keep[i] {
			continue
		}
		if !found || segs[i].prio < segs[worst].prio {
			worst, found = i, true
		}
	}
	if found {
		keep[worst] = false
	}
	return found
}

// btHint is one key hint in the footer.
type btHint struct {
	key   string
	label string
	style lipgloss.Style
	prio  int
}

// btFitHints renders the hint strip, dropping the least important hints until
// it fits. Give the hint that must survive the highest priority.
func btFitHints(hints []btHint, budget int) string {
	keep := make([]bool, len(hints))
	for i := range keep {
		keep[i] = true
	}
	for {
		strip := btJoinHints(hints, keep)
		if btWidth(strip) <= budget {
			return strip
		}
		worst, found := -1, false
		for i := range hints {
			if !keep[i] {
				continue
			}
			if !found || hints[i].prio < hints[worst].prio {
				worst, found = i, true
			}
		}
		if !found {
			return strip
		}
		keep[worst] = false
	}
}

// btJoinHints renders the kept hints as "[key] label" runs.
func btJoinHints(hints []btHint, keep []bool) string {
	var sb strings.Builder
	for i, h := range hints {
		if !keep[i] {
			continue
		}
		if sb.Len() > 0 {
			sb.WriteString(" ")
		}
		sb.WriteString(h.style.Render("["+h.key+"]") + " " + stMuted.Render(h.label))
	}
	return sb.String()
}

// btFrame normalises a block to exactly rows lines of exactly cols cells,
// which is what the renderer hands to Bubble Tea.
func btFrame(lines []string, cols, rows int) []string {
	out := make([]string, 0, rows)
	for i := 0; i < rows; i++ {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		out = append(out, btFit(line, cols))
	}
	return out
}

// btOverlay centres box over base. A box taller than the screen keeps its
// top rows and its last two, because those hold the keys and the bottom
// border - a clipped pop-up with no visible keys is a dead end.
func btOverlay(base, box []string, cols, rows int) []string {
	if len(box) == 0 {
		return base
	}
	box = btClipHeight(box, rows)
	w := 0
	for _, line := range box {
		if lw := btWidth(line); lw > w {
			w = lw
		}
	}
	left := (cols - w) / 2
	if left < 0 {
		left = 0
	}
	top := (rows - len(box)) / 2
	if top < 0 {
		top = 0
	}
	out := append([]string(nil), base...)
	for i, line := range box {
		row := top + i
		if row < 0 || row >= len(out) {
			continue
		}
		prefix := btFit(btSlice(out[row], 0, left), left)
		suffix := btSlice(out[row], left+w, cols)
		out[row] = btFit(prefix+btFit(line, w)+suffix, cols)
	}
	return out
}

// btClipHeight trims a block to at most h rows, keeping the top and the last
// two rows.
func btClipHeight(block []string, h int) []string {
	if h <= 0 || len(block) <= h {
		return block
	}
	if h <= 2 {
		return block[len(block)-h:]
	}
	out := append([]string(nil), block[:h-2]...)
	return append(out, block[len(block)-2:]...)
}

// btTooSmallNotice is what the dashboard shows below the floor: the size it
// has, the size it needs, and the one key that still works.
func btTooSmallNotice(cols, rows int) []string {
	lines := []string{
		stAmber.Render("Terminal too small"),
		stMuted.Render(fmt.Sprintf("%dx%d, need %dx%d", cols, rows, btMinCols, btMinRows)),
		stMuted.Render("q quits"),
	}
	out := make([]string, 0, rows)
	top := (rows - len(lines)) / 2
	for i := 0; i < rows; i++ {
		if i-top >= 0 && i-top < len(lines) {
			out = append(out, btCenter(lines[i-top], cols))
			continue
		}
		out = append(out, strings.Repeat(" ", max(cols, 0)))
	}
	return out
}
