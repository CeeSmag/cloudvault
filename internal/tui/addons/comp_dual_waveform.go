package addons

// Dual-Channel Mirrored Braille Waveform Component.
//
// Encapsulates a bi-directional streaming telemetry visualizer:
// - Top channel rises upwards from the center baseline (e.g. Disk Read or Network RX).
// - Center baseline divider shows directional labels, scale indicator, and axis rule.
// - Bottom channel drops downwards from the baseline (e.g. Disk Write or Network TX).
//
// Implements DualStreamVisualizer so any telemetry widget can easily plug it in
// or swap between different visualization components.

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"charm.land/lipgloss/v2"

	"cloudvault/internal/tui"
)

// DualStreamVisualizer defines a standard interface for dual-channel telemetry visualizers
// (e.g. Read/Write for Disk I/O, RX/TX for Network Traffic).
type DualStreamVisualizer interface {
	Push(top, bottom float64)
	Render(innerW, innerH int) []string
	Reset()
	Latest() (top, bottom float64)
	Scale() float64
}

// DualWaveformOpts configures a DualWaveform component.
type DualWaveformOpts struct {
	TopLabel    string         // Label for top stream (e.g. "Read" or "RX")
	BottomLabel string         // Label for bottom stream (e.g. "Write" or "TX")
	Capacity    int            // Rolling window sample capacity (defaults to 120)
	MinScale    float64        // Minimum peak scale floor in bytes/sec (defaults to 1MB/s)
	Headroom    float64        // Headroom multiplier (defaults to 1.25)
	TopStyle    lipgloss.Style // Style for top waveform (defaults to tui.StGreen)
	BottomStyle lipgloss.Style // Style for bottom waveform (defaults to tui.StCyan)
	AxisStyle   lipgloss.Style // Style for baseline divider (defaults to tui.StBorder)
}

// DualWaveform is a self-contained, mirrored dual-channel Braille waveform component.
type DualWaveform struct {
	mu            sync.RWMutex
	opts          DualWaveformOpts
	topHistory    []float64
	bottomHistory []float64
	scaler        *WaveScaler
}

// NewDualWaveform creates a new mirrored dual-stream Braille visualizer.
func NewDualWaveform(opts DualWaveformOpts) *DualWaveform {
	if opts.Capacity <= 0 {
		opts.Capacity = 120
	}
	if opts.MinScale <= 0 {
		opts.MinScale = 1024 * 1024 // 1 MB/s
	}
	if opts.Headroom <= 1.0 {
		opts.Headroom = 1.25
	}
	if opts.TopLabel == "" {
		opts.TopLabel = "Read"
	}
	if opts.BottomLabel == "" {
		opts.BottomLabel = "Write"
	}
	if opts.TopStyle.GetForeground() == nil {
		opts.TopStyle = tui.StGreen
	}
	if opts.BottomStyle.GetForeground() == nil {
		opts.BottomStyle = tui.StCyan
	}
	if opts.AxisStyle.GetForeground() == nil {
		opts.AxisStyle = tui.StBorder
	}
	scaler := NewWaveScaler(WaveScalerOpts{
		MinScale: opts.MinScale,
		Headroom: opts.Headroom,
	})
	return &DualWaveform{
		opts:          opts,
		topHistory:    make([]float64, 0, opts.Capacity),
		bottomHistory: make([]float64, 0, opts.Capacity),
		scaler:        scaler,
	}
}

// Push appends a new sample pair to the rolling history ring buffer.
func (w *DualWaveform) Push(top, bottom float64) {
	w.mu.Lock()
	defer w.mu.Unlock()

	cap := w.opts.Capacity
	if len(w.topHistory) >= cap {
		copy(w.topHistory, w.topHistory[1:])
		w.topHistory[len(w.topHistory)-1] = top
	} else {
		w.topHistory = append(w.topHistory, top)
	}

	if len(w.bottomHistory) >= cap {
		copy(w.bottomHistory, w.bottomHistory[1:])
		w.bottomHistory[len(w.bottomHistory)-1] = bottom
	} else {
		w.bottomHistory = append(w.bottomHistory, bottom)
	}
}

