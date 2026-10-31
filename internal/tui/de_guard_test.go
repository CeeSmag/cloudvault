package tui

// Guards for the Bubble Tea dashboard architecture:
// 1. The engine and add-ons reuse the old dashboard's look but none of its old engine.
// 2. Neither the engine nor the add-ons run privileged commands directly — every one
//    of those goes through the backend, which the test harness stubs.
// 3. The dashboard engine in internal/tui is 100% independent of internal/tui/addons
//    (zero imports of internal/tui/addons in non-test engine files).

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// btSourceFiles returns the dashboard engine and add-on source files (tests excluded).
func btSourceFiles(t *testing.T) map[string]string {
	t.Helper()
	engineFiles := []string{
		"de_dashboard.go",
		"de_page.go",
		"de_section.go",
		"de_sections.go",
		"de_layout.go",
		"de_panel.go",
		"de_widgets.go",
		"de_monitors.go",
		"de_theme.go",
		"de_text.go",
		"de_keys.go",
		"de_msgs.go",
		"de_exec.go",
		"de_run.go",
		"de_api.go",
	}
	addonPaths, err := filepath.Glob(filepath.Join("addons", "*.go"))
	if err != nil {
		t.Fatalf("glob addons: %v", err)
	}
	univPaths, err := filepath.Glob(filepath.Join("addons", "universal", "*.go"))
	if err != nil {
		t.Fatalf("glob addons/universal: %v", err)
	}
	paths := append(engineFiles, addonPaths...)
	paths = append(paths, univPaths...)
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

func TestBTEngineIsIndependentOfAddons(t *testing.T) {
	entries, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob *.go: %v", err)
	}
	for _, p := range entries {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		if strings.Contains(string(b), `"cloudvault/internal/tui/addons`) {
			t.Errorf("engine file %s imports internal/tui/addons; engine must remain independent of add-ons", p)
		}
	}
}

func TestBTEngineCoreDoesNotImportDomainPackages(t *testing.T) {
	// The 16 core UI engine files must remain 100% pure Bubble Tea/Charm and
	// never import CloudVault's private domain packages.
	coreEngineFiles := []string{
		"de_dashboard.go",
		"de_api.go",
		"de_page.go",
		"de_section.go",
		"de_sections.go",
		"de_layout.go",
		"de_panel.go",
		"de_widgets.go",
		"de_monitors.go",
		"de_theme.go",
		"de_text.go",
		"de_ansi.go",
		"de_keys.go",
		"de_msgs.go",
		"de_exec.go",
		"de_run.go",
		"de_series.go",
	}
	forbidden := []string{
		`"cloudvault/internal/config"`,
		`"cloudvault/internal/storage"`,
		`"cloudvault/internal/system"`,
		`"cloudvault/internal/firewall"`,
		`"cloudvault/internal/activity"`,
		`"cloudvault/internal/logging"`,
		`"cloudvault/internal/tailscale"`,
		`"cloudvault/internal/diag"`,
		`"cloudvault/internal/tray"`,
	}
	for _, p := range coreEngineFiles {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		src := string(b)
		for _, bad := range forbidden {
			if strings.Contains(src, bad) {
				t.Errorf("core engine file %s imports domain package %s; engine core must remain pure", p, bad)
			}
		}
	}
}

