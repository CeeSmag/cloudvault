package tui

// Rendering invariants.
//
// The dashboard has one hard promise: whatever the terminal size, whatever
// the data, the frame is exactly as many rows as the terminal has and every
// row is exactly as wide. These tests hold it to that at every width from 1
// to 140, on every page, with every pop-up open, and with names full of CJK
// and emoji - the things that break width arithmetic.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// btAllViews is every page the dashboard has.
var btAllViews = []btView{btViewDash, btViewNet, btViewTS, btViewDiag, btViewLogs, btViewStreams}

var btViewNames = map[btView]string{
	btViewDash: "dash", btViewNet: "net", btViewTS: "tailscale",
	btViewDiag: "diag", btViewLogs: "logs", btViewStreams: "streams",
}

// btAssertFrame checks the frame's shape.
func btAssertFrame(t *testing.T, frame []string, cols, rows int, what string) {
	t.Helper()
	if len(frame) != rows {
		t.Fatalf("%s: %d rows, want %d", what, len(frame), rows)
	}
	for i, line := range frame {
		if got := btWidth(line); got != cols {
			t.Fatalf("%s: row %d is %d cells, want %d: %q", what, i, got, cols, ansi.Strip(line))
		}
		if strings.ContainsAny(line, "\n\r") {
			t.Fatalf("%s: row %d contains a line break", what, i)
		}
	}
}

// btWidths is the set of widths to sweep. The short run keeps the boundaries
// and samples the rest, because the full cross-product is slow under -race.
func btWidths(t *testing.T) []int {
	boundaries := []int{1, 2, 39, 40, 41, 59, 60, 75, 76, 79, 80, 81, 99, 100, 101, 120, 140}
	if testing.Short() {
		return boundaries
	}
	var out []int
	for w := 1; w <= 140; w++ {
		out = append(out, w)
	}
	return out
}

func TestBTEveryWidthAndHeightRenders(t *testing.T) {
	heights := []int{1, 2, 9, 10, 14, 20, 24, 30, 45}
	for _, populated := range []bool{false, true} {
		m, _ := newBTTest(t, populated)
		for _, view := range btAllViews {
			m.gotoView(view)
			for _, cols := range btWidths(t) {
				for _, rows := range heights {
					what := fmt.Sprintf("%s %dx%d populated=%t", btViewNames[view], cols, rows, populated)
					btAssertFrame(t, btFrameOf(t, m, cols, rows), cols, rows, what)
				}
			}
		}
	}
}

func TestBTEveryModalFitsEverySize(t *testing.T) {
	sizes := [][2]int{{1, 1}, {39, 9}, {40, 10}, {60, 16}, {75, 24}, {80, 24}, {100, 24}, {120, 30}, {160, 50}, {250, 80}}
	openers := map[string]func(*btModel){
		"edit":        func(m *btModel) { m.openPasswordEdit() },
		"edit-error":  func(m *btModel) { m.openPasswordEdit(); m.edit.err = "that is not a valid value" },
		"confirm":     func(m *btModel) { m.confirmResetNode() },
		"typed":       func(m *btModel) { m.openUninstall() },
		"typed-files": func(m *btModel) { m.askKeepFiles() },
		"typed-error": func(m *btModel) {
			m.openResetAll()
			m.typed.err = "Type the word reset exactly, or press Esc to cancel."
		},
		"storage":      func(m *btModel) { m.openStorageSettings() },
		"storage-edit": func(m *btModel) { m.openStorageLimitEdit("20GB") },
		"storage-warn": func(m *btModel) { m.openStorageLimitEdit("2TB"); m.submitStorageLimit("2TB") },
		"stop":         func(m *btModel) { m.openStop() },
		"doctor":       func(m *btModel) { m.openInfo(btModalDoctor) },
		"errors":       func(m *btModel) { m.openInfo(btModalErrors) },
		"export":       func(m *btModel) { m.modal = btModalExport },
		"login-wait":   func(m *btModel) { m.modal, m.login = btModalLogin, &btLogin{requested: true, startedAt: btClock} },
		"login-qr": func(m *btModel) {
			m.modal, m.login = btModalLogin, &btLogin{requested: true, startedAt: btClock}
			m.snap.TSS.AuthURL = "https://login.tailscale.com/a/0123456789abcdef"
		},
		"login-done": func(m *btModel) {
			m.modal, m.login = btModalLogin, &btLogin{requested: true, sawOut: true, doneAt: btClock, startedAt: btClock}
		},
		"overwrite":           func(m *btModel) { m.askOverwrite(func(*btModel) tea.Cmd { return nil }) },
		"hwaccel-mode":        func(m *btModel) { m.openHwAccel() },
		"hwaccel-manual":      func(m *btModel) { m.openHwAccel(); m.hwAccel.step = 1 },
		"upload-workers":      func(m *btModel) { m.openUploadWorkers() },
		"upload-workers-eval": func(m *btModel) { m.openUploadWorkers(); m.uploadWorkers.step = 1 },
		"section-gap":         func(m *btModel) { m.openSectionGap() },
	}
	for name, open := range openers {
		for _, populated := range []bool{false, true} {
			for _, size := range sizes {
				m, _ := newBTTest(t, populated)
				open(m)
				what := fmt.Sprintf("%s %dx%d populated=%t", name, size[0], size[1], populated)
				btAssertFrame(t, btFrameOf(t, m, size[0], size[1]), size[0], size[1], what)
			}
		}
	}
}

