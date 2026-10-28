package addons

// First-Time Setup add-on: the six steps a new install needs, in the order
// they are best done, each reporting its own state from the latest snapshot.

import (
	"fmt"
	"path/filepath"
	"strings"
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
	openers := []func(*tui.Model) tea.Cmd{
		OpenPasswordEdit,
		OpenStorageEdit,
		StartServer,
		ToggleStartup,
		func(m *tui.Model) tea.Cmd { m.SetView(tui.ViewNet); return nil },
		func(m *tui.Model) tea.Cmd { m.SetView(tui.ViewTS); return nil },
	}
	items := make([]tui.Item, 0, len(steps))
	for i, step := range steps {
		badge := step.Badge()
		items = append(items, tui.NewItem(
			i+1,
			step.Label,
			func(*tui.Model) string { return badge },
			openers[i],
		))
	}
	return items
}

// SetupSteps reads the six steps out of the snapshot and the config.
func SetupSteps(m *tui.Model) []Step {
	s, cfg := m.Snap(), m.Cfg()
	port := tui.ListenPort(cfg.ListenAddr)

	password := Step{Label: "Set Master Password", State: StepDone, Detail: "Set"}
	switch {
	case cfg.MasterPassword == "":
		password.State, password.Detail = StepTodo, "Not set"
	case s.TSSErr == tui.ErrStalePasswordText():
		password.State, password.Detail = StepWrong, "Server uses old one · [8]"
	}

	storage := Step{Label: "Choose Storage Folder", State: StepDone, Detail: ShortPath(cfg.StorageDir, 18)}
	switch s.StoreErr {
	case "":
	case "not set", "folder missing":
		storage.State, storage.Detail = StepTodo, capitalize(s.StoreErr)
	default:
		storage.State, storage.Detail = StepWrong, capitalize(s.StoreErr)
	}

	server := Step{Label: "Start the Server", State: StepTodo, Detail: "Stopped"}
	switch {
	case s.CVOnline:
		server.State, server.Detail = StepDone, "Running"
	case s.Sys.Active:
		server.State, server.Detail = StepWrong, "Not responding"
	}

	boot := Step{Label: "Start Automatically at Boot", State: StepTodo, Detail: "Off"}
	if s.Sys.Enabled {
		boot.State, boot.Detail = StepDone, "On"
	}

	lan := Step{Label: "Local Network Access", State: StepDone, Detail: "Port " + port + " open"}
	switch {
	case !tui.ListensOnNetwork(cfg.ListenAddr):
		lan.State, lan.Detail = StepOptional, "This PC only"
	case s.FW.Installed && s.FW.Enabled && len(s.FW.Allowed) == 0:
		lan.State, lan.Detail = StepWrong, "Firewall blocks "+port
	}

	remote := Step{Label: "Remote Access (Tailscale)", State: StepDone, Detail: "Connected"}
	switch {
	case !cfg.TailscaleEnabled:
		remote.State, remote.Detail = StepOptional, "Off · optional"
	case s.TSSErr != "" && !s.CVOnline:
		remote.State, remote.Detail = StepTodo, "Start server first"
	case s.TSS.LoginActive || s.TSS.AuthURL != "":
		remote.State, remote.Detail = StepTodo, "Approve login"
	case !s.TSS.LoggedIn() && !s.TS.Connected:
		remote.State, remote.Detail = StepTodo, "Log in needed"
	case cfg.TailscaleHTTPS && !s.TS.ServeActive:
		remote.State, remote.Detail = StepWrong, "HTTPS not active"
	}

	return []Step{password, storage, server, boot, lan, remote}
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
		Help:    "Folder where CloudVault keeps the files, e.g. ~/VaultStorage. Existing files are not moved.",
	})
}

// StartServer starts the service, or explains that it is already up ([3]).
func StartServer(m *tui.Model) tea.Cmd {
	if m.Snap().CVOnline {
		m.SetFlash("The server is already running. [8] restarts it, [9] stops it.", false, tui.FlashHint)
		return nil
	}
	return m.Do(tui.ActStart, "", "Starting CloudVault…")
}

// ToggleStartup turns start-at-boot on or off ([4]).
func ToggleStartup(m *tui.Model) tea.Cmd {
	return m.Do(tui.ActStartup, "", "Changing start at boot…")
}
