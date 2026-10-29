package addons

import (
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"cloudvault/internal/tui"
)

func TestDualWaveformPushAndCapacity(t *testing.T) {
	opts := DualWaveformOpts{
		Capacity: 5,
		MinScale: 1000,
	}
	w := NewDualWaveform(opts)

	for i := 1; i <= 10; i++ {
		w.Push(float64(i*10), float64(i*5))
	}

	top, bottom := w.Latest()
	if top != 100 || bottom != 50 {
		t.Errorf("Latest() = (%v, %v), want (100, 50)", top, bottom)
	}

	w.mu.RLock()
	topLen := len(w.topHistory)
	bottomLen := len(w.bottomHistory)
	w.mu.RUnlock()

	if topLen != 5 || bottomLen != 5 {
		t.Errorf("buffer lengths = (%d, %d), want capacity 5", topLen, bottomLen)
	}

	w.Reset()
	top, bottom = w.Latest()
	if top != 0 || bottom != 0 {
		t.Errorf("after Reset(), Latest() = (%v, %v), want (0, 0)", top, bottom)
	}
}

func TestDualWaveformScale(t *testing.T) {
	w := NewDualWaveform(DualWaveformOpts{
		Capacity: 10,
		MinScale: 1024 * 1024, // 1 MB
	})

	if s := w.Scale(); s < 1024*1024 {
		t.Errorf("Scale() = %v, expected at least MinScale", s)
	}

	w.Push(50*1024*1024, 10*1024*1024)
	if s := w.Scale(); s < 50*1024*1024 {
		t.Errorf("Scale() = %v, expected >= 50MB", s)
	}
}

func TestBrailleDownCell(t *testing.T) {
	cases := []struct {
		l, r int
		want rune
	}{
		{0, 0, ' '},
		{1, 0, 0x2801},  // dot 1
		{2, 0, 0x2803},  // dots 1, 2
		{3, 0, 0x2807},  // dots 1, 2, 3
		{4, 0, 0x2847},  // dots 1, 2, 3, 7
		{0, 1, 0x2808},  // dot 4
		{0, 2, 0x2818},  // dots 4, 5
		{0, 3, 0x2838},  // dots 4, 5, 6
		{0, 4, 0x28B8},  // dots 4, 5, 6, 8
		{1, 1, 0x2809},  // dots 1, 4
		{4, 4, 0x28FF},  // all dots
		{-1, 5, 0x28B8}, // clamped
	}

	for _, c := range cases {
		got := tui.BrailleDownCell(c.l, c.r)
		if got != c.want {
			t.Errorf("BrailleDownCell(%d, %d) = %U (%c), want %U (%c)",
				c.l, c.r, got, got, c.want, c.want)
		}
	}
}

func TestBuildDividerExactWidth(t *testing.T) {
	topSt := lipgloss.NewStyle()
	bottomSt := lipgloss.NewStyle()
	axisSt := lipgloss.NewStyle()

	for width := 10; width <= 80; width += 5 {
		div := buildDivider(width, "Read", "Write", 10*1024*1024, topSt, bottomSt, axisSt)
		plain := ansi.Strip(div)
		if len([]rune(plain)) != width {
			t.Errorf("buildDivider(width=%d) produced string of visual width %d: %q",
				width, len([]rune(plain)), plain)
		}
	}
}

func TestDualWaveformRenderHeights(t *testing.T) {
	w := NewDualWaveform(DualWaveformOpts{
		Capacity: 60,
		MinScale: 1024 * 1024,
	})

	// Feed dummy data
	for i := 0; i < 30; i++ {
		w.Push(float64(i*500000), float64((30-i)*300000))
	}

	// 5 rows: 2 top, 1 divider, 2 bottom
	lines5 := w.Render(50, 5)
	if len(lines5) != 5 {
		t.Fatalf("Render(50, 5) returned %d lines, want 5", len(lines5))
	}
	for i, line := range lines5 {
		plain := ansi.Strip(line)
		if len([]rune(plain)) != 50 {
			t.Errorf("line %d width = %d, want 50", i, len([]rune(plain)))
		}
	}

	// 3 rows: 1 top, 1 divider, 1 bottom
	lines3 := w.Render(40, 3)
	if len(lines3) != 3 {
		t.Fatalf("Render(40, 3) returned %d lines, want 3", len(lines3))
	}

	// 2 rows: 1 top, 1 bottom (no divider)
	lines2 := w.Render(40, 2)
	if len(lines2) != 2 {
		t.Fatalf("Render(40, 2) returned %d lines, want 2", len(lines2))
	}

	// 1 row: single line fallback
	lines1 := w.Render(40, 1)
	if len(lines1) != 1 {
		t.Fatalf("Render(40, 1) returned %d lines, want 1", len(lines1))
	}

	// Edge boundaries
	if w.Render(0, 5) != nil {
		t.Error("Render(0, 5) should be nil")
	}
	if w.Render(50, 0) != nil {
		t.Error("Render(50, 0) should be nil")
	}
}

func TestDualStreamVisualizerInterface(t *testing.T) {
	var _ DualStreamVisualizer = NewDualWaveform(DualWaveformOpts{})
}