func TestBTDashboardKeepsItsElements(t *testing.T) {
	m, _ := newBTTest(t, true)
	var sb strings.Builder
	for _, page := range []btDashPage{btDashMonitor, btDashSetup, btDashActions, btDashTheme} {
		m.dashPage = page
		sb.WriteString(btPlain(t, m, 160, 50))
		sb.WriteString("\n")
	}
	plain := sb.String()
	want := []string{
		"CloudVault v" + Version, "test-host-名前", "Example Linux 1.0", "Load: 1.23", "15:04:05",
		"CloudVault System", "● ONLINE", "cloudvault.service",
		"CPU", "RAM", "Disk", "Storage", "Net", "Daemon", "Uptime", "PID 4242",
		"Tailscale Mesh & Proxy", "● CONNECTED", "wireguard mesh",
		"IP Addr", "Endpoint", "Proxy", "Peers", "SSL Cert", "Traffic", "Status",
		"服务器-节点", "phone 📱", "https://cloudvault.example.ts.net",
		"First-Time Setup", "6/6 ready",
		"Set Master Password", "Choose Storage Folder", "Start the Server",
		"Start Automatically at Boot", "Local Network Access", "Remote Access (Tailscale)",
		"Quick Actions", "Settings", "Theme",
		"Open Web App", "Restart Server", "Stop Server",
		"Keep Deleted Files", "Trash", "Video Transcoding", "Junk File Filter", "Diagnostics & Logs", "Reset All Settings", "Uninstall CloudVault",
		"Section Gap", "[19]", "[2 spaces]",
		"[1]", "[7]", "[12]", "[13]", "[14]", "[16]", "[17]", "[99]", "[Auto - AMD iGPU]", "[ON]", "[Caution]", "[Danger]", "[30 days]",
		"LIVE 1s", "[q] Quit", "[Ctrl+Q] Stop & Exit", "❯",
	}
	for _, w := range want {
		if !strings.Contains(plain, w) {
			t.Errorf("the dashboard no longer shows %q", w)
		}
	}
}

func TestBTFooterAlwaysKeepsQuit(t *testing.T) {
	m, _ := newBTTest(t, true)
	for cols := 40; cols <= 160; cols++ {
		plain := btPlain(t, m, cols, 24)
		rows := strings.Split(plain, "\n")
		footer := rows[len(rows)-1]
		if !strings.Contains(footer, "[q] Quit") {
			t.Fatalf("width %d dropped the quit hint: %q", cols, footer)
		}
	}
}

func TestBTSubPagesAlwaysKeepBack(t *testing.T) {
	m, _ := newBTTest(t, true)
	for _, view := range []btView{btViewNet, btViewTS, btViewDiag} {
		m.gotoView(view)
		for cols := 40; cols <= 160; cols += 7 {
			plain := btPlain(t, m, cols, 24)
			rows := strings.Split(plain, "\n")
			if footer := rows[len(rows)-1]; !strings.Contains(footer, "Back") {
				t.Fatalf("%s at width %d has no way back: %q", btViewNames[view], cols, footer)
			}
		}
	}
}

func TestBTTooSmallSaysSo(t *testing.T) {
	m, _ := newBTTest(t, true)
	plain := btPlain(t, m, 39, 9)
	for _, want := range []string{"Terminal too small", "39x9, need 40x10", "q quits"} {
		if !strings.Contains(plain, want) {
			t.Errorf("notice missing %q: %q", want, plain)
		}
	}
}

