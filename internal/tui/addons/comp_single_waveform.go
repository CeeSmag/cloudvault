package addons

// Single-Channel Braille Waveform Component.
//
// Encapsulates a unidirectional streaming telemetry visualizer with btop-inspired
// range optimization (headroom multiplier, deadband hysteresis, and debounced downscaling).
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
	Push(val float64)
	LoadSamples(vals []float64)
	UpdateFromTimeSeries(samples []tui.Sample, now time.Time, window time.Duration, cells int)
	Render(innerW, innerH int) []string
	RenderSparkline(cells int) string
	RenderSparklineWidget(innerW int) (spark, label string)
	RenderSparklineRow(samples []tui.Sample, now time.Time, window time.Duration, innerW int) (spark, label string)
	HeaderTag() string
	Reset()
	Latest() float64
	Scale() float64
}

// SingleWaveformOpts configures a SingleWaveform component.
type SingleWaveformOpts struct {
	Label        string         // e.g. "Traffic"
	SubLabel     string         // e.g. "WireGuard Mesh"
	WindowDesc   string         // e.g. "120s" (defaults to "120s")
	Capacity     int            // Rolling window capacity (defaults to 120)
	MinScale     float64        // Minimum peak scale floor in bytes/sec (defaults to tui.NetMinScaleFloor = 100 KB/s)
	Headroom     float64        // Headroom multiplier (defaults to 1.25 for 25% margin)
	DownRatio    float64        // Downscale threshold ratio (defaults to 0.20 = 20% of scale)
	DownLimit    int            // Consecutive low cycles before downscaling (defaults to 5)
	Style        lipgloss.Style // Custom waveform style (used when UseGradient is false)
	BracketStyle lipgloss.Style // Style for sparkline brackets [ ] (defaults to tui.StBorder)
	UseGradient  bool           // Whether to render with dashboard thermal gradient (defaults to true)
}

// SingleWaveform is a self-contained single-channel Braille waveform component.
type SingleWaveform struct {
	mu      sync.RWMutex
	opts    SingleWaveformOpts
	history []float64
	scaler  *tui.WaveScaler
}

// NewSingleWaveform creates a new single-channel Braille visualizer.
func NewSingleWaveform(opts SingleWaveformOpts) *SingleWaveform {
	if opts.Capacity <= 0 {
		opts.Capacity = 120
	}
	if opts.Headroom <= 1.0 {
		opts.Headroom = 1.25
	}
	if opts.WindowDesc == "" {
		opts.WindowDesc = "120s"
	}
	if opts.Label == "" {
		opts.Label = "Traffic"
	}
	if opts.BracketStyle.GetForeground() == nil {
		opts.BracketStyle = tui.StBorder
	}
	// By default, use gradient rendering unless explicitly configured with a custom solid style
	if !opts.UseGradient && opts.Style.GetForeground() == nil {
		opts.UseGradient = true
	}

	scaler := tui.NewWaveScaler(tui.WaveScalerOpts{
		MinScale:  opts.MinScale,
		Headroom:  opts.Headroom,
		DownRatio: opts.DownRatio,
		DownLimit: opts.DownLimit,
	})

	return &SingleWaveform{
		opts:    opts,
		history: make([]float64, 0, opts.Capacity),
		scaler:  scaler,
	}
}

// Push appends a new scalar sample to the rolling ring buffer and updates the scale.
func (w *SingleWaveform) Push(val float64) {
	w.mu.Lock()
	defer w.mu.Unlock()

	cap := w.opts.Capacity
	if len(w.history) >= cap {
		copy(w.history, w.history[1:])
		w.history[len(w.history)-1] = val
	} else {
		w.history = append(w.history, val)
	}

	w.scaler.Update(val, time.Now())
}

// LoadSamples directly loads a slice of raw float samples and updates the scale.
func (w *SingleWaveform) LoadSamples(vals []float64) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.history = append(w.history[:0], vals...)
	peak := 0.0
	for _, v := range vals {
		if !math.IsNaN(v) && v > peak {
			peak = v
		}
	}
	w.scaler.Update(peak, time.Now())
}

