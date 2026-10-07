package main

import (
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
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
	_ = newDashApp(cfg).render(120, 30)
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

func TestTerminalRawModeAndKeyHandling(t *testing.T) {
	// 1. Raw mode state transitions (must be graceful even when not attached to a TTY)
	_ = setTerminalRaw(true)
	_ = setTerminalRaw(false)

	// 2. Test readDashboardKey using an os.Pipe redirected to os.Stdin
	oldStdin := os.Stdin
	defer func() {
		os.Stdin = oldStdin
	}()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create pipe: %v", err)
	}
	defer r.Close()
	defer w.Close()
	os.Stdin = r

	// Case A: Timeout with no input -> returns ""
	key := readDashboardKey(10 * time.Millisecond)
	if key != "" {
		t.Errorf("expected empty string on timeout, got %q", key)
	}

	// Case B: Touchpad scroll up sequence (\x1bOA) -> should be discarded and return ""
	go func() {
		_, _ = w.Write([]byte("\x1bOA"))
	}()
	key = readDashboardKey(100 * time.Millisecond)
	if key != "" {
		t.Errorf("expected empty string for touchpad scroll up sequence \\x1bOA, got %q", key)
	}

	// Case C: Touchpad scroll down sequence (\x1bOB) -> should be discarded and return ""
	go func() {
		_, _ = w.Write([]byte("\x1bOB"))
	}()
	key = readDashboardKey(100 * time.Millisecond)
	if key != "" {
		t.Errorf("expected empty string for touchpad scroll down sequence \\x1bOB, got %q", key)
	}

	// Case D: Single letter hotkey 'q' -> returns "q"
	go func() {
		_, _ = w.Write([]byte("q\n"))
	}()
	key = readDashboardKey(100 * time.Millisecond)
	if key != "q" {
		t.Errorf("expected 'q', got %q", key)
	}

	// Case E: Enter key (\r or \n) -> returns "enter"
	go func() {
		_, _ = w.Write([]byte("\n"))
	}()
	key = readDashboardKey(100 * time.Millisecond)
	if key != "enter" {
		t.Errorf("expected 'enter', got %q", key)
	}

	// Case F: Multi-digit option "12" -> returns "12"
	go func() {
		_, _ = w.Write([]byte("12\n"))
	}()
	key = readDashboardKey(100 * time.Millisecond)
	if key != "12" {
		t.Errorf("expected '12', got %q", key)
	}

	// Case G: Double digit option "99" -> returns "99"
	go func() {
		_, _ = w.Write([]byte("99\n"))
	}()
	key = readDashboardKey(100 * time.Millisecond)
	if key != "99" {
		t.Errorf("expected '99', got %q", key)
	}

	// Case H: SGR mouse scroll sequence (\x1b[<64;40;25M) -> should be discarded and return ""
	go func() {
		_, _ = w.Write([]byte("\x1b[<64;40;25M"))
	}()
	key = readDashboardKey(100 * time.Millisecond)
	if key != "" {
		t.Errorf("expected empty string for SGR mouse scroll sequence, got %q", key)
	}

	// Case I: Standard cursor arrow (\x1b[A) -> should be discarded and return ""
	go func() {
		_, _ = w.Write([]byte("\x1b[A"))
	}()
	key = readDashboardKey(100 * time.Millisecond)
	if key != "" {
		t.Errorf("expected empty string for cursor arrow sequence, got %q", key)
	}

	// Case J: Single digit '1' followed by newline -> returns "1"
	go func() {
		_, _ = w.Write([]byte("1\n"))
	}()
	key = readDashboardKey(100 * time.Millisecond)
	if key != "1" {
		t.Errorf("expected '1', got %q", key)
	}
}