func TestBTSetupStepsFollowTheSnapshot(t *testing.T) {
	m, f := newBTTest(t, true)
	steps := m.btSetupSteps()
	for i, s := range steps {
		if s.state != btStepDone {
			t.Errorf("step %d (%s) = %v, want done on a healthy system", i+1, s.label, s.state)
		}
	}
	// A stopped server, a missing folder and no password change three of them.
	f.snap.CVOnline = false
	f.snap.Sys.Active = false
	f.snap.StoreErr = "folder missing"
	f.cfg.MasterPassword = ""
	m.sync()
	steps = m.btSetupSteps()
	if steps[0].state != btStepTodo || steps[0].detail != "Not set" {
		t.Errorf("password step = %+v", steps[0])
	}
	if steps[1].state != btStepTodo || steps[1].detail != "Folder missing" {
		t.Errorf("storage step = %+v", steps[1])
	}
	if steps[2].state != btStepTodo || steps[2].detail != "Stopped" {
		t.Errorf("server step = %+v", steps[2])
	}
	// A unit that is up but silent is a different problem from a stopped one.
	f.snap.Sys.Active = true
	m.sync()
	if got := m.btSetupSteps()[2]; got.state != btStepWrong || got.detail != "Not responding" {
		t.Errorf("silent server step = %+v", got)
	}
	// Switching the optional steps off counts as ready, not as unfinished.
	f.cfg.ListenAddr = "127.0.0.1:8080"
	f.cfg.TailscaleEnabled = false
	m.sync()
	steps = m.btSetupSteps()
	if steps[4].state != btStepOptional || steps[5].state != btStepOptional {
		t.Errorf("optional steps = %+v / %+v", steps[4], steps[5])
	}
	ok, total := btSetupProgress(steps)
	if total != 6 || ok != 3 {
		t.Errorf("progress = %d/%d", ok, total)
	}
}

func TestBTEachPageAsksForTheProbesItNeeds(t *testing.T) {
	cases := map[btView]string{
		btViewDash:    "wantdiag:false,false",
		btViewNet:     "wantdiag:false,false",
		btViewTS:      "wantdiag:false,false",
		btViewDiag:    "wantdiag:true,false",
		btViewLogs:    "wantdiag:true,true",
		btViewStreams: "wantdiag:true,false",
	}
	for view, want := range cases {
		m, f := newBTTest(t, true)
		f.reset()
		m.setView(view)
		if !f.has(want) {
			t.Errorf("%s did not ask for %q (got %v)", btViewNames[view], want, f.calls)
		}
	}
}

