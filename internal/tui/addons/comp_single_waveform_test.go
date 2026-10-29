package addons

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"cloudvault/internal/tui"
)

func TestSingleWaveform_Basic(t *testing.T) {
	wf := NewSingleWaveform(SingleWaveformOpts{
		Label:    "Traffic",
		SubLabel: "WireGuard Mesh",
		Capacity: 120,
		MinScale: 1000.0,
		Headroom: 1.30,
	})

	if wf.Scale() != 1000.0 {
		t.Fatalf("expected initial scale 1000, got %v", wf.Scale())
	}

	// Push burst > 2x current scale triggers immediate upscale
	wf.Push(2500.0)
	if wf.Latest() != 2500.0 {
		t.Fatalf("expected latest 2500, got %v", wf.Latest())
	}

	// 2500 * 1.30 = 3250 -> RoundScale = 3300
	if wf.Scale() != 3300.0 {
		t.Fatalf("expected scale with headroom to be 3300, got %v", wf.Scale())
	}

	header := wf.HeaderTag()
	if !strings.Contains(header, "3.3K/s") || !strings.Contains(header, "WireGuard Mesh") {
		t.Fatalf("unexpected header tag: %s", header)
	}
}

func TestSingleWaveform_RenderSparkline(t *testing.T) {
	wf := NewSingleWaveform(SingleWaveformOpts{
		MinScale: 1000.0,
	})

	for i := 0; i < 20; i++ {
		wf.Push(float64(i * 100))
	}

	spark := wf.RenderSparkline(10)
	clean := ansi.Strip(spark)
	if !strings.HasPrefix(clean, "[") || !strings.HasSuffix(clean, "]") {
		t.Fatalf("sparkline should be enclosed in brackets, got: %q", clean)
	}
	if len([]rune(clean)) != 12 { // 10 cells + 2 brackets
		t.Fatalf("expected 12 runes, got %d in %q", len([]rune(clean)), clean)
	}

	// RenderSparklineWidget calculates cell widths from innerW
	sparkWidget, label := wf.RenderSparklineWidget(40)
	cleanWidget := ansi.Strip(sparkWidget)
	cleanLabel := ansi.Strip(label)
	if !strings.HasPrefix(cleanWidget, "[") || !strings.HasSuffix(cleanWidget, "]") {
		t.Fatalf("widget should be enclosed in brackets, got: %q", cleanWidget)
	}
	if !strings.HasPrefix(cleanLabel, "≤") {
		t.Fatalf("label should start with ≤, got: %q", cleanLabel)
	}
}

func TestSingleWaveform_RenderMultiRow(t *testing.T) {
	wf := NewSingleWaveform(SingleWaveformOpts{
		MinScale: 1000.0,
	})

	for i := 0; i < 40; i++ {
		wf.Push(float64(i * 50))
	}

	rows := wf.Render(20, 3)
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rows))
	}

	for i, r := range rows {
		clean := ansi.Strip(r)
		if len([]rune(clean)) != 20 {
			t.Errorf("row %d expected visual width 20, got %d (%q)", i, len([]rune(clean)), clean)
		}
	}
}

func TestSingleWaveform_StreamingAndReset(t *testing.T) {
	wf := NewSingleWaveform(SingleWaveformOpts{
		Capacity: 5,
		MinScale: 1000.0,
	})

	for i := 1; i <= 10; i++ {
		wf.Push(float64(i * 100))
	}

	if wf.Latest() != 1000.0 {
		t.Fatalf("expected latest 1000, got %v", wf.Latest())
	}

	wf.mu.RLock()
	histLen := len(wf.history)
	wf.mu.RUnlock()
	if histLen != 5 {
		t.Fatalf("expected ring buffer size clamped to capacity 5, got %d", histLen)
	}

	wf.Reset()
	if wf.Latest() != 0 {
		t.Fatalf("after Reset(), Latest() = %v, want 0", wf.Latest())
	}
	if wf.Scale() != 1000.0 {
		t.Fatalf("after Reset(), Scale() = %v, want 1000", wf.Scale())
	}
}

