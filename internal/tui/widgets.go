package tui

// Meters, graphs and the number formatting that goes with them.
//
// Two shapes carry every measurement on the dashboard: a bracketed block
// meter for anything that is a percentage of a whole (CPU, RAM, disk), and a
// braille graph for network traffic, which needs history rather than a level.
// Both colour themselves from the shared gradient, so a full meter and a
// spiking graph are the same red.

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// btGraphWindow is how much history a traffic graph shows, at every width:
// the graph gets denser on a narrow terminal instead of showing less time.
const btGraphWindow = 120 * time.Second

// btMinGraphScale floors the traffic scale at 1 kB/s so an idle link draws a
// flat line instead of amplifying a few stray bytes into a mountain range.
const btMinGraphScale = 1000.0

// btHoldFor is how long a graph keeps drawing the last known value when no
// sample arrives: one missed collector tick, no more.
const btHoldFor = 3 * time.Second

// btSpinnerFrames is the "live" spinner in the footer.
var btSpinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// btSpinner returns the spinner frame for tick n.
func btSpinner(n int) string {
	if len(btSpinnerFrames) == 0 {
		return ""
	}
	return btSpinnerFrames[((n%len(btSpinnerFrames))+len(btSpinnerFrames))%len(btSpinnerFrames)]
}

// btMeter draws a bracketed meter w cells wide inside the brackets, so the
// result is w+2 cells. Filled cells take their colour from their own position
// along the bar, which is what makes a meter redden as it fills.
func btMeter(pct float64, w int) string {
	if w <= 0 {
		return "[]"
	}
	if math.IsNaN(pct) {
		pct = 0
	}
	frac := pct / 100
	frac = math.Max(0, math.Min(1, frac))
	filled := int(frac*float64(w) + 0.5)
	var sb strings.Builder
	sb.WriteString(stBorder.Render("["))
	for i := 0; i < w; i++ {
		if i < filled {
			sb.WriteString(btGradient(float64(i) / float64(w)).Render("■"))
			continue
		}
		sb.WriteString(stTrack.Render("■"))
	}
	sb.WriteString(stBorder.Render("]"))
	return sb.String()
}

// btBrailleCell returns the braille rune for a pair of columns filled from
// the bottom: left gets l dots, right gets r dots, each 0..4. The rune is
// built from the braille dot bits rather than a lookup table, so the 25
// combinations cannot drift apart. An empty cell is a plain space, which
// every font draws the same.
func btBrailleCell(l, r int) rune {
	leftBits := [4]rune{0x01, 0x02, 0x04, 0x40}  // rows top..bottom, left column
	rightBits := [4]rune{0x08, 0x10, 0x20, 0x80} // rows top..bottom, right column
	clamp := func(n int) int {
		if n < 0 {
			return 0
		}
		if n > 4 {
			return 4
		}
		return n
	}
	if clamp(l) == 0 && clamp(r) == 0 {
		return ' '
	}
	var mask rune
	for i := 0; i < clamp(l); i++ {
		mask |= leftBits[3-i]
	}
	for i := 0; i < clamp(r); i++ {
		mask |= rightBits[3-i]
	}
	return 0x2800 + mask
}

// btDots is how many of a row's 4 dots a value fills, for the row at index
// row counting from the top of an h-row graph.
func btDots(total, row, h int) int {
	below := (h - 1 - row) * 4
	return total - below
}

// btTotalDots maps a value onto the dots available in an h-row graph. A
// non-zero value always lights at least one dot, so a trickle is visible.
func btTotalDots(v, scale float64, h int) int {
	if math.IsNaN(v) || v <= 0 || scale <= 0 || h <= 0 {
		return 0
	}
	frac := math.Min(1, v/scale)
	n := int(frac*float64(h*4) + 0.5)
	if n < 1 {
		n = 1
	}
	return n
}

