package main

// The frame engine, ported from VaultDrive's pkg/tui/canvas.go: one frame of
// exactly W×H cells. Every row is written with an absolute cursor position in
// a single synchronized update, so the terminal never scrolls and nothing from
// a previous frame (or window size) survives. Pop-ups are overlays drawn on top
// of the live view.

import (
	"strconv"
	"strings"
)

const ansiReverse = "\033[7m"

// Canvas is one full-screen frame of exactly W×H cells.
type Canvas struct {
	W, H     int
	lines    []string
	overlays []canvasOverlay
}

type canvasOverlay struct {
	x, y  int
	lines []string
}

// NewCanvas allocates a blank frame.
func NewCanvas(w, h int) *Canvas {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return &Canvas{W: w, H: h, lines: make([]string, h)}
}

// Put writes s on row y (fitted to the canvas width when rendered).
func (c *Canvas) Put(y int, s string) {
	if y < 0 || y >= c.H {
		return
	}
	c.lines[y] = s
}

// PutBlock writes consecutive rows starting at y and returns the next free row.
func (c *Canvas) PutBlock(y int, block []string) int {
	for i, line := range block {
		c.Put(y+i, line)
	}
	return y + len(block)
}

// Overlay draws block on top of the frame with its top-left corner at (x, y).
func (c *Canvas) Overlay(x, y int, block []string) {
	c.overlays = append(c.overlays, canvasOverlay{x: x, y: y, lines: block})
}

// OverlayCentered centres block on the canvas. A block taller than the canvas
// is shortened (keeping its first and last rows) so a pop-up never runs off
// the screen.
func (c *Canvas) OverlayCentered(block []string) {
	if len(block) == 0 {
		return
	}
	block = clipBlockHeight(block, c.H)
	w := TextWidth(block[0])
	x := max((c.W-w)/2, 0)
	y := max((c.H-len(block))/2, 0)
	c.Overlay(x, y, block)
}

// clipBlockHeight keeps the top rows and the last two (keys and border) of a
// block taller than h.
func clipBlockHeight(block []string, h int) []string {
	if len(block) <= h || h < 3 {
		if len(block) > h {
			return block[:h]
		}
		return block
	}
	out := append([]string(nil), block[:h-2]...)
	return append(out, block[len(block)-2:]...)
}

// Lines returns the fitted base rows (used by tests and snapshots).
func (c *Canvas) Lines() []string {
	out := make([]string, c.H)
	for i, l := range c.lines {
		out[i] = FitWidth(l, c.W)
	}
	return out
}

// Composite returns the rows with the overlays merged in, as the terminal
// shows them.
func (c *Canvas) Composite() []string {
	out := c.Lines()
	for _, o := range c.overlays {
		for j, l := range o.lines {
			row := o.y + j
			if row < 0 || row >= c.H || o.x >= c.W {
				continue
			}
			w := min(TextWidth(l), c.W-o.x)
			out[row] = sliceCols(out[row], 0, o.x) + ansiReset + FitWidth(l, w) + sliceCols(out[row], o.x+w, c.W) + ansiReset
		}
	}
	return out
}

// String renders the frame as one synchronized terminal update.
func (c *Canvas) String() string {
	var sb strings.Builder
	sb.Grow(c.W * c.H * 4)
	sb.WriteString(seqSyncBegin)
	for i, l := range c.lines {
		sb.WriteString("\033[")
		sb.WriteString(strconv.Itoa(i + 1))
		sb.WriteString(";1H")
		sb.WriteString(ansiReset)
		sb.WriteString(FitWidth(l, c.W))
		sb.WriteString(ansiReset)
	}
	for _, o := range c.overlays {
		for j, l := range o.lines {
			row := o.y + j
			if row < 0 || row >= c.H {
				continue
			}
			maxW := c.W - o.x
			if maxW <= 0 {
				continue
			}
			sb.WriteString("\033[")
			sb.WriteString(strconv.Itoa(row + 1))
			sb.WriteString(";")
			sb.WriteString(strconv.Itoa(o.x + 1))
			sb.WriteString("H")
			if TextWidth(l) > maxW {
				l = FitWidth(l, maxW)
			}
			sb.WriteString(l)
			sb.WriteString(ansiReset)
		}
	}
	sb.WriteString(seqSyncEnd)
	return sb.String()
}
