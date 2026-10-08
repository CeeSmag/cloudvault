package main

// Terminal text measurement: every width in the TUI is counted in terminal
// COLUMNS (not bytes or runes). ANSI escape sequences are zero width, box
// drawing / ✓ ● ■ / braille are 1 column, emoji and CJK are 2.

import (
	"strings"

	"github.com/clipperhouse/uax29/v2/graphemes"
	"github.com/mattn/go-runewidth"
)

// widthCond is pinned to non-East-Asian widths so ambiguous glyphs (● ■ ✓ ─)
// always measure 1 column regardless of the user's locale.
var widthCond = func() *runewidth.Condition {
	c := runewidth.NewCondition()
	c.EastAsianWidth = false
	c.StrictEmojiNeutral = true
	return c
}()

// textSegments calls fn for every grapheme cluster or escape sequence in s.
// Escape sequences are reported with width 0.
func textSegments(s string, fn func(seg string, width int) bool) {
	it := graphemes.FromString(s)
	it.AnsiEscapeSequences = true
	for it.Next() {
		seg := it.Value()
		w := 0
		if seg[0] != 0x1b {
			w = widthCond.StringWidth(seg)
		}
		if !fn(seg, w) {
			return
		}
	}
}

// TextWidth returns the number of terminal columns s occupies.
func TextWidth(s string) int {
	n := 0
	textSegments(s, func(_ string, w int) bool { n += w; return true })
	return n
}

// stripANSI removes ANSI escape sequences.
func stripANSI(s string) string {
	var b strings.Builder
	textSegments(s, func(seg string, _ int) bool {
		if seg[0] != 0x1b {
			b.WriteString(seg)
		}
		return true
	})
	return b.String()
}

// FitWidth pads or truncates s to exactly n columns. Truncated text ends in
// "…". The result always ends with a colour reset so styles never leak.
func FitWidth(s string, n int) string {
	if n <= 0 {
		return ""
	}
	w := TextWidth(s)
	if w <= n {
		return s + ansiReset + strings.Repeat(" ", n-w)
	}
	// s is wider than n, so truncateCols yields exactly n-1 columns.
	return truncateCols(s, n-1) + "…" + ansiReset
}

// fitWidth is the legacy name used across the code base.
func fitWidth(s string, n int) string { return FitWidth(s, n) }

// truncateCols returns the longest prefix of s that fits in n columns,
// keeping escape sequences. A wide glyph that would straddle the limit is
// replaced by spaces so the result is exactly min(width(s), n) columns.
func truncateCols(s string, n int) string {
	var b strings.Builder
	used := 0
	textSegments(s, func(seg string, w int) bool {
		if w == 0 {
			b.WriteString(seg)
			return true
		}
		if used+w > n {
			b.WriteString(strings.Repeat(" ", n-used))
			used = n
			return false
		}
		b.WriteString(seg)
		used += w
		return true
	})
	return b.String()
}

// sliceCols returns columns [from, to) of s. SGR state that was active at
// column `from` is re-emitted first so colours carry over; wide glyphs cut by
// either edge become spaces. The result is exactly to-from columns when s is
// wide enough.
func sliceCols(s string, from, to int) string {
	var b, pre strings.Builder
	col := 0
	textSegments(s, func(seg string, w int) bool {
		if w == 0 {
			if col < from {
				pre.WriteString(seg)
			} else if col < to {
				b.WriteString(seg)
			}
			return true
		}
		start, end := col, col+w
		col = end
		switch {
		case end <= from:
		case start >= to:
			return false
		case start < from || end > to:
			lo, hi := max(start, from), min(end, to)
			b.WriteString(strings.Repeat(" ", hi-lo))
		default:
			b.WriteString(seg)
		}
		return true
	})
	return pre.String() + b.String()
}

// padCenter centres s within n columns.
func padCenter(s string, n int) string {
	w := TextWidth(s)
	if w >= n {
		return FitWidth(s, n)
	}
	left := (n - w) / 2
	return strings.Repeat(" ", left) + FitWidth(s, n-left)
}

// wrapANSI word-wraps s (which may contain colour codes) into lines of at
// most width columns. Words longer than a line are broken; a colour that is
// active at a line break continues on the next line.
func wrapANSI(s string, width int) []string {
	width = max(width, 4)
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		line, lineW, active := "", 0, ""
		flush := func() {
			lines = append(lines, line)
			line, lineW = active, 0
		}
		for _, w := range strings.Split(para, " ") {
			ww := TextWidth(w)
			for ww > width {
				if lineW > 0 {
					flush()
				}
				head := sliceCols(w, 0, width)
				active = activeSGR(active, head)
				lines = append(lines, line+head+ansiReset)
				line = active
				w = sliceCols(w, width, ww)
				ww = TextWidth(w)
			}
			switch {
			case lineW == 0:
				line += w
				lineW = ww
			case lineW+1+ww <= width:
				line += " " + w
				lineW += 1 + ww
			default:
				flush()
				line += w
				lineW = ww
			}
			active = activeSGR(active, w)
		}
		lines = append(lines, line)
	}
	return lines
}

// activeSGR returns the colour codes still in effect after s, starting from prev.
func activeSGR(prev, s string) string {
	active := prev
	textSegments(s, func(seg string, _ int) bool {
		if seg[0] == 0x1b && strings.HasSuffix(seg, "m") {
			if seg == ansiReset || seg == "\033[m" {
				active = ""
			} else {
				active += seg
			}
		}
		return true
	})
	return active
}
