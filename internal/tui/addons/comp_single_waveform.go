package addons

// Single-Channel Braille Waveform Component.
//
// Implements btop's network traffic monitor behavior:
// 1. Streaming Ring Buffer: Stores recent throughput samples sized to 2 * width.
// 2. Dual-Counter Range Optimizer: Exact btop auto-scaler (1.3x upscale headroom,
//    3.0x downscale decay margin, and wide 10%–100% deadband).
// 3. Visible-Peak Scale Anchoring: Downscale adjustments evaluate the active visible
//    waveform window so the scale ceiling never collapses while high-traffic wave crests
//    are still traveling across the screen. Downscaling only begins after the wave finishes
//    scrolling off the visible screen.
// 4. Horizon Braille Glyph Rendering: Maps values into Braille dot columns with
//    trickle detection (any positive rate > 0 lights at least 1 dot on the bottom row).
// 5. Adaptive Sparkline: Bracketed 1-row sparkline widget with dynamic color intensity.
//
// Implements SingleStreamVisualizer so any telemetry widget (such as Tailscale Mesh
// in sec_ts_mesh.go or general network/CPU monitors) can plug it in easily.

import (
	"math"
	"strings"
	"sync"
	"time"

	"charm.land/lipgloss/v2"

	"cloudvault/internal/tui"
)

// SingleStreamVisualizer defines a standard interface for single-channel telemetry visualizers.
type SingleStreamVisualizer interface {
	Push(rate float64)
	Render(innerW, innerH int) []string
	RenderSparkline(cells int) string
	RenderSparklineWidget(innerW int) (spark, label string)
	HeaderTag() string
	Latest() float64
	Scale() float64
	Reset()
}

// SingleWaveformOpts configures a SingleWaveform component.
type SingleWaveformOpts struct {
	Label        string         // e.g. "Traffic"
	SubLabel     string         // e.g. "WireGuard Mesh"
	Capacity     int            // Rolling window capacity (defaults to 240)
	MinScale     float64        // Optional peak scale floor (defaults to tui.NetMinScaleFloor)
	Headroom     float64        // Headroom multiplier (defaults to 1.30, matching btop)
	DownRatio    float64        // Downscale threshold ratio (defaults to 0.10, matching btop)
	DownLimit    int            // Consecutive low cycles before downscaling (defaults to 5, matching btop)
	Style        lipgloss.Style // Custom waveform style (used when UseGradient is false)
	BracketStyle lipgloss.Style // Style for sparkline brackets [ ] (defaults to tui.StBorder)
	UseGradient  bool           // Whether to render with dashboard thermal gradient (defaults to true)
}

// SingleWaveform is a self-contained single-channel Braille waveform component.
type SingleWaveform struct {
	mu             sync.RWMutex
	opts           SingleWaveformOpts
	history        []float64
	visibleSamples int
	scaler         *tui.WaveScaler
}

// NewSingleWaveform creates a new single-channel Braille visualizer.
func NewSingleWaveform(opts SingleWaveformOpts) *SingleWaveform {
	if opts.Capacity <= 0 {
		opts.Capacity = 240
	}
	if opts.Headroom <= 1.0 {
		opts.Headroom = 1.30
	}
	if opts.DownRatio <= 0 || opts.DownRatio >= 1.0 {
		opts.DownRatio = 0.10
	}
	if opts.DownLimit <= 0 {
		opts.DownLimit = 5
	}
	if opts.Label == "" {
		opts.Label = "Traffic"
	}
	// By default, use gradient rendering unless explicitly configured with a custom solid style
	if !opts.UseGradient && !isColorSet(opts.Style.GetForeground()) {
		opts.UseGradient = true
	}

	scaler := tui.NewWaveScaler(tui.WaveScalerOpts{
		MinScale:  opts.MinScale,
		Headroom:  opts.Headroom,
		DownRatio: opts.DownRatio,
		DownLimit: opts.DownLimit,
	})

	return &SingleWaveform{
		opts:           opts,
		history:        make([]float64, 0, opts.Capacity),
		visibleSamples: opts.Capacity,
		scaler:         scaler,
	}
}

// bracketStyle resolves the sparkline bracket style, dynamically tracking the active theme if not overridden.
func (w *SingleWaveform) bracketStyle() lipgloss.Style {
	if isColorSet(w.opts.BracketStyle.GetForeground()) {
		return w.opts.BracketStyle
	}
	return tui.StBorder
}

// solidStyle resolves the fallback solid waveform style, dynamically tracking the active theme if not overridden.
func (w *SingleWaveform) solidStyle() lipgloss.Style {
	if isColorSet(w.opts.Style.GetForeground()) {
		return w.opts.Style
	}
	return tui.StCyan
}

