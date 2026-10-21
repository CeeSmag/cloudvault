package tui

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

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
