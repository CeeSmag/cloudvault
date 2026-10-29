package tui

// Monitors, telemetry waveforms, meters, and the adaptive scaling math that goes with them.
//
// de_monitors.go is the master telemetry and visualization engine for Page 1 (Monitor)
// and all comp_* components (CPU, RAM, Network Traffic, Disk I/O).
//
// Key capabilities:
// 1. Percentage / Ratio Monitors: bracketed meters (btMeter) and thermal gradients for CPU/RAM/Disk.
// 2. Bidirectional Braille Engine: bottom-up (btBrailleCell) for RX/Read and top-down (btBrailleDownCell)
//    for TX/Write mirrored waveforms.
// 3. Adaptive Range Optimization: btop-inspired WaveScaler with headroom, deadband hysteresis,
//    and debounced downscaling decay.
// 4. Centralized Scale Boundaries: single source of truth for metric floors and ceilings
//    (NetMinScaleFloor, DiskMinScaleFloor, DefaultMaxScale).

import (
	"fmt"
	"math"
	"os"
	"strings"
	"sync"
	"time"
)

// Metric scale floors and ceilings across all system monitors.
const (
	// NetMinScaleFloor floors network and WireGuard traffic at 100 KB/s
	// so an idle link draws a flat baseline instead of magnifying byte-level keep-alives.
	NetMinScaleFloor = 100 * 1000.0

	// MinGraphScale is an alias to NetMinScaleFloor for backward compatibility.
	MinGraphScale   = NetMinScaleFloor
	btMinGraphScale = NetMinScaleFloor

	// DiskMinScaleFloor floors Disk Read/Write waveforms at 1 MB/s.
	DiskMinScaleFloor   = 1024 * 1024
	btDiskMinScaleFloor = DiskMinScaleFloor

	// DefaultMaxScale is 0 (unbounded dynamic auto-scaling).
	DefaultMaxScale = 0.0

	// btGraphWindow is how much history a traffic graph shows (120 seconds).
	btGraphWindow = 120 * time.Second

	// btHoldFor is how long a graph keeps drawing the last known value when no
	// sample arrives: one missed collector tick, no more.
	btHoldFor = 3 * time.Second
)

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

var (
	ttyOverrideMu  sync.RWMutex
	isTTYOverride  bool
	hasTTYOverride bool

	// btop-matching 5x5 CP437 console shading tables for TTY mode:
	// maps (left dots: 0..4, right dots: 0..4) onto standard VGA console characters
	// (' ', '░', '▒', '█') that exist in 100% of VGA/EGA and Linux console fonts.
	ttyUpTable = [25]rune{
		' ', '░', '░', '▒', '▒',
		'░', '░', '▒', '▒', '█',
		'░', '▒', '▒', '▒', '█',
		'▒', '▒', '▒', '█', '█',
		'▒', '█', '█', '█', '█',
	}

	ttyDownTable = [25]rune{
		' ', '░', '░', '▒', '▒',
		'░', '░', '▒', '▒', '█',
		'░', '▒', '▒', '▒', '█',
		'▒', '▒', '▒', '█', '█',
		'▒', '█', '█', '█', '█',
	}
)

// btSetTTYMode manually sets or overrides TTY mode (useful for testing or manual flag).
func btSetTTYMode(enabled bool) {
	ttyOverrideMu.Lock()
	defer ttyOverrideMu.Unlock()
	isTTYOverride = enabled
	hasTTYOverride = true
}

// btResetTTYMode clears any manual TTY override.
func btResetTTYMode() {
	ttyOverrideMu.Lock()
	defer ttyOverrideMu.Unlock()
	isTTYOverride = false
	hasTTYOverride = false
}

// btIsTTY detects whether CloudVault is running in a Linux virtual console (TTY)
// or an environment lacking Unicode Braille font support.
func btIsTTY() bool {
	ttyOverrideMu.RLock()
	if hasTTYOverride {
		defer ttyOverrideMu.RUnlock()
		return isTTYOverride
	}
	ttyOverrideMu.RUnlock()

	if os.Getenv("CLOUDVAULT_TTY") == "1" || strings.ToLower(os.Getenv("CLOUDVAULT_TTY")) == "true" {
		return true
	}
	term := strings.ToLower(os.Getenv("TERM"))
	if term == "linux" {
		return true
	}
	// Check if stdin or stdout points to a real Linux virtual console (/dev/tty1..6)
	// matching btop's configure_tty_mode (Term::current_tty.starts_with("/dev/tty")).
	for _, fd := range []string{"/proc/self/fd/0", "/proc/self/fd/1"} {
		if target, err := os.Readlink(fd); err == nil {
			if strings.HasPrefix(target, "/dev/tty") && !strings.HasPrefix(target, "/dev/pts/") {
				return true
			}
		}
	}
	return false
}

