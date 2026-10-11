package main

// The panel: the one piece of the old dashboard the new one keeps, rebuilt.
//
// A panel is a rounded box whose top border carries an inverted tab with the
// title and an optional badge, and whose bottom border can carry a subtitle:
//
//	╭─┐ CloudVault System ┌───┐ ● ONLINE ┌────────────╮
//	│ CPU     [■■■■■■■■■■■■■■■■]   12.5%              │
//	├── NETWORK ─────────────────────────────────────┤
//	│ Net     ▲ 340.0 KB/s   ▼ 1.2 MB/s              │
//	╰─┘ cloudvault.service └─────────────────────────╯
//
// Every panel is exactly w cells wide and h rows tall, whatever it is given:
// a long title is truncated, then dropped in favour of the badge, and a box
// too narrow for a tab falls back to a plain ╭───╮ rule. Callers pass body
// rows already styled; the panel only frames, pads and clips them.

import "strings"

// btDividerMark prefixes a body row that should render as a labelled rule
// instead of text. btDivider builds one.
const btDividerMark = "\x00div:"

// btDivider marks a body row as a ├── LABEL ──┤ rule.
func btDivider(label string) string { return btDividerMark + label }

// btPanel frames body into a w x h panel. Rows beyond h-2 are dropped and
// missing rows are left blank, so the result is always exactly h lines of
// exactly w cells.
func btPanel(title, badge, subtitle string, w, h int, body []string) []string {
	if w <= 0 || h <= 0 {
		return nil
	}
	out := make([]string, 0, h)
	out = append(out, btPanelTop(title, badge, w))
	if h == 1 {
		return out
	}
	inner := h - 2
	for i := 0; i < inner; i++ {
		line := ""
		if i < len(body) {
			line = body[i]
		}
		if label, ok := strings.CutPrefix(line, btDividerMark); ok {
			out = append(out, btPanelRule(label, w))
			continue
		}
		out = append(out, btPanelRow(line, w))
	}
	out = append(out, btPanelBottom(subtitle, w))
	return out
}

// btPanelRow frames one body row: │ content │, with the content padded or
// truncated to the w-4 cells between the borders.
func btPanelRow(content string, w int) string {
	switch {
	case w <= 0:
		return ""
	case w == 1:
		return stBorder.Render("│")
	case w == 2:
		return stBorder.Render("││")
	case w == 3:
		return stBorder.Render("│") + " " + stBorder.Render("│")
	}
	return stBorder.Render("│") + " " + btFit(content, w-4) + " " + stBorder.Render("│")
}

// btPanelTop draws the top border, degrading in four steps: title and badge,
// truncated title and badge, badge or title alone, then a plain rule.
func btPanelTop(title, badge string, w int) string {
	if w < 4 {
		return stBorder.Render(btCorners("╭", "╮", w))
	}
	tw, bw := btWidth(title), btWidth(badge)
	if title != "" && badge != "" {
		if fill := w - 14 - tw - bw; fill >= 1 {
			return btTabTop(title, badge, fill)
		}
		// Keep the badge and shorten the title, but only while the title is
		// still worth reading.
		if avail := w - 15 - bw; avail >= 4 {
			t := btTrunc(title, avail)
			return btTabTop(t, badge, w-14-btWidth(t)-bw)
		}
	}
	if badge != "" {
		if fill := w - 7 - bw; fill >= 1 {
			return btSoloTop(badge, fill, false)
		}
	}
	if title != "" {
		if fill := w - 7 - tw; fill >= 1 {
			return btSoloTop(title, fill, true)
		}
		if avail := w - 8; avail >= 1 {
			t := btTrunc(title, avail)
			return btSoloTop(t, w-7-btWidth(t), true)
		}
	}
	return stBorder.Render("╭" + strings.Repeat("─", w-2) + "╮")
}

// btTabTop is the full tab: ╭─┐ Title ┌───┐ Badge ┌──╮.
func btTabTop(title, badge string, fill int) string {
	return stBorder.Render("╭─┐ ") + stTitle.Render(title) +
		stBorder.Render(" ┌───┐ ") + badge +
		stBorder.Render(" ┌"+strings.Repeat("─", fill)+"╮")
}

// btSoloTop is the tab with one label: ╭─┐ Label ┌──╮.
func btSoloTop(label string, fill int, isTitle bool) string {
	text := label
	if isTitle {
		text = stTitle.Render(label)
	}
	return stBorder.Render("╭─┐ ") + text +
		stBorder.Render(" ┌"+strings.Repeat("─", fill)+"╮")
}

// btPanelBottom draws the bottom border, with the subtitle in its own tab
// when it fits: ╰─┘ subtitle └──╯.
func btPanelBottom(subtitle string, w int) string {
	if w < 4 {
		return stBorder.Render(btCorners("╰", "╯", w))
	}
	if subtitle != "" {
		sw := btWidth(subtitle)
		if fill := w - 9 - sw; fill >= 1 {
			return stBorder.Render("╰─┘ ") + stMuted.Render(subtitle) +
				stBorder.Render(" └──"+strings.Repeat("─", fill)+"╯")
		}
		if avail := w - 10; avail >= 6 {
			s := btTrunc(subtitle, avail)
			return stBorder.Render("╰─┘ ") + stMuted.Render(s) +
				stBorder.Render(" └──"+strings.Repeat("─", w-9-btWidth(s))+"╯")
		}
	}
	return stBorder.Render("╰" + strings.Repeat("─", w-2) + "╯")
}

// btPanelRule draws a labelled rule across the panel: ├── LABEL ──┤.
func btPanelRule(label string, w int) string {
	if w < 8 || label == "" {
		return stBorder.Render(btCorners("├", "┤", w))
	}
	label = btTrunc(label, w-8)
	fill := w - 6 - btWidth(label)
	return stBorder.Render("├── ") + stKey.Render(label) +
		stBorder.Render(" "+strings.Repeat("─", fill)+"┤")
}

// btCorners is the degenerate border for a box too narrow for anything else.
func btCorners(left, right string, w int) string {
	switch {
	case w <= 0:
		return ""
	case w == 1:
		return left
	default:
		return left + strings.Repeat("─", w-2) + right
	}
}

// btBlank is an empty block of the given size, for a layout slot with
// nothing in it.
func btBlank(w, h int) []string {
	out := make([]string, 0, h)
	for i := 0; i < h; i++ {
		out = append(out, strings.Repeat(" ", max(w, 0)))
	}
	return out
}

// btHJoin places blocks side by side with gap spaces between them, padding
// short blocks so every result row has the same width.
func btHJoin(gap int, blocks ...[]string) []string {
	height := 0
	widths := make([]int, len(blocks))
	for i, b := range blocks {
		if len(b) > height {
			height = len(b)
		}
		for _, line := range b {
			if w := btWidth(line); w > widths[i] {
				widths[i] = w
			}
		}
	}
	sep := strings.Repeat(" ", max(gap, 0))
	out := make([]string, 0, height)
	for row := 0; row < height; row++ {
		var sb strings.Builder
		for i, b := range blocks {
			if i > 0 {
				sb.WriteString(sep)
			}
			line := ""
			if row < len(b) {
				line = b[row]
			}
			sb.WriteString(btFit(line, widths[i]))
		}
		out = append(out, sb.String())
	}
	return out
}

// btVStack stacks blocks top to bottom.
func btVStack(blocks ...[]string) []string {
	out := []string{}
	for _, b := range blocks {
		out = append(out, b...)
	}
	return out
}
