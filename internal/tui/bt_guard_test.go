package tui

// Guards for the two rules the Bubble Tea dashboard was written under:
// it reuses the old dashboard's look but none of its engine, and it runs no
// privileged command itself - every one of those still goes through the
// backend, which the test harness stubs.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// btSourceFiles returns the dashboard's own source files (tests excluded).
func btSourceFiles(t *testing.T) map[string]string {
	t.Helper()
	paths, err := filepath.Glob("bt_*.go")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	paths = append(paths, "dashboard.go", "page.go", "section.go", "sections.go", "options.go")
	out := map[string]string{}
	for _, p := range paths {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		out[p] = string(b)
	}
	if len(out) == 0 {
		t.Fatal("no dashboard sources found")
	}
	return out
}

func TestBTDoesNotUseTheOldEngine(t *testing.T) {
	// Rendering, layout, input and terminal handling all had to be rewritten;
	// only the look was kept. Calling any of these would quietly reintroduce
	// the engine this dashboard replaces.
	banned := []string{
		"Panel(", "panelTop(", "panelBottom(", "panelRule(", "Divider(",
		"BlankBlock(", "VStack(", "HJoin(", "OverlayCentered", "clipBlockHeight",
		"TextWidth(", "FitWidth(", "sliceCols(", "wrapANSI(", "padCenter(",
		"keyParser", "tuiEnter", "tuiSuspend", "restoreTerminal", "inputReader",
		"setTerminalRaw", "enterAltScreen", "getTerminalSize",
		"brailleGraph(", "renderGradientMeter(", "gradientColor(", "gradientRGB(",
		"btopBrailleUp", "fitSegments(", "setupSteps(", "menuItems(",
		"renderMenuItems(", "spinnerFrames", "newDashApp", "dashApp{",
		"colBorder", "colBrightCyan", "colNeonGreen", "colMuted", "ansiReset",
		"ansiBold", "seqSyncBegin", "seqHideCursor",
	}
	for path, src := range btSourceFiles(t) {
		for _, bad := range banned {
			if btMentions(src, bad) {
				t.Errorf("%s uses the old dashboard engine: %q", path, bad)
			}
		}
	}
}

// btMentions reports whether src names token as its own identifier, so this
// dashboard's own btPanel does not look like the old engine's Panel.
func btMentions(src, token string) bool {
	return regexp.MustCompile(`(^|[^\pL\pN_])` + regexp.QuoteMeta(token)).MatchString(src)
}

func TestBTRunsNoPrivilegedCommandsItself(t *testing.T) {
	// Every sudo/systemctl/ufw call goes through dashBackend, which TestMain
	// stubs. Reaching for one of these would escape that and could touch the
	// real system during a test run. (Those words appear in what the
	// dashboard tells the user, so the check is about the ways to run a
	// command, not about the words.)
	banned := []string{
		"os/exec", "exec.Command", "exec.CommandContext", "syscall.Exec",
		"runPrivileged", "runPrivilegedOutput", "systemctlQuery",
	}
	for path, src := range btSourceFiles(t) {
		for _, bad := range banned {
			if strings.Contains(src, bad) {
				t.Errorf("%s runs commands directly: %q", path, bad)
			}
		}
	}
}
