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
		Label:      "Traffic",
		SubLabel:   "WireGuard Mesh",
		Capacity:   120,
		MinScale:   1000.0,
		Headroom:   1.25,
		WindowDesc: "120s",
	})

	if wf.Scale() != 1000.0 {
		t.Fatalf("expected initial scale 1000, got %v", wf.Scale())
	}

	// Push non-zero activity
	wf.Push(2000.0)
	if wf.Latest() != 2000.0 {
		t.Fatalf("expected latest 2000, got %v", wf.Latest())
	}

	// 2000 * 1.25 = 2500 -> NiceCeil = 5000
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

func TestSingleWaveform_UpdateFromTimeSeries(t *testing.T) {
	wf := NewSingleWaveform(SingleWaveformOpts{
		MinScale: 1000.0,
	})

	now := time.Now()
	samples := []tui.Sample{
		{T: now.Add(-10 * time.Second), V: 500.0},
		{T: now.Add(-5 * time.Second), V: 3000.0},
		{T: now, V: 1500.0},
	}

	wf.UpdateFromTimeSeries(samples, now, 120*time.Second, 10)
	// Peak is 3000. With 1.25x headroom = 3750 -> NiceCeil = 5000
	if wf.Scale() != 5000.0 {
		t.Fatalf("expected scale 5000, got %v", wf.Scale())
	}

	spark, tag := wf.RenderSparklineRow(samples, now, 120*time.Second, 40)
	cleanSpark := ansi.Strip(spark)
	cleanTag := ansi.Strip(tag)
	if !strings.HasPrefix(cleanSpark, "[") {
		t.Fatalf("expected bracketed sparkline, got: %s", cleanSpark)
	}
	if !strings.Contains(cleanTag, "≤5K/s") {
		t.Fatalf("expected tag with ≤5K/s, got: %s", cleanTag)
	}
}
