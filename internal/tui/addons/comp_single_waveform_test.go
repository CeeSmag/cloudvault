package addons

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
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

	// 2500 * 1.30 = 3250 -> NiceCeil = 5000
	if wf.Scale() != 5000.0 {
		t.Fatalf("expected scale with headroom to be 5000, got %v", wf.Scale())
	}

	header := wf.HeaderTag()
	if !strings.Contains(header, "5K/s") || !strings.Contains(header, "WireGuard Mesh") {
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
