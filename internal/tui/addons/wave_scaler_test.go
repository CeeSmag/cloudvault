package addons

import (
	"testing"
	"time"
)

func TestWaveScaler_HeadroomAndUpscale(t *testing.T) {
	scaler := NewWaveScaler(WaveScalerOpts{
		MinScale: 1000.0,
		Headroom: 1.25,
	})

	if got := scaler.Scale(); got != 1000.0 {
		t.Fatalf("expected initial scale 1000, got %v", got)
	}

	// Peak of 1,800 B/s. With 1.25x headroom: 1800 * 1.25 = 2250 -> NiceCeil = 5000
	scale := scaler.Update(1800, time.Time{})
	if scale != 5000.0 {
		t.Errorf("expected upscale to 5000 B/s with headroom, got %v", scale)
	}

	// Peak of 40,000 B/s. With 1.25x headroom: 40000 * 1.25 = 50000 -> NiceCeil = 50000
	scale = scaler.Update(40000, time.Time{})
	if scale != 50000.0 {
		t.Errorf("expected upscale to 50000 B/s, got %v", scale)
	}
}

func TestWaveScaler_DeadbandHysteresis(t *testing.T) {
	scaler := NewWaveScaler(WaveScalerOpts{
		MinScale:  1000.0,
		Headroom:  1.25,
		DownRatio: 0.20, // 20%
		DownLimit: 5,
	})

	now := time.Now()
	// Set initial high scale: 50,000 B/s
	scaler.Update(40000, now)

	// Traffic fluctuates within the deadband (between 20% = 10,000 and 100% = 50,000)
	// E.g. drops to 25,000 B/s -> scale should remain firmly at 50,000
	for i := 0; i < 10; i++ {
		now = now.Add(time.Second)
		scale := scaler.Update(25000, now)
		if scale != 50000.0 {
			t.Fatalf("iteration %d: scale should remain stable at 50000 inside deadband, got %v", i, scale)
		}
	}
}

func TestWaveScaler_DebouncedDownscale(t *testing.T) {
	scaler := NewWaveScaler(WaveScalerOpts{
		MinScale:  1000.0,
		Headroom:  1.25,
		DownRatio: 0.20, // 20%
		DownLimit: 5,
	})

	now := time.Now()
	// Set initial scale to 50,000 B/s
	scaler.Update(40000, now)

	// Throughput collapses to 1,000 B/s (< 10,000 threshold)
	// For ticks 1 to 4, scale should still be held at 50,000
	for i := 1; i <= 4; i++ {
		now = now.Add(time.Second)
		scale := scaler.Update(1000, now)
		if scale != 50000.0 {
			t.Fatalf("tick %d: scale should hold at 50000 during debounce, got %v", i, scale)
		}
	}

	// Tick 5: downscale triggers!
	// 1000 * 1.5 = 1500 -> NiceCeil = 2000
	now = now.Add(time.Second)
	scale := scaler.Update(1000, now)
	if scale != 2000.0 {
		t.Fatalf("tick 5: scale should downscale to 2000, got %v", scale)
	}
}

func TestWaveScaler_Reset(t *testing.T) {
	scaler := NewWaveScaler(WaveScalerOpts{MinScale: 1000.0})
	scaler.Update(50000, time.Time{})
	if scaler.Scale() <= 1000.0 {
		t.Fatal("expected scale > 1000")
	}

	scaler.Reset()
	if got := scaler.Scale(); got != 1000.0 {
		t.Fatalf("expected reset to 1000, got %v", got)
	}
}