// Reset clears the rolling history buffers and resets the scaler.
func (w *DualWaveform) Reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.topHistory = w.topHistory[:0]
	w.bottomHistory = w.bottomHistory[:0]
	w.scaler.Reset()
}

// Latest returns the most recent sample pair pushed into the waveform.
func (w *DualWaveform) Latest() (top, bottom float64) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if len(w.topHistory) > 0 {
		top = w.topHistory[len(w.topHistory)-1]
	}
	if len(w.bottomHistory) > 0 {
		bottom = w.bottomHistory[len(w.bottomHistory)-1]
	}
	return top, bottom
}

// Scale computes the active scale ceiling across both streams.
func (w *DualWaveform) Scale() float64 {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.computeScale()
}

func (w *DualWaveform) computeScale() float64 {
	peak := 0.0
	for _, v := range w.topHistory {
		if !math.IsNaN(v) && v > peak {
			peak = v
		}
	}
	for _, v := range w.bottomHistory {
		if !math.IsNaN(v) && v > peak {
			peak = v
		}
	}
	return w.scaler.Update(peak, time.Now())
}

// sampleHistory extracts and right-aligns the newest 2*w samples, padding the left with 0.
func sampleHistory(hist []float64, count int) []float64 {
	out := make([]float64, count)
	if len(hist) == 0 || count <= 0 {
		return out
	}
	if len(hist) >= count {
		copy(out, hist[len(hist)-count:])
	} else {
		copy(out[count-len(hist):], hist)
	}
	return out
}

// totalDots maps a value v onto totalAvailableDots (1 dot minimum for non-zero values).
func totalWaveDots(v, scale float64, totalAvailableDots int) int {
	if math.IsNaN(v) || v <= 0 || scale <= 0 || totalAvailableDots <= 0 {
		return 0
	}
	frac := math.Min(1, v/scale)
	d := int(frac*float64(totalAvailableDots) + 0.5)
	if d < 1 && v > 0 {
		d = 1
	}
	return min(d, totalAvailableDots)
}

func clampDots(n int) int {
	if n < 0 {
		return 0
	}
	if n > 4 {
		return 4
	}
	return n
}

// brailleDownCell returns the braille rune for a pair of columns filled from top downwards:
// left gets l dots (0..4), right gets r dots (0..4).
func brailleDownCell(l, r int) rune {
	leftBits := [4]rune{0x01, 0x02, 0x04, 0x40}  // rows 0..3 (top to bottom)
	rightBits := [4]rune{0x08, 0x10, 0x20, 0x80} // rows 0..3 (top to bottom)

	cl := clampDots(l)
	cr := clampDots(r)
	if cl == 0 && cr == 0 {
		return ' '
	}
	var mask rune
	for i := 0; i < cl; i++ {
		mask |= leftBits[i]
	}
	for i := 0; i < cr; i++ {
		mask |= rightBits[i]
	}
	return 0x2800 + mask
}

