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
	"image/color"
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
	MinScale    float64        // Optional peak scale floor in bytes/sec (defaults to tui.DiskMinScaleFloor)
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
	scaler        *tui.WaveScaler
}

// NewDualWaveform creates a new mirrored dual-stream Braille visualizer.
func NewDualWaveform(opts DualWaveformOpts) *DualWaveform {
	if opts.Capacity <= 0 {
		opts.Capacity = 120
	}
	if opts.MinScale <= 0 {
		opts.MinScale = tui.DiskMinScaleFloor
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
	scaler := tui.NewWaveScaler(tui.WaveScalerOpts{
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

// isColorSet reports whether a color has been explicitly configured (not nil or NoColor).
func isColorSet(c color.Color) bool {
	return c != nil && c != (lipgloss.NoColor{})
}

// topStyle resolves the top channel style, dynamically tracking the active theme if not overridden.
func (w *DualWaveform) topStyle() lipgloss.Style {
	if isColorSet(w.opts.TopStyle.GetForeground()) {
		return w.opts.TopStyle
	}
	return tui.StGreen
}

// bottomStyle resolves the bottom channel style, dynamically tracking the active theme if not overridden.
func (w *DualWaveform) bottomStyle() lipgloss.Style {
	if isColorSet(w.opts.BottomStyle.GetForeground()) {
		return w.opts.BottomStyle
	}
	return tui.StCyan
}

// axisStyle resolves the center axis divider style, dynamically tracking the active theme if not overridden.
func (w *DualWaveform) axisStyle() lipgloss.Style {
	if isColorSet(w.opts.AxisStyle.GetForeground()) {
		return w.opts.AxisStyle
	}
	return tui.StBorder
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

// buildDivider constructs a centered baseline divider row of exact visual width w.
func buildDivider(w int, topLabel, bottomLabel string, scale float64, topSt, bottomSt, axisSt lipgloss.Style) string {
	topTag := "▲ " + topLabel
	bottomTag := "▼ " + bottomLabel
	sym := "≤"
	if tui.IsTTY() {
		sym = "<"
	}
	centerTag := fmt.Sprintf("[%s%s]", sym, tui.RateShort(scale))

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
	topSamples := tui.SampleHistory(w.topHistory, 2*innerW)
	bottomSamples := tui.SampleHistory(w.bottomHistory, 2*innerW)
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
	divider := buildDivider(innerW, w.opts.TopLabel, w.opts.BottomLabel, scale, w.topStyle(), w.bottomStyle(), w.axisStyle())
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
		dots[i] = tui.TotalWaveDots(v, scale, height*4)
	}

	rows := make([]string, 0, height)
	for row := 0; row < height; row++ {
		dotsBelow := (height - 1 - row) * 4
		var sb strings.Builder
		for col := 0; col < width; col++ {
			l := tui.ClampDots(dots[2*col] - dotsBelow)
			r := tui.ClampDots(dots[2*col+1] - dotsBelow)
			sb.WriteRune(tui.BrailleCell(l, r))
		}
		rows = append(rows, w.topStyle().Render(sb.String()))
	}
	return rows
}

// renderBottomChannel renders the downward-growing braille rows.
func (w *DualWaveform) renderBottomChannel(samples []float64, scale float64, width, height int) []string {
	dots := make([]int, len(samples))
	for i, v := range samples {
		dots[i] = tui.TotalWaveDots(v, scale, height*4)
	}

	rows := make([]string, 0, height)
	for row := 0; row < height; row++ {
		dotsAbove := row * 4
		var sb strings.Builder
		for col := 0; col < width; col++ {
			l := tui.ClampDots(dots[2*col] - dotsAbove)
			r := tui.ClampDots(dots[2*col+1] - dotsAbove)
			sb.WriteRune(tui.BrailleDownCell(l, r))
		}
		rows = append(rows, w.bottomStyle().Render(sb.String()))
	}
	return rows
}