// TestBTWriteSnapshots writes plain-text frames to a folder so the new
// dashboard can be compared with the old one by eye. It only runs when
// CLOUDVAULT_SNAPSHOT_DIR is set.
func TestBTWriteSnapshots(t *testing.T) {
	dir := os.Getenv("CLOUDVAULT_SNAPSHOT_DIR")
	if dir == "" {
		t.Skip("set CLOUDVAULT_SNAPSHOT_DIR to write dashboard snapshots")
	}
	sizes := [][2]int{{80, 24}, {120, 32}, {100, 24}, {60, 16}, {40, 10}, {160, 50}}
	for _, view := range btAllViews {
		for _, size := range sizes {
			m, _ := newBTTest(t, true)
			m.gotoView(view)
			name := fmt.Sprintf("bt-%s-%dx%d.txt", btViewNames[view], size[0], size[1])
			body := btPlain(t, m, size[0], size[1])
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body+"\n"), 0o644); err != nil {
				t.Fatalf("write %s: %v", name, err)
			}
		}
	}
	for name, open := range map[string]func(*btModel){
		"modal-edit":    func(m *btModel) { m.openPasswordEdit() },
		"modal-typed":   func(m *btModel) { m.openUninstall() },
		"modal-stop":    func(m *btModel) { m.openStop() },
		"modal-doctor":  func(m *btModel) { m.openInfo(btModalDoctor) },
		"modal-errors":  func(m *btModel) { m.openInfo(btModalErrors) },
		"modal-confirm": func(m *btModel) { m.confirmResetNode() },
	} {
		m, _ := newBTTest(t, true)
		open(m)
		body := btPlain(t, m, 120, 32)
		if err := os.WriteFile(filepath.Join(dir, "bt-"+name+".txt"), []byte(body+"\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
}

func TestBTEndpointNeverTurnsAnExplanationIntoAURL(t *testing.T) {
	// The collector puts human text in MagicDNS when there is no name yet,
	// and "https://Set up with [6] Remote Access" is not a link.
	for _, placeholder := range []string{"Not configured", "Not enabled", "Set up with [6] Remote Access"} {
		m, f := newBTTest(t, true)
		f.snap.TS.ServeURL = ""
		f.snap.TS.MagicDNS = placeholder
		m.sync()
		plain := btPlain(t, m, 160, 50)
		if strings.Contains(plain, "https://"+placeholder[:6]) {
			t.Errorf("%q was turned into a URL: %q", placeholder, plain)
		}
		if !strings.Contains(plain, placeholder[:6]) {
			t.Errorf("%q was dropped instead of shown", placeholder)
		}
	}
	// A real name still becomes one.
	m, f := newBTTest(t, true)
	f.snap.TS.ServeURL = ""
	f.snap.TS.MagicDNS = "cloudvault.example.ts.net"
	m.sync()
	if !strings.Contains(btPlain(t, m, 160, 50), "https://cloudvault.example.ts.net (offline)") {
		t.Error("an offline name is not shown as a link")
	}
}

func TestBTBadgesStayNextToTheirLabels(t *testing.T) {
	// A state badge belongs to the entry next to it, so it is placed one
	// space after the longest label in the list rather than at the panel's
	// right-hand edge, which on a wide terminal is half a screen away.
	m, _ := newBTTest(t, true)
	m.dashPage = btDashSetup
	rows := strings.Split(btPlain(t, m, 120, 32), "\n")
	labels := []string{
		"Set Master Password", "Choose Storage Folder", "Start the Server",
		"Start Automatically at Boot", "Local Network Access", "Remote Access (Tailscale)",
	}
	column := -1
	for _, label := range labels {
		row := ""
		for _, line := range rows {
			if strings.Contains(line, label) {
				row = line
				break
			}
		}
		if row == "" {
			t.Fatalf("%q is not on the dashboard", label)
		}
		at := strings.Index(row, "[✓")
		if at < 0 {
			at = strings.Index(row, "[○")
		}
		if at < 0 {
			t.Fatalf("%q has no state badge: %q", label, row)
		}
		// Measure in terminal cells, not bytes: the cursor mark and the tick
		// are multi-byte, so byte offsets would differ per row.
		at = btWidth(row[:at])
		switch {
		case column < 0:
			column = at
		case at != column:
			t.Errorf("%q has its badge at column %d, the others at %d", label, at, column)
		}
	}
	// The longest of those labels ends around column 34, so anything past
	// the low 40s means the badge drifted away from the text again.
	if column > 42 {
		t.Errorf("the badge column is %d, too far from the labels", column)
	}
}

func TestBTSectionPaddingControlsGapBetweenPanels(t *testing.T) {
	origPad, origGap := btSectionPadding, btSectionGap
	t.Cleanup(func() {
		btSectionPadding = origPad
		btSectionGap = origGap
	})

	m, _ := newBTTest(t, true)
	m.dashPage = btDashMonitor

	// Verify default padding of 2 gives a 2-space gap between left and right panel borders.
	btSectionPadding = 2
	btSectionGap = 2
	frameDefault := btFrameOf(t, m, 100, 20)
	btAssertFrame(t, frameDefault, 100, 20, "dash monitor default gap")

	// Set padding to 4.
	btSectionPadding = 4
	framePadded := btFrameOf(t, m, 100, 20)
	btAssertFrame(t, framePadded, 100, 20, "dash monitor gap 4")

	plainDef := ansi.Strip(frameDefault[2])
	plainPad := ansi.Strip(framePadded[2])
	if !strings.Contains(plainDef, "╮  ╭") {
		t.Errorf("default frame line 2 expected '╮  ╭' (2 spaces), got: %q", plainDef)
	}
	if !strings.Contains(plainPad, "╮    ╭") {
		t.Errorf("padded frame line 2 expected '╮    ╭' (4 spaces), got: %q", plainPad)
	}

	// Verify btSectionGap works as well when btSectionPadding is left at default (2).
	btSectionPadding = 2
	btSectionGap = 0
	frameZero := btFrameOf(t, m, 100, 20)
	btAssertFrame(t, frameZero, 100, 20, "dash monitor gap 0")
	plainZero := ansi.Strip(frameZero[2])
	if !strings.Contains(plainZero, "╮╭") {
		t.Errorf("zero-gap frame line 2 expected '╮╭' (0 spaces), got: %q", plainZero)
	}

	// Verify Page 3 (Quick Actions & Settings) also respects the gap.
	m.dashPage = btDashActions
	btSectionPadding = 4
	btSectionGap = 4
	frameActionsPadded := btFrameOf(t, m, 100, 20)
	btAssertFrame(t, frameActionsPadded, 100, 20, "dash actions gap 4")
	plainAct := ansi.Strip(frameActionsPadded[2])
	if !strings.Contains(plainAct, "╮    ╭") {
		t.Errorf("actions frame line 2 expected '╮    ╭' (4 spaces), got: %q", plainAct)
	}
}