// UpdateFromTimeSeries resamples timestamped samples over window into 2*cells buckets,
// updates the internal history, and runs the btop range optimization scaler.
func (w *SingleWaveform) UpdateFromTimeSeries(samples []tui.Sample, now time.Time, window time.Duration, cells int) {
	n := max(cells, 1) * 2
	vals := tui.Resample(samples, now, window, n)

	w.mu.Lock()
	defer w.mu.Unlock()

	w.history = append(w.history[:0], vals...)

	peak := 0.0
	for _, v := range vals {
		if !math.IsNaN(v) && v > peak {
			peak = v
		}
	}
	w.scaler.Update(peak, now)
}

// Render draws the single-channel Braille waveform in innerW x innerH cells.
func (w *SingleWaveform) Render(innerW, innerH int) []string {
	if innerW <= 0 || innerH <= 0 {
		return nil
	}

	w.mu.RLock()
	samples := tui.SampleHistory(w.history, 2*innerW)
	scale := w.scaler.Scale()
	useGrad := w.opts.UseGradient
	customStyle := w.opts.Style
	w.mu.RUnlock()

	// If using thermal gradient, use standard tui.Braille
	if useGrad {
		return tui.Braille(samples, scale, innerW, innerH)
	}

	// Single row solid color fallback
	if innerH == 1 {
		spark := tui.Braille(samples, scale, innerW, 1)
		if len(spark) == 0 {
			return nil
		}
		if customStyle.GetForeground() != nil {
			return []string{customStyle.Render(spark[0])}
		}
		return spark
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
		rows = append(rows, customStyle.Render(sb.String()))
	}
	return rows
}

// RenderSparkline draws a 1-row bracketed sparkline widget ("[⡀⣀⠤⠒⠂]") for the given cell count.
func (w *SingleWaveform) RenderSparkline(cells int) string {
	if cells <= 0 {
		return ""
	}

	w.mu.RLock()
	samples := tui.SampleHistory(w.history, 2*cells)
	scale := w.scaler.Scale()
	bracketSt := w.opts.BracketStyle
	w.mu.RUnlock()

	spark := tui.Braille(samples, scale, cells, 1)
	if len(spark) == 0 {
		return ""
	}
	return bracketSt.Render("[") + spark[0] + bracketSt.Render("]")
}

// RenderSparklineWidget computes cell widths from innerW, renders the bracketed sparkline
// from streaming history, and returns both the sparkline widget and formatted scale tag.
func (w *SingleWaveform) RenderSparklineWidget(innerW int) (spark, label string) {
	w.mu.RLock()
	scale := w.scaler.Scale()
	w.mu.RUnlock()

	tag := "≤" + tui.RateShort(scale)
	approxTagW := len([]rune(tag))
	cells := max(innerW-tui.LabelW-approxTagW-4, 4)
	spark = w.RenderSparkline(cells)
	return spark, tui.StMuted.Render(tag)
}

// RenderSparklineRow computes cell widths, resamples samples, updates the scale,
// and returns both the bracketed sparkline widget and formatted scale tag.
func (w *SingleWaveform) RenderSparklineRow(samples []tui.Sample, now time.Time, window time.Duration, innerW int) (spark, label string) {
	approxLabelW := 12
	cells := max(innerW-tui.LabelW-approxLabelW-4, 4)
	w.UpdateFromTimeSeries(samples, now, window, cells)

	scale := w.Scale()
	tag := "≤" + tui.RateShort(scale)
	if w.opts.WindowDesc != "" {
		tag += " · " + w.opts.WindowDesc
	}
	actualCells := max(innerW-tui.LabelW-tui.Width(tag)-4, 4)
	if actualCells != cells {
		cells = actualCells
		w.UpdateFromTimeSeries(samples, now, window, cells)
		scale = w.Scale()
		tag = "≤" + tui.RateShort(scale)
		if w.opts.WindowDesc != "" {
			tag += " · " + w.opts.WindowDesc
		}
	}

	spark = w.RenderSparkline(cells)
	return spark, tui.StMuted.Render(tag)
}

// HeaderTag generates the formatted scale and description string.
func (w *SingleWaveform) HeaderTag() string {
	w.mu.RLock()
	defer w.mu.RUnlock()

	tag := "≤" + tui.RateShort(w.scaler.Scale())
	if w.opts.WindowDesc != "" {
		tag += " · " + w.opts.WindowDesc
	}
	if w.opts.SubLabel != "" {
		tag += " (" + w.opts.SubLabel + ")"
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
	return w.scaler.Scale()
}
