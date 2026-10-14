package tui

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestColorizeLogLine(t *testing.T) {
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
