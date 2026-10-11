package main

// First-Time Setup: the six things a new install needs, in the order they are
// best done, each reporting its own state from the latest snapshot.
//
// Two of the six are deliberately optional - a server only this computer uses
// needs neither a firewall hole nor Tailscale - so "ready" counts those as
// satisfied when they are switched off on purpose.

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
)

// btStepState is how far one setup step has got.
type btStepState int

const (
	btStepDone     btStepState = iota // finished
	btStepTodo                        // still to do
	btStepWrong                       // done, but something is off
	btStepOptional                    // deliberately not used
)

// btStep is one setup step with its current state.
type btStep struct {
	label  string
	state  btStepState
	detail string
}

// badge is the step's state as it appears next to its menu row.
func (s btStep) badge() string {
	switch s.state {
	case btStepDone:
		return stGreen.Render("[✓ " + s.detail + "]")
	case btStepWrong:
		return stRed.Render("[⚠ " + s.detail + "]")
	case btStepOptional:
		return stMuted.Render("[○ " + s.detail + "]")
	default:
		return stRed.Render("[✗ " + s.detail + "]")
	}
}

// btSetupSteps reads the six steps out of the snapshot and the config.
func (m *btModel) btSetupSteps() []btStep {
	s, cfg := m.snap, m.cfg
	port := listenPort(cfg.ListenAddr)

	password := btStep{label: "Set Master Password", state: btStepDone, detail: "Set"}
	switch {
	case cfg.MasterPassword == "":
		password.state, password.detail = btStepTodo, "Not set"
	case s.TSSErr == errStalePassword.Error():
		password.state, password.detail = btStepWrong, "Server uses old one · [8]"
	}

	storage := btStep{label: "Choose Storage Folder", state: btStepDone, detail: btShortPath(cfg.StorageDir, 18)}
	switch s.StoreErr {
	case "":
	case "not set", "folder missing":
		storage.state, storage.detail = btStepTodo, btCapitalize(s.StoreErr)
	default:
		storage.state, storage.detail = btStepWrong, btCapitalize(s.StoreErr)
	}

	server := btStep{label: "Start the Server", state: btStepTodo, detail: "Stopped"}
	switch {
	case s.CVOnline:
		server.state, server.detail = btStepDone, "Running"
	case s.Sys.Active:
		// The unit is up but nothing answers on the port.
		server.state, server.detail = btStepWrong, "Not responding"
	}

	boot := btStep{label: "Start Automatically at Boot", state: btStepTodo, detail: "Off"}
	if s.Sys.Enabled {
		boot.state, boot.detail = btStepDone, "On"
	}

	lan := btStep{label: "Local Network Access", state: btStepDone, detail: "Port " + port + " open"}
	switch {
	case !listensOnNetwork(cfg.ListenAddr):
		lan.state, lan.detail = btStepOptional, "This PC only"
	case s.FW.Installed && s.FW.Enabled && len(s.FW.Allowed) == 0:
		lan.state, lan.detail = btStepWrong, "Firewall blocks "+port
	}

	remote := btStep{label: "Remote Access (Tailscale)", state: btStepDone, detail: "Connected"}
	switch {
	case !cfg.TailscaleEnabled:
		remote.state, remote.detail = btStepOptional, "Off · optional"
	case s.TSSErr != "" && !s.CVOnline:
		remote.state, remote.detail = btStepTodo, "Start server first"
	case s.TSS.LoginActive || s.TSS.AuthURL != "":
		remote.state, remote.detail = btStepTodo, "Approve login"
	case !s.TSS.loggedIn() && !s.TS.Connected:
		remote.state, remote.detail = btStepTodo, "Log in needed"
	case cfg.TailscaleHTTPS && !s.TS.ServeActive:
		remote.state, remote.detail = btStepWrong, "HTTPS not active"
	}

	return []btStep{password, storage, server, boot, lan, remote}
}

// btSetupProgress counts the steps that need no further attention. A step
// switched off on purpose counts as ready, so a local-only server can still
// reach 6/6.
func btSetupProgress(steps []btStep) (int, int) {
	ok := 0
	for _, s := range steps {
		if s.state == btStepDone || s.state == btStepOptional {
			ok++
		}
	}
	return ok, len(steps)
}

// btSetupBadge is the progress badge on the setup panel.
func btSetupBadge(steps []btStep) string {
	ok, total := btSetupProgress(steps)
	text := fmt.Sprintf("● %d/%d ready", ok, total)
	if ok == total {
		return stGreen.Render(text)
	}
	return stAmber.Render(text)
}

// btShortPath shortens a path for a badge: the home folder becomes ~, and
// anything still too long keeps only its last component.
func btShortPath(path string, n int) string {
	if path == "" {
		return "not set"
	}
	if home := getUserHome(); home != "" && strings.HasPrefix(path, home) {
		path = "~" + strings.TrimPrefix(path, home)
	}
	if btWidth(path) <= n {
		return path
	}
	return "…/" + filepath.Base(path)
}

// btCapitalize upper-cases the first letter of a short status phrase.
func btCapitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}
