package addons

// WaveScaler implements btop-inspired hysteresis and headroom range optimization for waveforms.
//
// Key principles from btop:
// 1. Headroom Multiplier: Peak values are scaled by a headroom factor (default 1.25x = +25%)
//    so wave crests never smash into the top ceiling or divider rules.
// 2. Deadband: Values between DownRatio (e.g. 20%) and 100% of the current scale do not
//    change the scale, eliminating vertical bouncing/jitter during steady traffic.
// 3. Fast Upscale: Bursts that exceed the current scale immediately trigger an upscale.
// 4. Debounced Downscale: Scaling down requires DownLimit (default 5) consecutive low sample
//    cycles, stepping down conservatively with safety margin rather than collapsing in 1 tick.

import (
	"math"
	"sync"
	"time"

	"cloudvault/internal/tui"
)

// WaveScaler manages adaptive range optimization with hysteresis.
type WaveScaler struct {
	mu           sync.RWMutex
	currentScale float64
	minScale     float64
	headroom     float64
	downRatio    float64
	downLimit    int
	downCount    int
	lastTick     time.Time
}

// WaveScalerOpts configures a WaveScaler.
type WaveScalerOpts struct {
	MinScale  float64 // Minimum scale floor in units/sec (defaults to 1000.0)
	Headroom  float64 // Headroom multiplier above peak (defaults to 1.25)
	DownRatio float64 // Downscale threshold ratio (defaults to 0.20 = 20% of current scale)
	DownLimit int     // Consecutive low-traffic cycles before downscaling (defaults to 5)
}

// NewWaveScaler creates a new hysteresis wave scaler.
func NewWaveScaler(opts WaveScalerOpts) *WaveScaler {
	if opts.MinScale <= 0 {
		opts.MinScale = 1000.0
	}
	if opts.Headroom <= 1.0 {
		opts.Headroom = 1.25
	}
	if opts.DownRatio <= 0 || opts.DownRatio >= 1.0 {
		opts.DownRatio = 0.20
	}
	if opts.DownLimit <= 0 {
		opts.DownLimit = 5
	}
	return &WaveScaler{
		minScale:     opts.MinScale,
		headroom:     opts.Headroom,
		downRatio:    opts.DownRatio,
		downLimit:    opts.DownLimit,
		currentScale: opts.MinScale,
	}
}

// Update evaluates the observed peak against the current scale using btop hysteresis.
// It returns the optimized scale ceiling.
func (s *WaveScaler) Update(peak float64, now time.Time) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	if math.IsNaN(peak) || peak < 0 {
		peak = 0
	}

	if s.currentScale <= 0 {
		s.currentScale = s.minScale
	}

	// 1. Fast Upscale: Burst exceeds current scale (with headroom)
	needed := peak * s.headroom
	if needed > s.currentScale {
		target := tui.GraphScale([]float64{needed})
		if target > s.currentScale {
			s.currentScale = target
			s.downCount = 0
			s.lastTick = now
			return s.currentScale
		}
	}

	// 2. Debounce tick evaluation for downscaling
	// Ensure at least 400ms between downscale debounce increments when timestamps are passed.
	if !now.IsZero() && !s.lastTick.IsZero() && now.Sub(s.lastTick) < 400*time.Millisecond {
		return s.currentScale
	}
	if !now.IsZero() {
		s.lastTick = now
	}

	// 3. Downscale evaluation: peak dropped below threshold (e.g. 20% of scale)
	threshold := s.currentScale * s.downRatio
	if peak < threshold && s.currentScale > s.minScale {
		s.downCount++
		if s.downCount >= s.downLimit {
			// In btop: avg_speed * 3.0. Here we take max(peak * 1.5, minScale) with headroom
			decayTarget := tui.GraphScale([]float64{math.Max(peak*1.5, s.minScale)})
			if decayTarget < s.currentScale {
				s.currentScale = decayTarget
			}
			s.downCount = 0
		}
	} else {
		// Inside deadband (20% .. 100%): stable, decrement counter
		if s.downCount > 0 {
			s.downCount--
		}
	}

	if s.currentScale < s.minScale {
		s.currentScale = s.minScale
	}
	return s.currentScale
}

// Scale returns the active scale ceiling without modifying state.
func (s *WaveScaler) Scale() float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.currentScale < s.minScale {
		return s.minScale
	}
	return s.currentScale
}

// Reset resets the scaler back to minScale and clears counters.
func (s *WaveScaler) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.currentScale = s.minScale
	s.downCount = 0
	s.lastTick = time.Time{}
}
