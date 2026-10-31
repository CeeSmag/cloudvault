package addons

// First-Time Setup section ("setup") and core steps [1]–[4].
// Steps [5] (Local Network Access) and [6] (Remote Access / Tailscale) are
// registered from their own self-contained files (network.go and tailscale.go)
// via RegisterSetupStep.

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

// StepState is how far one setup step has got.
type StepState int

const (
	StepDone     StepState = iota // finished
	StepTodo                      // still to do
	StepWrong                     // done, but something is off
	StepOptional                  // deliberately not used
)

// Step is one setup step with its current state.
type Step struct {
	Label  string
	State  StepState
	Detail string
}

// Badge is the step's state as it appears next to its menu row.
func (s Step) Badge() string {
	switch s.State {
	case StepDone:
		return tui.StGreen.Render("[✓ " + s.Detail + "]")
	case StepWrong:
		return tui.StRed.Render("[⚠ " + s.Detail + "]")
	case StepOptional:
		return tui.StMuted.Render("[○ " + s.Detail + "]")
	default:
		return tui.StRed.Render("[✗ " + s.Detail + "]")
	}
}

// SetupStepSpec describes a self-registered step in the First-Time Setup section.
type SetupStepSpec struct {
	Num   int
	Check func(*tui.Model) Step
	Run   func(*tui.Model) tea.Cmd
}

var (
	setupStepSpecsMu sync.RWMutex
	setupStepSpecs   []SetupStepSpec
)

// RegisterSetupStep registers a setup step (by its option number) into First-Time Setup.
func RegisterSetupStep(spec SetupStepSpec) {
	setupStepSpecsMu.Lock()
	defer setupStepSpecsMu.Unlock()
	for i, existing := range setupStepSpecs {
		if existing.Num == spec.Num {
			setupStepSpecs[i] = spec
			return
		}
	}
	setupStepSpecs = append(setupStepSpecs, spec)
	slices.SortStableFunc(setupStepSpecs, func(a, b SetupStepSpec) int {
		return cmp.Compare(a.Num, b.Num)
	})
}

func sortedSetupStepSpecs() []SetupStepSpec {
	setupStepSpecsMu.RLock()
	defer setupStepSpecsMu.RUnlock()
	return append([]SetupStepSpec(nil), setupStepSpecs...)
}

func init() {
	RegisterSetupStep(SetupStepSpec{Num: 1, Check: checkPasswordStep, Run: OpenPasswordEdit})
	RegisterSetupStep(SetupStepSpec{Num: 2, Check: checkStorageStep, Run: OpenStorageEdit})
	RegisterSetupStep(SetupStepSpec{Num: 3, Check: checkServerStep, Run: StartServer})
	RegisterSetupStep(SetupStepSpec{Num: 4, Check: checkBootStep, Run: ToggleStartup})

	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterTabBadge("setup", func(m *tui.Model) string {
			if steps := SetupSteps(m); steps != nil {
				return SetupBadge(steps)
			}
			return ""
		})
		m.RegisterSectionBuilder("setup", BuildSetupSection)
		m.RegisterShortcut("s", StartServer)
	})
}

// BuildSetupSection constructs the First-Time Setup section on Page 2.
func BuildSetupSection(m *tui.Model) tui.Section {
	steps := SetupSteps(m)
	return tui.NewSection(
		"setup",
		"First-Time Setup",
		SetupBadge(steps),
		"steps in order • ↑↓ move • ↵ open",
		true,
		SetupOptions(steps)...,
	)
}

// SetupOptions returns the [1]–[6] options for First-Time Setup.
func SetupOptions(steps []Step) []tui.Item {
	specs := sortedSetupStepSpecs()
	items := make([]tui.Item, 0, len(steps))
	for i, step := range steps {
		badge := step.Badge()
		num := i + 1
		var run func(*tui.Model) tea.Cmd
		if i < len(specs) {
			num = specs[i].Num
			run = specs[i].Run
		}
		items = append(items, tui.NewItem(
			num,
			step.Label,
			func(*tui.Model) string { return badge },
			run,
		))
	}
	return items
}

// SetupSteps evaluates all registered setup steps against the current snapshot and config.
func SetupSteps(m *tui.Model) []Step {
	specs := sortedSetupStepSpecs()
	steps := make([]Step, 0, len(specs))
	for _, spec := range specs {
		if spec.Check != nil {
			steps = append(steps, spec.Check(m))
		}
	}
	return steps
}