// computeScaleLocked calculates the peak throughput across active visible samples and updates the scaler.
func (w *SingleWaveform) computeScaleLocked(now time.Time) float64 {
	vis := w.visibleSamples
	if vis <= 0 || vis > len(w.history) {
		vis = len(w.history)
	}

	peak := 0.0
	if vis > 0 {
		start := len(w.history) - vis
		if start < 0 {
			start = 0
		}
		for _, v := range w.history[start:] {
			if !math.IsNaN(v) && v > peak {
				peak = v
			}
		}
	}

	return w.scaler.Update(peak, now)
}

// Push appends a new scalar rate sample to the rolling ring buffer and updates the scaler.
func (w *SingleWaveform) Push(rate float64) {
	w.mu.Lock()
	defer w.mu.Unlock()

	cap := w.opts.Capacity
	if len(w.history) >= cap {
		copy(w.history, w.history[1:])
		w.history[len(w.history)-1] = rate
	} else {
		w.history = append(w.history, rate)
	}

	w.computeScaleLocked(time.Now())
}

// Render draws the single-channel Braille waveform in innerW x innerH cells.
func (w *SingleWaveform) Render(innerW, innerH int) []string {
	if innerW <= 0 || innerH <= 0 {
		return nil
	}

	w.mu.Lock()
	w.visibleSamples = 2 * innerW
	scale := w.computeScaleLocked(time.Now())
	samples := tui.SampleHistory(w.history, 2*innerW)
	useGrad := w.opts.UseGradient
	w.mu.Unlock()

	// Multi-row or single-row thermal gradient rendering
	if useGrad {
		return tui.Braille(samples, scale, innerW, innerH)
	}

	// Single row solid color fallback
	if innerH == 1 {
		spark := tui.Braille(samples, scale, innerW, 1)
		if len(spark) == 0 {
			return nil
		}
		return []string{w.solidStyle().Render(spark[0])}
	}

	// Multi-row solid color rendering
	dots := make([]int, len(samples))
	for i, v := range samples {
		dots[i] = tui.TotalWaveDots(v, scale, innerH*4)
	}

	rows := make([]string, 0, innerH)
	for row := 0; row < innerH; row++ {
		dotsBelow := (innerH - 1 - row) * 4
		var sb strings.Builder
		for col := 0; col < innerW; col++ {
			l := tui.ClampDots(dots[2*col] - dotsBelow)
			r := tui.ClampDots(dots[2*col+1] - dotsBelow)
			sb.WriteRune(tui.BrailleCell(l, r))
		}
		rows = append(rows, w.solidStyle().Render(sb.String()))
	}
	return rows
}

// RenderSparkline draws a 1-row bracketed sparkline widget ("[⡀⣀⠤⠒⠂]") for the given cell count.
func (w *SingleWaveform) RenderSparkline(cells int) string {
	if cells <= 0 {
		return ""
	}

	w.mu.Lock()
	if w.visibleSamples == 0 || w.visibleSamples == w.opts.Capacity {
		w.visibleSamples = 2 * cells
	}
	scale := w.computeScaleLocked(time.Now())
	samples := tui.SampleHistory(w.history, 2*cells)
	bracketSt := w.bracketStyle()
	w.mu.Unlock()

	spark := tui.Braille(samples, scale, cells, 1)
	if len(spark) == 0 {
		return ""
	}
	return bracketSt.Render("[") + spark[0] + bracketSt.Render("]")
}

// RenderSparklineWidget computes cell widths from innerW, renders the bracketed sparkline
// from streaming history, and returns both the sparkline widget and formatted scale tag.
func (w *SingleWaveform) RenderSparklineWidget(innerW int) (spark, label string) {
	sym := "≤"
	if tui.IsTTY() {
		sym = "<"
	}
	tag := sym + tui.RateShort(w.Scale())
	approxTagW := len([]rune(tag))
	cells := max(innerW-tui.LabelW-approxTagW-4, 4)
	spark = w.RenderSparkline(cells)
	return spark, tui.StMuted.Render(tag)
}

// HeaderTag generates the formatted scale and description string.
func (w *SingleWaveform) HeaderTag() string {
	w.mu.Lock()
	scale := w.computeScaleLocked(time.Now())
	subLabel := w.opts.SubLabel
	w.mu.Unlock()

	sym := "≤"
	if tui.IsTTY() {
		sym = "<"
	}
	tag := sym + tui.RateShort(scale)
	if subLabel != "" {
		tag += " (" + subLabel + ")"
	}
	return tui.StMuted.Render(tag)
}

// Reset clears historical samples and resets the scaler.
func (w *SingleWaveform) Reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.history = w.history[:0]
	w.scaler.Reset()
}

// Latest returns the most recent sample in the waveform buffer.
func (w *SingleWaveform) Latest() float64 {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if len(w.history) == 0 {
		return 0
	}
	return w.history[len(w.history)-1]
}

// Scale returns the active scale ceiling.
func (w *SingleWaveform) Scale() float64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.computeScaleLocked(time.Now())
}