func TestColorizeLogLineAndReturnKey(t *testing.T) {
	// 1. Test colorizeLogLine
	line1 := "2026/10/06 02:32:50 [INFO][HTTP] GET /api/fs/stats -> 200 (12ms) [127.0.0.1]"
	colored1 := colorizeLogLine(line1)
	if !strings.Contains(colored1, colBrightCyan) || !strings.Contains(colored1, colNeonGreen) {
		t.Errorf("expected colored1 to contain ANSI colors: %q", colored1)
	}

	line2 := "2026/10/06 02:32:50 [WARN][FS] POST /upload -> 401 (0ms) [127.0.0.1]"
	colored2 := colorizeLogLine(line2)
	if !strings.Contains(colored2, colYellow) {
		t.Errorf("expected colored2 to contain yellow warning color: %q", colored2)
	}

	line3 := "2026/10/06 02:32:50 [ERROR][SYS] DELETE /item -> 500 (5ms)"
	colored3 := colorizeLogLine(line3)
	if !strings.Contains(colored3, colRed) {
		t.Errorf("expected colored3 to contain red error color: %q", colored3)
	}

	// 2. Test waitForReturnKey with simulated pipe input
	oldStdin := os.Stdin
	defer func() { os.Stdin = oldStdin }()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create pipe: %v", err)
	}
	defer r.Close()
	defer w.Close()
	os.Stdin = r

	// Write 'q' into pipe, waitForReturnKey should return without hanging
	go func() {
		time.Sleep(10 * time.Millisecond)
		_, _ = w.Write([]byte("q\n"))
	}()

	done := make(chan bool)
	go func() {
		waitForReturnKey()
		done <- true
	}()

	select {
	case <-done:
		// Succeeded immediately
	case <-time.After(500 * time.Millisecond):
		t.Fatal("waitForReturnKey timed out waiting for 'q'")
	}
}

func TestDesktopEnvironmentWithBrowser(t *testing.T) {
	// 1. Headless environment test: when both DISPLAY and WAYLAND_DISPLAY are unset on Linux
	if runtime.GOOS == "linux" {
		origDisplay := os.Getenv("DISPLAY")
		origWayland := os.Getenv("WAYLAND_DISPLAY")
		defer func() {
			_ = os.Setenv("DISPLAY", origDisplay)
			_ = os.Setenv("WAYLAND_DISPLAY", origWayland)
		}()

		_ = os.Unsetenv("DISPLAY")
		_ = os.Unsetenv("WAYLAND_DISPLAY")

		check := checkDesktopEnvironmentWithBrowser()
		if check.Available {
			t.Errorf("expected Available=false in headless environment (DISPLAY & WAYLAND_DISPLAY unset), got true (Opener: %s)", check.Opener)
		}
		if !strings.Contains(check.Reason, "headless") && !strings.Contains(check.Reason, "No graphical display") {
			t.Errorf("expected headless explanation in Reason, got: %q", check.Reason)
		}
	}

	// 2. Probing in current active environment
	checkCurrent := checkDesktopEnvironmentWithBrowser()
	if checkCurrent.Available {
		if checkCurrent.Opener == "" {
			t.Errorf("expected non-empty Opener when Available=true")
		}
	} else {
		if checkCurrent.Reason == "" {
			t.Errorf("expected non-empty Reason when Available=false")
		}
	}
}

func TestGetLocalWebURL(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"127.0.0.1:8080", "http://127.0.0.1:8080"},
		{":8080", "http://127.0.0.1:8080"},
		{"0.0.0.0:8080", "http://127.0.0.1:8080"},
		{"localhost:8080", "http://127.0.0.1:8080"},
		{"127.0.0.1:9090", "http://127.0.0.1:9090"},
		{":3000", "http://127.0.0.1:3000"},
		{"192.168.1.100:8080", "http://192.168.1.100:8080"},
		{"", "http://127.0.0.1:8080"},
	}

	for _, tc := range tests {
		got := getLocalWebURL(tc.input)
		if got != tc.expected {
			t.Errorf("getLocalWebURL(%q) = %q, expected %q", tc.input, got, tc.expected)
		}
	}
}