func TestBTUniversalAddonsAreProjectIndependent(t *testing.T) {
	entries, err := filepath.Glob(filepath.Join("addons", "universal", "*.go"))
	if err != nil {
		t.Fatalf("glob addons/universal/*.go: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("no files found in addons/universal")
	}
	forbidden := []string{
		`"cloudvault/internal/config"`,
		`"cloudvault/internal/system"`,
		`"cloudvault/internal/firewall"`,
		`"cloudvault/internal/activity"`,
		`"cloudvault/internal/logging"`,
		`"cloudvault/internal/tui/addons"`,
	}
	for _, p := range entries {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		src := string(b)
		for _, bad := range forbidden {
			if strings.Contains(src, bad) {
				t.Errorf("universal add-on file %s imports project-specific package %s", p, bad)
			}
		}
	}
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
// dashboard's own btPanel or tui.Panel does not look like the old engine's Panel.
func btMentions(src, token string) bool {
	return regexp.MustCompile(`(^|[^\pL\pN_.])` + regexp.QuoteMeta(token)).MatchString(src)
}

func TestBTRunsNoPrivilegedCommandsItself(t *testing.T) {
	// Every sudo/systemctl/ufw call goes through dashBackend, which TestMain
	// stubs. Reaching for one of these would escape that and could touch the
	// real system during a test run.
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

func TestBTEngineDoesNotCallUninstallerDirectly(t *testing.T) {
	b, err := os.ReadFile("de_run.go")
	if err != nil {
		t.Fatalf("read de_run.go: %v", err)
	}
	if strings.Contains(string(b), "runFullUninstall") {
		t.Errorf("de_run.go directly calls runFullUninstall; exit handling must be decoupled via RegisterExitHandler")
	}
}

func TestBTExitHandlerRegistrationAndDispatch(t *testing.T) {
	m, f := newBTTest(t, true)

	var invokedWithBackend Backend
	var invokedWithDelete bool
	m.RegisterExitHandler(ExitUninstall, func(b Backend, deleteStorage bool) {
		invokedWithBackend = b
		invokedWithDelete = deleteStorage
	})

	m.LeaveForUninstall(true)
	if m.exit != ExitUninstall || !m.quitting || !m.deleteStorage {
		t.Fatalf("unexpected state: exit=%v, quitting=%v, deleteStorage=%v", m.exit, m.quitting, m.deleteStorage)
	}
	if fn := m.exitHandlers[m.exit]; fn != nil {
		fn(f, m.deleteStorage)
	} else {
		t.Fatal("expected registered exit handler for ExitUninstall, got nil")
	}
	if invokedWithBackend != f || !invokedWithDelete {
		t.Errorf("exit handler not called with expected args: backend=%v, delete=%v", invokedWithBackend, invokedWithDelete)
	}
}

func TestAddonPrefixTaxonomy(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("addons", "*.go"))
	if err != nil {
		t.Fatalf("glob addons: %v", err)
	}
	allowedPrefixes := []string{"sec_", "widget_", "opt_", "comp_"}
	allowedExact := map[string]bool{
		"install.go": true,
		"prompts.go": true,
	}
	pagePattern := regexp.MustCompile(`^page\d+_`)

	for _, p := range paths {
		base := filepath.Base(p)
		if strings.HasSuffix(base, "_test.go") || strings.HasSuffix(base, ".example") {
			continue
		}
		if allowedExact[base] {
			continue
		}
		if pagePattern.MatchString(base) {
			continue
		}
		hasPrefix := false
		for _, prefix := range allowedPrefixes {
			if strings.HasPrefix(base, prefix) {
				hasPrefix = true
				break
			}
		}
		if !hasPrefix {
			t.Errorf("addon file %q violates naming taxonomy; must start with page<N>_, sec_, widget_, opt_, or comp_", base)
		}
	}
}

func TestPagesAreIsolatedAndDecoupled(t *testing.T) {
	pagePaths, err := filepath.Glob(filepath.Join("addons", "page*.go"))
	if err != nil {
		t.Fatalf("glob addons/page*.go: %v", err)
	}
	if len(pagePaths) < 3 {
		t.Fatalf("expected at least 3 page*.go files, got %d", len(pagePaths))
	}
	for _, p := range pagePaths {
		base := filepath.Base(p)
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		src := string(b)
		for _, other := range pagePaths {
			otherBase := filepath.Base(other)
			if otherBase == base {
				continue
			}
			otherNoExt := strings.TrimSuffix(otherBase, ".go")
			if strings.Contains(src, otherNoExt) {
				t.Errorf("page file %s mentions other page %s; pages must remain strictly decoupled", base, otherBase)
			}
		}
	}
}
