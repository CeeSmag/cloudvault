package tui

// Width-safe text helpers for the Bubble Tea dashboard.
//
// Every row the dashboard draws has to be exactly as wide as the terminal, and
// the strings are full of ANSI styling, CJK names and emoji peer names. All
// measuring and cutting therefore goes through x/ansi, which counts terminal
// cells and treats escape sequences as zero width - the same width method
// lipgloss uses, so a string measured here lays out the way lipgloss joins it.

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// btWidth is the width of s in terminal cells, ignoring ANSI sequences.
func btWidth(s string) int { return ansi.StringWidth(s) }

// btTrunc cuts s to at most w cells, ending in "…" when something was cut.
func btTrunc(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if btWidth(s) <= w {
		return s
	}
	if w == 1 {
		return "…"
	}
	return ansi.Truncate(s, w, "…")
}

// btPad right-pads s with spaces to exactly w cells (no-op when it is wider).
func btPad(s string, w int) string {
	if gap := w - btWidth(s); gap > 0 {
		return s + strings.Repeat(" ", gap)
	}
	return s
}

// btFit makes s exactly w cells wide: truncated with "…" or padded with
// spaces. It is the last thing every row passes through.
func btFit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	return btPad(btTrunc(s, w), w)
}

// btCenter pads s on both sides so it sits in the middle of w cells.
func btCenter(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = btTrunc(s, w)
	left := (w - btWidth(s)) / 2
	if left < 0 {
		left = 0
	}
	return btPad(strings.Repeat(" ", left)+s, w)
}

// btWrap breaks s into lines of at most w cells, preferring word breaks and
// falling back to a hard break for a word that is too long on its own.
func btWrap(s string, w int) []string {
	if w <= 0 {
		return nil
	}
	return strings.Split(ansi.Wrap(s, w, " -"), "\n")
}

// btSlice returns the cells [left, right) of s, keeping the styling that was
// active at the cut. It is how a wide row is sliced into columns.
func btSlice(s string, left, right int) string {
	if right <= left {
		return ""
	}
	return ansi.Cut(s, left, right)
}

// btLogIndent is how far a wrapped log line is set in under its first row,
// so the timestamp on the next entry stands out from a continuation.
const btLogIndent = 4

// btLogRows wraps one log entry to w cells, setting any continuation rows in
// by btLogIndent spaces when there is room to do so.
func btLogRows(line string, w int) []string {
	if w <= 0 {
		return nil
	}
	if btWidth(line) <= w {
		return []string{line}
	}
	if w <= btLogIndent+4 {
		return btWrap(line, w)
	}
	first := btWrap(line, w)[0]
	rest := strings.TrimLeft(btSlice(line, btWidth(first), btWidth(line)), " ")
	if rest == "" {
		return []string{first}
	}
	pad := strings.Repeat(" ", btLogIndent)
	tail := btWrap(rest, w-btLogIndent)
	rows := make([]string, 0, 1+len(tail))
	rows = append(rows, first)
	for _, r := range tail {
		rows = append(rows, pad+r)
	}
	return rows
}