// btBrailleCell returns the braille rune (or CP437 shade glyph in TTY mode) for a pair of columns filled from
// the bottom up (e.g. RX or Read): left gets l dots, right gets r dots, each 0..4.
// In standard terminals, the rune is built from the braille dot bits.
// In TTY mode, it maps to btop-compatible CP437 shading characters (' ', '░', '▒', '█').
func btBrailleCell(l, r int) rune {
	cl := btClampDots(l)
	cr := btClampDots(r)
	if cl == 0 && cr == 0 {
		return ' '
	}
	if btIsTTY() {
		return ttyUpTable[cl*5+cr]
	}
	leftBits := [4]rune{0x01, 0x02, 0x04, 0x40}  // rows top..bottom, left column
	rightBits := [4]rune{0x08, 0x10, 0x20, 0x80} // rows top..bottom, right column
	var mask rune
	for i := 0; i < cl; i++ {
		mask |= leftBits[3-i]
	}
	for i := 0; i < cr; i++ {
		mask |= rightBits[3-i]
	}
	return 0x2800 + mask
}

// btBrailleDownCell returns the braille rune (or CP437 shade glyph in TTY mode) for a pair of columns filled from
// the top downwards (e.g. TX or Write mirrored stream): left gets l dots (0..4),
// right gets r dots (0..4).
// In standard terminals, the rune is built from the braille dot bits.
// In TTY mode, it maps to btop-compatible CP437 shading characters (' ', '░', '▒', '█').
func btBrailleDownCell(l, r int) rune {
	cl := btClampDots(l)
	cr := btClampDots(r)
	if cl == 0 && cr == 0 {
		return ' '
	}
	if btIsTTY() {
		return ttyDownTable[cl*5+cr]
	}
	leftBits := [4]rune{0x01, 0x02, 0x04, 0x40}  // rows 0..3 (top to bottom)
	rightBits := [4]rune{0x08, 0x10, 0x20, 0x80} // rows 0..3 (top to bottom)
	var mask rune
	for i := 0; i < cl; i++ {
		mask |= leftBits[i]
	}
	for i := 0; i < cr; i++ {
		mask |= rightBits[i]
	}
	return 0x2800 + mask
}