func TestSingleWaveform_VisibleScaleHoldAndDecay(t *testing.T) {
	// Screen width 10 cells -> 20 visible samples
	cols := 10

	wf := NewSingleWaveform(SingleWaveformOpts{
		Capacity:  60,
		MinScale:  tui.NetMinScaleFloor, // 100 KB/s
		Headroom:  1.30,
		DownLimit: 5,
	})

	// Initial render sets visible window
	wf.Render(cols, 2)
	if wf.Scale() != tui.NetMinScaleFloor {
		t.Fatalf("expected initial scale %v, got %v", tui.NetMinScaleFloor, wf.Scale())
	}

	// 1. A burst of 500 KB/s arrives
	burst := 500 * 1000.0
	wf.Push(burst)
	wf.Render(cols, 2)

	highScale := wf.Scale()
	if highScale <= burst {
		t.Fatalf("scale should upscale above burst with headroom, got %v", highScale)
	}

	// 2. Traffic immediately drops to 0 (idle <= 100 KB/s).
	// Push 10 ticks of 0 (well beyond the 5-sample DownLimit).
	// Because the burst is still visible in the 20-sample window (at index 10 from right),
	// the scale MUST hold high and NOT collapse back to 100 KB/s.
	for i := 0; i < 10; i++ {
		time.Sleep(45 * time.Millisecond) // exceeds 40ms debounce
		wf.Push(0)
		wf.Render(cols, 2)
		if wf.Scale() != highScale {
			t.Fatalf("tick %d: scale collapsed to %v while wave is still visible; want %v", i, wf.Scale(), highScale)
		}
	}

	// 3. Push remaining zeros so the burst reaches the edge and scrolls completely off the 20-sample visible window.
	// Total zeros pushed so far: 10. Need at least 11 more zeros to push the burst past the 20th position.
	for i := 0; i < 12; i++ {
		time.Sleep(45 * time.Millisecond)
		wf.Push(0)
		wf.Render(cols, 2)
	}

	// Now that the burst is off-screen, wait for the 5-sample debounce to downscale back to NetMinScaleFloor
	for i := 0; i < 6; i++ {
		time.Sleep(45 * time.Millisecond)
		wf.Push(0)
		wf.Render(cols, 2)
	}

	if wf.Scale() != tui.NetMinScaleFloor {
		t.Fatalf("expected scale to decay back to %v after wave finished; got %v", tui.NetMinScaleFloor, wf.Scale())
	}
}

func TestSingleWaveform_TTYModeSparklineWidget(t *testing.T) {
	tui.SetTTYMode(true)
	defer tui.ResetTTYMode()

	wf := NewSingleWaveform(SingleWaveformOpts{
		MinScale: 1000.0,
	})
	wf.Push(500)

	_, label := wf.RenderSparklineWidget(40)
	cleanLabel := ansi.Strip(label)
	if strings.Contains(cleanLabel, "≤") {
		t.Fatalf("TTY sparkline label should not contain '≤', got: %q", cleanLabel)
	}
	if !strings.HasPrefix(cleanLabel, "<") {
		t.Fatalf("TTY sparkline label should start with '<', got: %q", cleanLabel)
	}

	header := ansi.Strip(wf.HeaderTag())
	if strings.Contains(header, "≤") {
		t.Fatalf("TTY header should not contain '≤', got: %q", header)
	}
	if !strings.HasPrefix(header, "<") {
		t.Fatalf("TTY header should start with '<', got: %q", header)
	}
}

func TestSingleWaveform_DynamicThemeSwitching(t *testing.T) {
	t.Cleanup(func() {
		tui.ApplyColorPalette("default")
	})

	tui.ApplyColorPalette("default")
	wf := NewSingleWaveform(SingleWaveformOpts{
		MinScale:    1000.0,
		UseGradient: false, // test solid and bracket styling
	})
	wf.Push(500)

	sparkDefault := wf.RenderSparkline(10)

	// Switch theme to Dracula
	tui.ApplyColorPalette("dracula")
	sparkDracula := wf.RenderSparkline(10)

	if sparkDefault == sparkDracula {
		t.Fatalf("sparkline bracket styling did not change with active palette: %q", sparkDefault)
	}
}