// btBraille draws vals as an h-row braille graph w cells wide. It expects
// 2*w values (two samples per cell, chronologically ordered oldest to newest).
// Missing or NaN values draw as a gap. Time flows left-to-right, so the right
// edge is always the most recent moment.
//
// A multi-row graph is coloured per row, cool at the bottom and hot at the
// top, so height reads as intensity; a single-row sparkline takes the colour
// of each cell's own peak value.
func btBraille(vals []float64, scale float64, w, h int) []string {
	if w <= 0 || h <= 0 {
		return nil
	}
	n := 2 * w
	// When more samples than cells are passed, take the newest 2*w samples
	// so the right edge stays anchored at the present.
	if len(vals) > n {
		vals = vals[len(vals)-n:]
	}
	totals := make([]int, n)
	// Right-align: if fewer samples than n exist, pad the left with empty dots (0)
	offset := n - len(vals)
	for i, v := range vals {
		totals[offset+i] = btTotalDots(v, scale, h)
	}

	out := make([]string, 0, h)
	for row := 0; row < h; row++ {
		var sb strings.Builder
		rowStyle := btGradient(float64(h-row) / float64(h))
		for cell := 0; cell < w; cell++ {
			l := btDots(totals[2*cell], row, h)
			r := btDots(totals[2*cell+1], row, h)
			glyph := btBrailleCell(l, r)
			if glyph == ' ' {
				sb.WriteRune(' ')
				continue
			}
			if h == 1 {
				peak := math.Max(float64(max(l, 0)), float64(max(r, 0))) / 4
				sb.WriteString(btGradient(peak).Render(string(glyph)))
				continue
			}
			sb.WriteString(rowStyle.Render(string(glyph)))
		}
		out = append(out, sb.String())
	}
	return out
}

// btResample maps samples onto n evenly spaced buckets covering
// (end-window, end]. Several samples in one bucket collapse to their maximum,
// so a one-second burst survives being squeezed into a narrow graph. A bucket
// no sample fell into holds the last value for up to three seconds (one
// missed collector tick) and is NaN after that, so a stopped collector leaves
// a gap instead of a flat line - as does history that does not exist yet.
//
// Both the samples and the buckets are walked once, because this runs for
// every frame at every width.
func btResample(samples []tsSample, end time.Time, window time.Duration, n int) []float64 {
	out := make([]float64, max(n, 0))
	if n <= 0 {
		return out
	}
	start := end.Add(-window)
	step := window / time.Duration(n)
	next, last := 0, -1
	for i := range out {
		bucketEnd := start.Add(step * time.Duration(i+1))
		peak := math.NaN()
		for next < len(samples) && !samples[next].T.After(bucketEnd) {
			if math.IsNaN(peak) || samples[next].V > peak {
				peak = samples[next].V
			}
			last = next
			next++
		}
		switch {
		case !math.IsNaN(peak):
			out[i] = peak
		case last < 0 || bucketEnd.Sub(samples[last].T) > btHoldFor:
			out[i] = math.NaN()
		default:
			out[i] = samples[last].V
		}
	}
	return out
}

// btNiceCeil rounds up to the next 1, 2 or 5 times a power of ten, so a graph
// scale changes in recognisable steps instead of following every peak.
func btNiceCeil(v float64) float64 {
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	exp := math.Floor(math.Log10(v))
	pow := math.Pow(10, exp)
	switch m := v / pow; {
	case m <= 1:
		return pow
	case m <= 2:
		return 2 * pow
	case m <= 5:
		return 5 * pow
	default:
		return 10 * pow
	}
}

// btGraphScale is the top of the traffic graph: the window's peak rounded up
// to a nice number, never below btMinGraphScale.
func btGraphScale(vals []float64) float64 {
	peak := 0.0
	for _, v := range vals {
		if !math.IsNaN(v) && v > peak {
			peak = v
		}
	}
	if scale := btNiceCeil(peak); scale > btMinGraphScale {
		return scale
	}
	return btMinGraphScale
}

