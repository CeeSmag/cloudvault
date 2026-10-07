package main

// Live graphs: a fixed time window resampled to the graph width, a stable
// 1/2/5×10ⁿ scale, and braille rendering (2 samples per cell, 4 dots high).

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// graphWindow is the history every traffic graph shows, at every width.
const graphWindow = 120 * time.Second

// resampleWindow maps samples onto n evenly spaced buckets covering
// (end-window, end]. When compressing (several samples per bucket) a bucket
// takes its maximum so short bursts stay visible; when stretching (empty
// buckets between samples) the value is linearly interpolated. Buckets
// before the first sample are NaN (no history yet).
func resampleWindow(samples []tsSample, end time.Time, window time.Duration, n int) []float64 {
	out := make([]float64, max(n, 0))
	if n <= 0 {
		return out
	}
	start := end.Add(-window)
	step := window / time.Duration(n)
	j := 0
	for i := range out {
		bStart := start.Add(step * time.Duration(i))
		bEnd := bStart.Add(step)
		peak, found := 0.0, false
		for j < len(samples) && !samples[j].T.After(bEnd) {
			if samples[j].T.After(bStart) {
				peak = math.Max(peak, samples[j].V)
				found = true
			}
			j++
		}
		if found {
			out[i] = peak
			continue
		}
		out[i] = interpolateAt(samples, bStart.Add(step/2))
	}
	return out
}

// interpolateAt linearly interpolates the series at t. Before the first
// sample it returns NaN; after the last one it holds the last value for a
// couple of seconds (the next sample is simply not due yet).
func interpolateAt(samples []tsSample, t time.Time) float64 {
	if len(samples) == 0 || t.Before(samples[0].T) {
		return math.NaN()
	}
	for k := 1; k < len(samples); k++ {
		a, b := samples[k-1], samples[k]
		if !t.After(b.T) {
			span := b.T.Sub(a.T).Seconds()
			if span <= 0 {
				return b.V
			}
			f := t.Sub(a.T).Seconds() / span
			return a.V + (b.V-a.V)*f
		}
	}
	last := samples[len(samples)-1]
	if t.Sub(last.T) <= 3*time.Second {
		return last.V
	}
	return math.NaN()
}

// niceCeil rounds v up to 1, 2 or 5 × 10ⁿ so the scale only changes when the
// window's peak crosses one of those steps.
func niceCeil(v float64) float64 {
	if v <= 0 || math.IsNaN(v) {
		return 1
	}
	exp := math.Floor(math.Log10(v))
	base := math.Pow(10, exp)
	for _, m := range []float64{1, 2, 5, 10} {
		if c := m * base; c >= v*(1-1e-9) {
			return c
		}
	}
	return 10 * base
}

// formatRateShort formats bytes/s compactly with decimal units: "50M/s".
func formatRateShort(v float64) string {
	units := []string{"B", "K", "M", "G", "T"}
	i := 0
	for v >= 1000 && i < len(units)-1 {
		v /= 1000
		i++
	}
	return fmt.Sprintf("%s%s/s", trimFloat(v), units[i])
}

func trimFloat(v float64) string {
	if v == math.Trunc(v) {
		return fmt.Sprintf("%.0f", v)
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.1f", v), "0"), ".")
}

// graphScale returns the nice scale for a window of values (min 1K/s so an
// idle link doesn't amplify noise to full height).
func graphScale(vals []float64) float64 {
	peak := 0.0
	for _, v := range vals {
		if !math.IsNaN(v) {
			peak = math.Max(peak, v)
		}
	}
	return niceCeil(math.Max(peak, 1000))
}

// dotHeight converts v into a dot count of 0..maxDots against scale. Any
// non-zero value shows at least one dot.
func dotHeight(v, scale float64, maxDots int) int {
	if math.IsNaN(v) || v <= 0 || scale <= 0 {
		return 0
	}
	d := int(math.Round(v / scale * float64(maxDots)))
	return min(max(d, 1), maxDots)
}

// brailleGraph renders vals (2 per cell, oldest first; NaN = no data) into h
// rows of exactly w cells. Multi-row graphs are coloured by height (cool at
// the bottom, hot at the top); a single row is coloured by each cell's value.
func brailleGraph(vals []float64, scale float64, w, h int) []string {
	if w <= 0 || h <= 0 {
		return BlankBlock(w, h)
	}
	n := 2 * w
	if len(vals) > n {
		vals = vals[len(vals)-n:]
	}
	padded := make([]float64, n)
	for i := range padded {
		padded[i] = math.NaN()
	}
	copy(padded[n-len(vals):], vals)

	maxDots := 4 * h
	dots := make([]int, n)
	for i, v := range padded {
		dots[i] = dotHeight(v, scale, maxDots)
	}
	rows := make([]string, h)
	for r := 0; r < h; r++ {
		level := h - 1 - r // 0 = bottom row
		var b strings.Builder
		if h > 1 {
			b.WriteString(gradientColor(float64(level+1) / float64(h)))
		}
		for c := 0; c < w; c++ {
			l := min(max(dots[2*c]-4*level, 0), 4)
			rr := min(max(dots[2*c+1]-4*level, 0), 4)
			if h == 1 {
				peak := math.Max(nanZero(padded[2*c]), nanZero(padded[2*c+1]))
				b.WriteString(gradientColor(peak / scale))
			}
			b.WriteString(btopBrailleUp[l*5+rr])
		}
		b.WriteString(ansiReset)
		rows[r] = b.String()
	}
	return rows
}

func nanZero(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return v
}

// renderBrailleSparkline renders already-normalised values (0..1) as a
// one-row braille sparkline of exactly width cells.
func renderBrailleSparkline(history []float64, width int) string {
	return brailleGraph(history, 1, width, 1)[0]
}

// graphRows is how many graph rows a panel of width w gets: about w/12
// (2–10), limited to the `spare` rows the layout can give. Below 2 rows the
// traffic stays an inline sparkline.
func graphRows(w, spare int) int {
	want := min(max(w/12, 2), 10)
	if spare < 2 {
		return 0
	}
	return min(want, spare)
}

// trafficView is the resampled traffic window ready to render.
type trafficView struct {
	vals  []float64
	scale float64
}

func (a *dashApp) traffic(cells int) trafficView {
	vals := resampleWindow(a.data.NetSamples(), a.now(), graphWindow, 2*cells)
	return trafficView{vals: vals, scale: graphScale(vals)}
}

// trafficLabel is "≤50M/s · 120s".
func (t trafficView) label() string {
	return fmt.Sprintf("%s≤%s · %ds%s", colWhite, formatRateShort(t.scale), int(graphWindow.Seconds()), ansiReset)
}

// inlineTraffic renders the Traffic row value with a one-row sparkline that
// fills the available inner width.
func (a *dashApp) inlineTraffic(inner int) string {
	suffix := fmt.Sprintf(" %s(WireGuard Mesh)%s", colMuted, ansiReset)
	labelW := 9 + 2 + 1 + TextWidth("≤500K/s · 120s") // "Traffic  " + [] + space + label
	cells := inner - labelW - TextWidth(suffix)
	if cells < 8 {
		suffix = ""
		cells = inner - labelW
	}
	cells = max(cells, 4)
	t := a.traffic(cells)
	return fmt.Sprintf("[%s] %s%s", brailleGraph(t.vals, t.scale, cells, 1)[0], t.label(), suffix)
}