// buildDivider constructs a centered baseline divider row of exact visual width w.
func buildDivider(w int, topLabel, bottomLabel string, scale float64, topSt, bottomSt, axisSt lipgloss.Style) string {
	topTag := "▲ " + topLabel
	bottomTag := "▼ " + bottomLabel
	centerTag := fmt.Sprintf("[≤%s]", tui.RateShort(scale))

	topW := len([]rune(topTag))
	botW := len([]rune(bottomTag))
	cenW := len([]rune(centerTag))

	minNeeded := topW + botW + cenW + 6
	if w >= minNeeded {
		remaining := w - topW - botW - cenW - 4
		leftPad := remaining / 2
		rightPad := remaining - leftPad
		return topSt.Render(topTag) + " " +
			axisSt.Render(strings.Repeat("─", leftPad)) + " " +
			tui.StMuted.Render(centerTag) + " " +
			axisSt.Render(strings.Repeat("─", rightPad)) + " " +
			bottomSt.Render(bottomTag)
	}

	// Shorter fallback for medium widths
	shortNeeded := topW + botW + 4
	if w >= shortNeeded {
		remaining := w - topW - botW - 2
		leftPad := remaining / 2
		rightPad := remaining - leftPad
		return topSt.Render(topTag) + " " +
			axisSt.Render(strings.Repeat("─", leftPad+rightPad)) + " " +
			bottomSt.Render(bottomTag)
	}

	// Plain axis rule for narrow widths
	if w > 0 {
		return axisSt.Render(strings.Repeat("─", w))
	}
	return ""
}

// Render draws the mirrored dual-channel Braille waveform in innerW x innerH cells.
func (w *DualWaveform) Render(innerW, innerH int) []string {
	if innerW <= 0 || innerH <= 0 {
		return nil
	}

	w.mu.RLock()
	scale := w.computeScale()
	topSamples := sampleHistory(w.topHistory, 2*innerW)
	bottomSamples := sampleHistory(w.bottomHistory, 2*innerW)
	w.mu.RUnlock()

	// Single row fallback
	if innerH == 1 {
		return tui.Braille(topSamples, scale, innerW, 1)
	}

	// 2 rows: Top stream + Bottom stream without divider
	if innerH == 2 {
		topRow := w.renderTopChannel(topSamples, scale, innerW, 1)[0]
		bottomRow := w.renderBottomChannel(bottomSamples, scale, innerW, 1)[0]
		return []string{topRow, bottomRow}
	}

	// 3+ rows: Top channel + Center divider + Bottom channel
	usable := innerH - 1
	topH := usable / 2
	bottomH := usable - topH

	topRows := w.renderTopChannel(topSamples, scale, innerW, topH)
	divider := buildDivider(innerW, w.opts.TopLabel, w.opts.BottomLabel, scale, w.opts.TopStyle, w.opts.BottomStyle, w.opts.AxisStyle)
	bottomRows := w.renderBottomChannel(bottomSamples, scale, innerW, bottomH)

	out := make([]string, 0, innerH)
	out = append(out, topRows...)
	out = append(out, divider)
	out = append(out, bottomRows...)
	return out
}

// renderTopChannel renders the upward-growing braille rows.
func (w *DualWaveform) renderTopChannel(samples []float64, scale float64, width, height int) []string {
	dots := make([]int, len(samples))
	for i, v := range samples {
		dots[i] = totalWaveDots(v, scale, height*4)
	}

	rows := make([]string, 0, height)
	for row := 0; row < height; row++ {
		dotsBelow := (height - 1 - row) * 4
		var sb strings.Builder
		for col := 0; col < width; col++ {
			l := clampDots(dots[2*col] - dotsBelow)
			r := clampDots(dots[2*col+1] - dotsBelow)
			sb.WriteRune(tui.BrailleCell(l, r))
		}
		rows = append(rows, w.opts.TopStyle.Render(sb.String()))
	}
	return rows
}

// renderBottomChannel renders the downward-growing braille rows.
func (w *DualWaveform) renderBottomChannel(samples []float64, scale float64, width, height int) []string {
	dots := make([]int, len(samples))
	for i, v := range samples {
		dots[i] = totalWaveDots(v, scale, height*4)
	}

	rows := make([]string, 0, height)
	for row := 0; row < height; row++ {
		dotsAbove := row * 4
		var sb strings.Builder
		for col := 0; col < width; col++ {
			l := clampDots(dots[2*col] - dotsAbove)
			r := clampDots(dots[2*col+1] - dotsAbove)
			sb.WriteRune(brailleDownCell(l, r))
		}
		rows = append(rows, w.opts.BottomStyle.Render(sb.String()))
	}
	return rows
}
