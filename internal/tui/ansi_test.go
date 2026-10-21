package tui

import (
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
