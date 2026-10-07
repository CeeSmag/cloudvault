package main

// Panel / layout primitives. Every helper returns exactly the requested number
// of lines, each exactly the requested number of columns wide.

import (
	"fmt"
	"strings"
)

// panelDivider marks a body line that Panel draws as a full-width ├── label ──┤ rule.
const panelDivider = "\x00divider:"

// Divider returns a body line rendered by Panel as a horizontal rule.
func Divider(label string) string { return panelDivider + label }

// BlankBlock returns h lines of w spaces.
func BlankBlock(w, h int) []string {
	out := make([]string, max(h, 0))
	for i := range out {
		out[i] = strings.Repeat(" ", max(w, 0))
	}
	return out
}

// Panel renders a btop-style box with an inverted-tab title, optional status
// badge and optional bottom subtitle. Body lines beyond h-2 are dropped,
// missing lines are blank.
func Panel(title, badge, subtitle string, w, h int, body []string) []string {
	if h <= 0 {
		return nil
	}
	if w < 2 {
		return BlankBlock(w, h)
	}
	out := make([]string, 0, h)
	out = append(out, panelTop(title, badge, w))
	if h == 1 {
		return out
	}
	inner := w - 2
	for i := 0; i < h-2; i++ {
		line := ""
		if i < len(body) {
			line = body[i]
		}
		if strings.HasPrefix(line, panelDivider) {
			out = append(out, panelRule(strings.TrimPrefix(line, panelDivider), w))
			continue
		}
		var content string
		if inner >= 2 {
			content = " " + FitWidth(line, inner-2) + " "
		} else {
			content = strings.Repeat(" ", inner)
		}
		out = append(out, colBorder+"│"+ansiReset+content+colBorder+"│"+ansiReset)
	}
	out = append(out, panelBottom(subtitle, w))
	return out
}

func dashes(n int) string { return strings.Repeat("─", max(n, 0)) }

// panelTop draws ╭─┐ Title ┌───┐ Badge ┌────╮, degrading gracefully: the
// title is truncated first, then dropped (badge kept), then everything.
func panelTop(title, badge string, w int) string {
	tw, bw := TextWidth(title), TextWidth(badge)
	plain := colBorder + "╭" + dashes(w-2) + "╮" + ansiReset
	tab := func(label string, labelW int, style string) string {
		return fmt.Sprintf("%s╭─┐ %s%s%s %s┌%s╮%s", colBorder, style, label, ansiReset+colBorder, colBorder, dashes(w-7-labelW), ansiReset)
	}
	if badge != "" {
		if room := w - 15 - bw; room >= min(tw, 4) && tw > 0 {
			t := title
			if tw > room {
				t = FitWidth(title, room)
				tw = room
			}
			return fmt.Sprintf("%s╭─┐ %s%s%s ┌───┐ %s%s ┌%s╮%s",
				colBorder, ansiBold+colCyan, t, ansiReset+colBorder, badge, ansiReset+colBorder, dashes(w-14-tw-bw), ansiReset)
		}
		if w-8 >= bw {
			return tab(badge, bw, "")
		}
	}
	if title != "" && w-8 >= 1 {
		if tw > w-8 {
			title = FitWidth(title, w-8)
			tw = w - 8
		}
		return tab(title, tw, ansiBold+colWhite)
	}
	return plain
}

// panelBottom draws ╰─┘ subtitle └───╯ (or a plain rule if it can't fit).
func panelBottom(sub string, w int) string {
	sw := TextWidth(sub)
	if sub != "" {
		room := w - 10
		if room >= min(sw, 6) && room > 0 {
			if sw > room {
				sub = FitWidth(sub, room)
				sw = room
			}
			return fmt.Sprintf("%s╰─┘ %s%s%s └──%s╯%s", colBorder, colMuted, sub, ansiReset+colBorder, dashes(w-9-sw), ansiReset)
		}
	}
	return colBorder + "╰" + dashes(w-2) + "╯" + ansiReset
}

// panelRule draws ├── LABEL ────┤.
func panelRule(label string, w int) string {
	lw := TextWidth(label)
	if label == "" || w-7 < lw {
		return colBorder + "├" + dashes(w-2) + "┤" + ansiReset
	}
	return colBorder + "├──" + ansiBold + colBrightCyan + " " + label + " " + ansiReset + colBorder + dashes(w-6-lw) + "┤" + ansiReset
}

// HJoin places blocks side by side separated by gap spaces. Shorter blocks
// are padded with blank lines of their own width.
func HJoin(gap int, blocks ...[]string) []string {
	h := 0
	for _, b := range blocks {
		h = max(h, len(b))
	}
	out := make([]string, h)
	for i := range out {
		var sb strings.Builder
		for j, b := range blocks {
			if j > 0 {
				sb.WriteString(strings.Repeat(" ", gap))
			}
			if i < len(b) {
				sb.WriteString(b[i])
			} else if len(b) > 0 {
				sb.WriteString(strings.Repeat(" ", TextWidth(b[0])))
			}
		}
		out[i] = sb.String()
	}
	return out
}

// Overlay draws box centred on top of base (a frame of exactly cols columns).
// The box is clipped to the frame.
func Overlay(base []string, box []string, cols int) []string {
	if len(box) == 0 || len(base) == 0 {
		return base
	}
	bw := min(TextWidth(box[0]), cols)
	bh := min(len(box), len(base))
	x := (cols - bw) / 2
	y := (len(base) - bh) / 2
	out := append([]string(nil), base...)
	for i := 0; i < bh; i++ {
		row := out[y+i]
		out[y+i] = sliceCols(row, 0, x) + ansiReset + FitWidth(box[i], bw) + sliceCols(row, x+bw, cols) + ansiReset
	}
	return out
}

// VStack concatenates blocks top to bottom.
func VStack(blocks ...[]string) []string {
	var out []string
	for _, b := range blocks {
		out = append(out, b...)
	}
	return out
}
