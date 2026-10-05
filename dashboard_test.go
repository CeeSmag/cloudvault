package main

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestBtopInvertedTabBoxes(t *testing.T) {
	widths := []int{50, 58, 68, 80, 120}

	for _, w := range widths {
		// 1. Plain boxTop
		top := boxTop("CloudVault System", "", w)
		visTop := utf8.RuneCountInString(stripANSI(top))
		if visTop != w {
			t.Errorf("boxTop plain width %d: expected visual width %d, got %d (str: %q)", w, w, visTop, top)
		}
		if !strings.Contains(top, "╭─┐") || !strings.Contains(top, "┌") || !strings.Contains(top, "╮") {
			t.Errorf("boxTop plain width %d missing btop tab symbols: %q", w, top)
		}

		// 2. boxTop with Badge
		badge := "\033[1;38;2;34;197;94m● ONLINE\033[0m"
		topBadge := boxTop("CloudVault System", badge, w)
		visTopBadge := utf8.RuneCountInString(stripANSI(topBadge))
		if visTopBadge != w {
			t.Errorf("boxTop with badge width %d: expected visual width %d, got %d (str: %q)", w, w, visTopBadge, topBadge)
		}
		if !strings.Contains(topBadge, "╭─┐") || !strings.Contains(topBadge, "┌───┐") {
			t.Errorf("boxTop badge width %d missing btop tab badge bridge: %q", w, topBadge)
		}

		// 3. Plain boxBottom
		bot := boxBottom(w)
		visBot := utf8.RuneCountInString(stripANSI(bot))
		if visBot != w {
			t.Errorf("boxBottom plain width %d: expected visual width %d, got %d (str: %q)", w, w, visBot, bot)
		}
		if !strings.HasPrefix(stripANSI(bot), "╰") || !strings.HasSuffix(stripANSI(bot), "╯") {
			t.Errorf("boxBottom plain width %d missing btop bottom corners: %q", w, bot)
		}

		// 4. boxBottom with Subtitle
		botSub := boxBottom(w, "cloudvault.service")
		visBotSub := utf8.RuneCountInString(stripANSI(botSub))
		if visBotSub != w {
			t.Errorf("boxBottom with subtitle width %d: expected visual width %d, got %d (str: %q)", w, w, visBotSub, botSub)
		}
		if !strings.Contains(botSub, "╰─┘") || !strings.Contains(botSub, "└──") {
			t.Errorf("boxBottom subtitle width %d missing btop bottom tab symbols: %q", w, botSub)
		}
	}

	// 5. Extremely narrow width clamped title test
	narrowTop := boxTop("A Very Extremely Long Title That Exceeds Total Column Width", "", 30)
	visNarrow := utf8.RuneCountInString(stripANSI(narrowTop))
	if visNarrow != 30 {
		t.Errorf("boxTop narrow clamp: expected visual width 30, got %d (str: %q)", visNarrow, narrowTop)
	}
}

func TestBtopTrueColorGradients(t *testing.T) {
	steps := []float64{-0.1, 0.0, 0.25, 0.5, 0.75, 0.8, 0.9, 1.0, 1.2}
	for _, s := range steps {
		r, g, b := gradientRGB(s)
		if r < 0 || r > 255 || g < 0 || g > 255 || b < 0 || b > 255 {
			t.Errorf("gradientRGB(%f) generated out-of-range color (%d, %d, %d)", s, r, g, b)
		}

		col := gradientColor(s)
		if !strings.HasPrefix(col, "\033[38;2;") || !strings.HasSuffix(col, "m") {
			t.Errorf("gradientColor(%f) produced invalid escape code %q", s, col)
		}
	}
}

func TestBtopBrailleDotMatrix(t *testing.T) {
	waveforms := [][]float64{
		{},
		{0.0, 0.0, 0.0},
		{0.2, 0.4, 0.6, 0.8, 1.0},
		{1.0, 0.8, 0.5, 0.2, 0.0, 0.3, 0.7, 0.9, 0.4},
	}

	for _, wave := range waveforms {
		spark := renderBrailleSparkline(wave, 14)
		visLen := utf8.RuneCountInString(stripANSI(spark))
		if visLen != 14 {
			t.Errorf("renderBrailleSparkline expected visual width 14, got %d (wave len %d)", visLen, len(wave))
		}
	}
}

func TestBtopGradientMeter(t *testing.T) {
	percentages := []float64{-5, 0, 10, 33.3, 50, 75, 99, 100, 120}
	meterWidth := 25

	for _, pct := range percentages {
		meter := renderGradientMeter(pct, meterWidth)
		visLen := utf8.RuneCountInString(stripANSI(meter))
		// [ + 25 '■' + ] = 27 runes
		expectedLen := meterWidth + 2
		if visLen != expectedLen {
			t.Errorf("renderGradientMeter(%f, %d) expected visual length %d, got %d (str: %q)",
				pct, meterWidth, expectedLen, visLen, meter)
		}
		if !strings.HasPrefix(stripANSI(meter), "[") || !strings.HasSuffix(stripANSI(meter), "]") {
			t.Errorf("renderGradientMeter(%f) missing outer brackets: %q", pct, meter)
		}
		if !strings.Contains(meter, "■") {
			t.Errorf("renderGradientMeter(%f) missing '■' meter symbols", pct)
		}
	}
}

func TestRenderDashboardNonPanic(t *testing.T) {
	cfg := &Config{
		ListenAddr:     "127.0.0.1:8080",
		StorageDir:     t.TempDir(),
		MasterPassword: "testpassword",
		MaxUploadMB:    500,
		TrashTTLDays:   30,
	}

	// Should execute smoothly without panic
	renderDashboard(cfg)
}

func TestTerminalSizeAndAltScreenLifecycle(t *testing.T) {
	w, h := getTerminalSize()
	if w <= 0 || h <= 0 {
		t.Errorf("getTerminalSize returned non-positive dimensions: %dx%d", w, h)
	}

	if getTerminalWidth() != w {
		t.Errorf("getTerminalWidth() %d != getTerminalSize() width %d", getTerminalWidth(), w)
	}

	if getTerminalHeight() != h {
		t.Errorf("getTerminalHeight() %d != getTerminalSize() height %d", getTerminalHeight(), h)
	}

	// Test alternate screen state transitions
	enterAltScreen()
	if !isAltScreenOn {
		t.Errorf("expected isAltScreenOn to be true after enterAltScreen")
	}

	// Re-entering should be safely idempotent
	enterAltScreen()
	if !isAltScreenOn {
		t.Errorf("expected isAltScreenOn to remain true on repeated enterAltScreen")
	}

	// Restoring should restore state
	restoreTerminal()
	if isAltScreenOn {
		t.Errorf("expected isAltScreenOn to be false after restoreTerminal")
	}

	// Re-restoring should be safely idempotent
	restoreTerminal()
	if isAltScreenOn {
		t.Errorf("expected isAltScreenOn to remain false on repeated restoreTerminal")
	}
}