// btRate formats bytes per second for a status row: "1.2 MB/s".
func btRate(bps float64) string {
	if math.IsNaN(bps) || bps < 0 {
		bps = 0
	}
	units := []string{"B/s", "KB/s", "MB/s", "GB/s", "TB/s"}
	i := 0
	for bps >= 1000 && i < len(units)-1 {
		bps /= 1000
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f %s", bps, units[i])
	}
	return fmt.Sprintf("%.1f %s", bps, units[i])
}

// btRateShort formats a graph scale compactly: "≤5M/s".
func btRateShort(bps float64) string {
	if math.IsNaN(bps) || bps < 0 {
		bps = 0
	}
	units := []string{"", "K", "M", "G", "T"}
	i := 0
	for bps >= 1000 && i < len(units)-1 {
		bps /= 1000
		i++
	}
	if bps >= 10 || bps == math.Trunc(bps) {
		return fmt.Sprintf("%.0f%s/s", bps, units[i])
	}
	return fmt.Sprintf("%.1f%s/s", bps, units[i])
}

// btGraphRows is how many rows a traffic graph gets: roughly one row per 12
// columns, clamped to 2..10 and to the rows actually spare. Fewer than two
// rows is not a graph, so the caller falls back to an inline sparkline.
func btGraphRows(w, spare int) int {
	if spare < 2 {
		return 0
	}
	rows := w / 12
	if rows < 2 {
		rows = 2
	}
	if rows > 10 {
		rows = 10
	}
	if rows > spare {
		rows = spare
	}
	return rows
}

// btChoiceRows renders a numbered modal choice row ("❯ [n] Label [badge]")
// followed by an indented muted detail row, fitted to inner cells.
func btChoiceRows(num int, label, badge, detail string, inner int, selected bool) []string {
	mark := "  "
	if selected {
		mark = stKey.Render("❯") + " "
		if !strings.Contains(label, "\x1b") {
			label = stWhite.Render(label)
		}
	}
	line := mark + stKey.Render(fmt.Sprintf("[%d]", num)) + " " + label
	if badge != "" && btWidth(line)+1+btWidth(badge) <= inner {
		line += " " + badge
	}
	return []string{btTrunc(line, inner), stMuted.Render(btTrunc("      "+detail, inner))}
}

// btSliderBar draws an interactive discrete slider bar from minVal to maxVal
// within maxWidth cells.
func btSliderBar(val, minVal, maxVal, maxWidth int) string {
	steps := maxVal - minVal
	if steps <= 0 {
		return stBorder.Render("[") + stKey.Render("●") + stBorder.Render("]")
	}
	segW := 3
	minLabel := fmt.Sprintf("%d (min) ", minVal)
	maxLabel := fmt.Sprintf(" %d (max)", maxVal)
	overhead := btWidth(minLabel) + btWidth(maxLabel) + 3 // brackets + knob
	for segW > 1 && overhead+steps*segW > maxWidth {
		segW--
	}

	var track strings.Builder
	track.WriteString(stBorder.Render("["))
	for i := minVal; i <= maxVal; i++ {
		if i == val {
			track.WriteString(stKey.Render("●"))
		} else if i < val {
			track.WriteString(stGreen.Render("■"))
		} else {
			track.WriteString(stTrack.Render("─"))
		}
		if i < maxVal && segW > 1 {
			fill := strings.Repeat("─", segW-1)
			if i < val {
				track.WriteString(stGreen.Render(fill))
			} else {
				track.WriteString(stTrack.Render(fill))
			}
		}
	}
	track.WriteString(stBorder.Render("]"))

	full := stMuted.Render(minLabel) + track.String() + stMuted.Render(maxLabel)
	if btWidth(full) <= maxWidth {
		return full
	}
	if btWidth(track.String()) <= maxWidth {
		return track.String()
	}
	return btTrunc(track.String(), maxWidth)
}