// btClampDots limits dot count strictly between 0 and 4.
func btClampDots(n int) int {
	if n < 0 {
		return 0
	}
	if n > 4 {
		return 4
	}
	return n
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

// btTotalWaveDots maps a value v onto totalAvailableDots (1 dot minimum for non-zero values).
func btTotalWaveDots(v, scale float64, totalAvailableDots int) int {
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

// btSampleHistory extracts and right-aligns the newest count samples from hist,
// padding the left with 0 when hist has fewer items than count.
func btSampleHistory(hist []float64, count int) []float64 {
	out := make([]float64, count)
	if count <= 0 {
		return out
	}
	n := len(hist)
	if n >= count {
		copy(out, hist[n-count:])
	} else {
		copy(out[count-n:], hist)
	}
	return out
}

// btResample maps samples onto n evenly spaced buckets covering
// (end-window, end]. Several samples in one bucket collapse to their maximum,
// so a one-second burst survives being squeezed into a narrow graph. A bucket
// no sample fell into holds the last value for up to three seconds (one
// missed collector tick) and is NaN after that.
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

// btRoundScale rounds a target scale to 2 significant figures
// (e.g. 20.8 MB/s -> 21 MB/s, 1.34 MB/s -> 1.4 MB/s, 3250 -> 3300)
// matching btop's tight 1.30x proportional headroom without coarse 1-2-5 decade jumps.
func btRoundScale(v float64) float64 {
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	exp := math.Floor(math.Log10(v))
	unit := math.Pow(10, exp-1)
	if unit <= 0 {
		return v
	}
	return math.Ceil(v/unit) * unit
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

// btWaveScalerOpts configures a WaveScaler.
type btWaveScalerOpts struct {
	MinScale  float64 // Minimum scale floor in units/sec (defaults to NetMinScaleFloor)
	MaxScale  float64 // Optional maximum scale ceiling (0 = unbounded)
	Headroom  float64 // Headroom multiplier above peak (defaults to 1.30, matching btop)
	DownRatio float64 // Downscale threshold ratio (defaults to 0.10 = 10% of current scale, matching btop)
	DownLimit int     // Consecutive low-traffic cycles before downscaling (defaults to 5, matching btop)
}

// btWaveScaler manages adaptive range optimization with hysteresis.
//
// Key principles from btop (linux/btop_collect.cpp):
//  1. Headroom Multiplier: Peak values scaled by 1.3x on upscale so wave crests don't smash into borders.
//  2. Wide Deadband: Values between 10% (graph_max / 10) and 100% of current scale do not trigger rescaling,
//     eliminating vertical bouncing/jitter during normal traffic fluctuations.
//  3. Dual-Counter Model: Tracks max_count[0] (upscale candidate) and max_count[1] (downscale candidate).
//  4. 5-Sample Average: When rescaling triggers (count >= 5), scale is calculated from the rolling
//     average of the last 5 samples (avg * 1.3 on upscale, avg * 3.0 on downscale).
type btWaveScaler struct {
	mu           sync.RWMutex
	currentScale float64
	minScale     float64
	maxScale     float64
	headroom     float64
	downRatio    float64
	downLimit    int
	upCount      int
	downCount    int
	last5        [5]float64
	sampleCount  int
	lastTick     time.Time
}

// btNewWaveScaler creates a new hysteresis wave scaler.
func btNewWaveScaler(opts btWaveScalerOpts) *btWaveScaler {
	if opts.MinScale <= 0 {
		opts.MinScale = NetMinScaleFloor
	}
	if opts.Headroom <= 1.0 {
		opts.Headroom = 1.30 // btop default: 1.3
	}
	if opts.DownRatio <= 0 || opts.DownRatio >= 1.0 {
		opts.DownRatio = 0.10 // btop default: 1/10th (10% threshold)
	}
	if opts.DownLimit <= 0 {
		opts.DownLimit = 5 // btop default: 5 consecutive counts
	}
	return &btWaveScaler{
		minScale:     opts.MinScale,
		maxScale:     opts.MaxScale,
		headroom:     opts.Headroom,
		downRatio:    opts.DownRatio,
		downLimit:    opts.DownLimit,
		currentScale: opts.MinScale,
	}
}

// Update evaluates the observed peak against the current scale using btop hysteresis.
// It returns the optimized scale ceiling.
func (s *btWaveScaler) Update(peak float64, now time.Time) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	if math.IsNaN(peak) || peak < 0 {
		peak = 0
	}

	if s.currentScale <= 0 {
		s.currentScale = s.minScale
	}

	// Record sample in rolling 5-sample window
	s.last5[s.sampleCount%5] = peak
	s.sampleCount++

	n := min(s.sampleCount, 5)
	sum := 0.0
	for i := 0; i < n; i++ {
		sum += s.last5[i]
	}
	avg5 := sum / float64(n)

	// 1. Fast Upscale: Burst exceeds current scale (with headroom)
	needed := peak * s.headroom
	if needed > s.currentScale {
		target := btRoundScale(needed)
		if target < s.minScale {
			target = s.minScale
		}
		if s.maxScale > 0 && target > s.maxScale {
			target = s.maxScale
		}
		if target > s.currentScale {
			s.currentScale = target
			s.downCount = 0
			if !now.IsZero() {
				s.lastTick = now
			}
			return s.currentScale
		}
	}

	// 2. Debounce tick evaluation for downscaling (at least 40ms between downscale checks)
	if !now.IsZero() && !s.lastTick.IsZero() && now.Sub(s.lastTick) < 40*time.Millisecond {
		return s.currentScale
	}
	if !now.IsZero() {
		s.lastTick = now
	}

	// 3. Downscale evaluation matching btop:
	if s.currentScale > s.minScale && peak < s.currentScale*s.downRatio {
		s.downCount++
		if s.upCount > 0 {
			s.upCount--
		}
	} else {
		// Inside 10% .. 100% deadband: stable, decay counters towards 0
		if s.upCount > 0 {
			s.upCount--
		}
		if s.downCount > 0 {
			s.downCount--
		}
	}

	if s.downCount >= s.downLimit {
		// Downscale: 5 consecutive low-traffic samples (< 10% of scale), decays to avg5 * 3.0
		decayTarget := btRoundScale(avg5 * 3.0)
		if decayTarget < s.minScale {
			decayTarget = s.minScale
		}
		if s.maxScale > 0 && decayTarget > s.maxScale {
			decayTarget = s.maxScale
		}
		if decayTarget < s.currentScale {
			s.currentScale = decayTarget
		}
		s.upCount = 0
		s.downCount = 0
	}

	if s.currentScale < s.minScale {
		s.currentScale = s.minScale
	}
	if s.maxScale > 0 && s.currentScale > s.maxScale {
		s.currentScale = s.maxScale
	}
	return s.currentScale
}

// UpdateSync updates the scaler with two concurrent streams (e.g. download and upload),
// matching btop's net_sync mode: only the dominant stream drives auto-scaling,
// and the resulting scale ceiling is synchronized across both directions.
func (s *btWaveScaler) UpdateSync(rx, tx float64, now time.Time) float64 {
	dominant := rx
	if tx > dominant {
		dominant = tx
	}
	return s.Update(dominant, now)
}

// Scale returns the active scale ceiling without modifying state.
func (s *btWaveScaler) Scale() float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.currentScale < s.minScale {
		return s.minScale
	}
	return s.currentScale
}

// Reset resets the scaler back to minScale and clears counters.
func (s *btWaveScaler) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.currentScale = s.minScale
	s.upCount = 0
	s.downCount = 0
	s.sampleCount = 0
	s.last5 = [5]float64{}
	s.lastTick = time.Time{}
}