func checkPasswordStep(m *tui.Model) Step {
	s, cfg := m.Snap(), m.Cfg()
	password := Step{Label: "Set Master Password", State: StepDone, Detail: "Set"}
	switch {
	case cfg.MasterPassword == "":
		password.State, password.Detail = StepTodo, "Not set"
	case s.TSSErr == tui.ErrStalePasswordText():
		password.State, password.Detail = StepWrong, "Server uses old one · [8]"
	}
	return password
}

func checkStorageStep(m *tui.Model) Step {
	s, cfg := m.Snap(), m.Cfg()
	storage := Step{Label: "Choose Storage Folder", State: StepDone, Detail: ShortPath(cfg.StorageDir, 18)}
	switch s.StoreErr {
	case "":
	case "not set", "folder missing":
		storage.State, storage.Detail = StepTodo, capitalize(s.StoreErr)
	default:
		storage.State, storage.Detail = StepWrong, capitalize(s.StoreErr)
	}
	return storage
}

func checkServerStep(m *tui.Model) Step {
	s := m.Snap()
	server := Step{Label: "Start the Server", State: StepTodo, Detail: "Stopped"}
	switch {
	case s.CVOnline:
		server.State, server.Detail = StepDone, "Running"
	case s.Sys.Active:
		server.State, server.Detail = StepWrong, "Not responding"
	}
	return server
}

func checkBootStep(m *tui.Model) Step {
	boot := Step{Label: "Start Automatically at Boot", State: StepTodo, Detail: "Off"}
	if m.Snap().Sys.Enabled {
		boot.State, boot.Detail = StepDone, "On"
	}
	return boot
}

// SetupProgress counts the steps that need no further attention.
func SetupProgress(steps []Step) (int, int) {
	ok := 0
	for _, s := range steps {
		if s.State == StepDone || s.State == StepOptional {
			ok++
		}
	}
	return ok, len(steps)
}

// SetupBadge is the progress badge on the setup panel.
func SetupBadge(steps []Step) string {
	ok, total := SetupProgress(steps)
	text := fmt.Sprintf("● %d/%d ready", ok, total)
	if ok == total {
		return tui.StGreen.Render(text)
	}
	return tui.StAmber.Render(text)
}

// ShortPath shortens a path for a badge: the home folder becomes ~, and
// anything still too long keeps only its last component.
func ShortPath(path string, n int) string {
	if path == "" {
		return "not set"
	}
	if home := tui.GetUserHome(); home != "" && strings.HasPrefix(path, home) {
		path = "~" + strings.TrimPrefix(path, home)
	}
	if tui.Width(path) <= n {
		return path
	}
	return "…/" + filepath.Base(path)
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// OpenPasswordEdit asks for a new master password ([1]).
func OpenPasswordEdit(m *tui.Model) tea.Cmd {
	return OpenEdit(m, &EditModal{
		Key:    tui.SetPassword,
		Title:  "Set Master Password",
		Secret: true,
		Help:   "The password for the web app (any length, not empty). The running server uses it after a restart ([8] Restart Server).",
	})
}

// OpenStorageEdit asks where the files should live ([2]).
func OpenStorageEdit(m *tui.Model) tea.Cmd {
	return OpenEdit(m, &EditModal{
		Key:     tui.SetStorage,
		Title:   "Choose Storage Folder",
		Current: m.Cfg().StorageDir,
		Help:    "Where your uploaded files are kept. It is created if it does not exist. Restart the server ([8]) after changing it.",
	})
}

// StartServer starts (or repairs and starts) the service ([3]).
func StartServer(m *tui.Model) tea.Cmd {
	if m.Snap().CVOnline {
		m.SetFlash("CloudVault is already running. Use [8] Restart Server to restart it.", false, tui.FlashHint)
		return nil
	}
	return m.Do(tui.ActStart, "", "Starting CloudVault…")
}

// ToggleStartup turns start-at-boot on or off ([4]).
func ToggleStartup(m *tui.Model) tea.Cmd {
	msg := "Turning on start at boot…"
	if m.Snap().Sys.Enabled {
		msg = "Turning off start at boot…"
	}
	return m.Do(tui.ActStartup, "", msg)
}
