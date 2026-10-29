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
	if testing.Short() {
		sizes = [][2]int{{1, 1}, {40, 10}, {120, 30}}
	}
	openers := map[string]func(*btModel){
		"edit": func(m *btModel) {
			btGoto(t, m, "1")
			btPress(t, m, "enter")
		},
		"edit-error": func(m *btModel) {
			btGoto(t, m, "11")
			btPress(t, m, "enter")
			btType(t, m, "nonsense")
		},
		"confirm": func(m *btModel) {
			m.gotoView(btViewTS)
			btGoto(t, m, "5")
			btPress(t, m, "enter")
		},
		"typed": func(m *btModel) {
			btGoto(t, m, "99")
			btPress(t, m, "enter")
		},
		"typed-files": func(m *btModel) {
			btGoto(t, m, "99")
			btPress(t, m, "enter")
			btType(t, m, "uninstall")
			btPress(t, m, "enter")
		},
		"typed-error": func(m *btModel) {
			btGoto(t, m, "17")
			btPress(t, m, "enter")
			btType(t, m, "wrong")
			btPress(t, m, "enter")
		},
		"storage": func(m *btModel) {
			btGoto(t, m, "10")
			btPress(t, m, "enter")
		},
		"storage-edit": func(m *btModel) {
			btGoto(t, m, "10")
			btPress(t, m, "enter", "2", "enter")
			btType(t, m, "20GB")
		},
		"storage-warn": func(m *btModel) {
			btGoto(t, m, "10")
			btPress(t, m, "enter", "2", "enter")
			btType(t, m, "2TB")
			btPress(t, m, "enter")
		},
		"stop": func(m *btModel) {
			btPress(t, m, "ctrl+q")
		},
		"doctor": func(m *btModel) {
			m.gotoView(btViewDiag)
			btGoto(t, m, "1")
			btPress(t, m, "enter")
		},
		"errors": func(m *btModel) {
			m.gotoView(btViewDiag)
			btGoto(t, m, "3")
			btPress(t, m, "enter")
		},
		"export": func(m *btModel) {
			m.gotoView(btViewDiag)
			btGoto(t, m, "6")
			btPress(t, m, "enter")
		},
		"login-wait": func(m *btModel) {
			m.gotoView(btViewTS)
			btGoto(t, m, "2")
			btPress(t, m, "enter")
		},
		"login-qr": func(m *btModel) {
			m.gotoView(btViewTS)
			btGoto(t, m, "2")
			btPress(t, m, "enter")
			m.snap.TSS.AuthURL = "https://login.tailscale.com/a/0123456789abcdef"
		},
		"login-done": func(m *btModel) {
			m.snap.TSS.BackendState = "NeedsLogin"
			m.gotoView(btViewTS)
			btGoto(t, m, "2")
			btPress(t, m, "enter")
			m.snap.TSS.BackendState = "Running"
			m.snap.TSS.LoginName = "user@example.com"
			_, _ = m.Update(btTickMsg(btClock))
		},
		"overwrite": func(m *btModel) {
			m.snap.TSS.BackendState = "Running"
			m.gotoView(btViewTS)
			btGoto(t, m, "2")
			btPress(t, m, "enter")
		},
		"hwaccel-mode": func(m *btModel) {
			btGoto(t, m, "13")
			btPress(t, m, "enter")
		},
		"hwaccel-manual": func(m *btModel) {
			btGoto(t, m, "13")
			btPress(t, m, "enter", "2", "enter")
		},
		"upload-workers": func(m *btModel) {
			btGoto(t, m, "18")
			btPress(t, m, "enter")
		},
		"upload-workers-eval": func(m *btModel) {
			btGoto(t, m, "18")
			btPress(t, m, "enter", "1")
		},
		"section-gap": func(m *btModel) {
			btGoto(t, m, "19")
			btPress(t, m, "enter")
		},
		"section-gap-slider": func(m *btModel) {
			btGoto(t, m, "19")
			btPress(t, m, "enter", "3")
		},
		"color-theme": func(m *btModel) {
			btGoto(t, m, "20")
			btPress(t, m, "enter")
		},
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
	for _, page := range []btDashPage{btDashMonitor, btDashSetup, btDashTheme} {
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
	sec := m.section("setup")
	if !strings.Contains(ansi.Strip(sec.badge), "6/6 ready") {
		t.Errorf("healthy setup badge = %q, want 6/6 ready", ansi.Strip(sec.badge))
	}
	for i, it := range sec.items {
		b := ansi.Strip(it.badge(m))
		if !strings.HasPrefix(b, "[✓ ") {
			t.Errorf("step %d (%s) badge = %q, want [✓ ...]", i+1, it.label, b)
		}
	}
	// A stopped server, a missing folder and no password change three of them.
	f.snap.CVOnline = false
	f.snap.Sys.Active = false
	f.snap.StoreErr = "folder missing"
	f.cfg.MasterPassword = ""
	m.sync()
	sec = m.section("setup")
	if got := ansi.Strip(sec.items[0].badge(m)); got != "[✗ Not set]" {
		t.Errorf("password step = %q", got)
	}
	if got := ansi.Strip(sec.items[1].badge(m)); got != "[✗ Folder missing]" {
		t.Errorf("storage step = %q", got)
	}
	if got := ansi.Strip(sec.items[2].badge(m)); got != "[✗ Stopped]" {
		t.Errorf("server step = %q", got)
	}
	// A unit that is up but silent is a different problem from a stopped one.
	f.snap.Sys.Active = true
	m.sync()
	sec = m.section("setup")
	if got := ansi.Strip(sec.items[2].badge(m)); got != "[⚠ Not responding]" {
		t.Errorf("silent server step = %q", got)
	}
	// Switching the optional steps off counts as ready, not as unfinished.
	f.cfg.ListenAddr = "127.0.0.1:8080"
	f.cfg.TailscaleEnabled = false
	m.sync()
	sec = m.section("setup")
	if !strings.HasPrefix(ansi.Strip(sec.items[4].badge(m)), "[○ ") || !strings.HasPrefix(ansi.Strip(sec.items[5].badge(m)), "[○ ") {
		t.Errorf("optional steps = %q / %q", ansi.Strip(sec.items[4].badge(m)), ansi.Strip(sec.items[5].badge(m)))
	}
	if !strings.Contains(ansi.Strip(sec.badge), "3/6 ready") {
		t.Errorf("progress badge = %q, want 3/6 ready", ansi.Strip(sec.badge))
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
		"modal-edit":    func(m *btModel) { btGoto(t, m, "1"); btPress(t, m, "enter") },
		"modal-typed":   func(m *btModel) { btGoto(t, m, "99"); btPress(t, m, "enter") },
		"modal-stop":    func(m *btModel) { btPress(t, m, "ctrl+q") },
		"modal-doctor":  func(m *btModel) { m.gotoView(btViewDiag); btGoto(t, m, "1"); btPress(t, m, "enter") },
		"modal-errors":  func(m *btModel) { m.gotoView(btViewDiag); btGoto(t, m, "3"); btPress(t, m, "enter") },
		"modal-confirm": func(m *btModel) { m.gotoView(btViewTS); btGoto(t, m, "5"); btPress(t, m, "enter") },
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

	plainDef := ansi.Strip(strings.Join(frameDefault, "\n"))
	plainPad := ansi.Strip(strings.Join(framePadded, "\n"))
	if !strings.Contains(plainDef, "╮  ╭") {
		t.Errorf("default frame expected '╮  ╭' (2 spaces), got:\n%s", plainDef)
	}
	if !strings.Contains(plainPad, "╮    ╭") {
		t.Errorf("padded frame expected '╮    ╭' (4 spaces), got:\n%s", plainPad)
	}

	// Verify btSectionGap works as well when btSectionPadding is left at default (2).
	btSectionPadding = 2
	btSectionGap = 0
	frameZero := btFrameOf(t, m, 100, 20)
	btAssertFrame(t, frameZero, 100, 20, "dash monitor gap 0")
	plainZero := ansi.Strip(strings.Join(frameZero, "\n"))
	if !strings.Contains(plainZero, "╮╭") {
		t.Errorf("zero-gap frame expected '╮╭' (0 spaces), got:\n%s", plainZero)
	}

	// Verify Page 2 (First-Time Setup + Quick Actions & Settings) also respects the gap between Quick Actions and Settings.
	m.dashPage = btDashSetup
	btSectionPadding = 4
	btSectionGap = 4
	frameActionsPadded := btFrameOf(t, m, 100, 20)
	btAssertFrame(t, frameActionsPadded, 100, 20, "dash setup actions gap 4")
	plainAct := ansi.Strip(strings.Join(frameActionsPadded, "\n"))
	if !strings.Contains(plainAct, "╮    ╭") {
		t.Errorf("setup/actions frame expected '╮    ╭' (4 spaces) between bottom panels, got:\n%s", plainAct)
	}
}

func TestBTPageSectionLayouts1To4(t *testing.T) {
	origPad, origGap := btSectionPadding, btSectionGap
	t.Cleanup(func() {
		btSectionPadding = origPad
		btSectionGap = origGap
	})
	btSectionPadding = 2
	btSectionGap = 2

	m, _ := newBTTest(t, true)
	makeSec := func(id, title string, num int) btSection {
		return btSection{
			id:    id,
			title: title,
			items: []btItem{
				{num: num, label: "Opt " + title, badge: func(*btModel) string { return "[ok]" }},
			},
		}
	}

	s1 := makeSec("s1", "SecAlpha", 1)
	s2 := makeSec("s2", "SecBeta", 2)
	s3 := makeSec("s3", "SecGamma", 3)
	s4 := makeSec("s4", "SecDelta", 4)

	// 1 section: full width
	lines1 := m.renderPageSections([]btSection{s1}, LayoutAuto, 100, 16)
	btAssertFrame(t, lines1, 100, 16, "1 section")
	if !strings.Contains(ansi.Strip(strings.Join(lines1, "\n")), "SecAlpha") {
		t.Fatal("expected SecAlpha in 1-section render")
	}

	// 2 sections: side-by-side vs stacked rows
	lines2Cols := m.renderPageSections([]btSection{s1, s2}, LayoutColumns, 100, 16)
	btAssertFrame(t, lines2Cols, 100, 16, "2 sections columns")
	top2Cols := ansi.Strip(lines2Cols[0])
	if !strings.Contains(top2Cols, "SecAlpha") || !strings.Contains(top2Cols, "SecBeta") {
		t.Fatalf("expected both SecAlpha and SecBeta on top border in LayoutColumns, got: %q", top2Cols)
	}

	lines2Rows := m.renderPageSections([]btSection{s1, s2}, LayoutRows, 100, 16)
	btAssertFrame(t, lines2Rows, 100, 16, "2 sections rows")
	top2Rows := ansi.Strip(lines2Rows[0])
	if !strings.Contains(top2Rows, "SecAlpha") || strings.Contains(top2Rows, "SecBeta") {
		t.Fatalf("expected only SecAlpha on top border in LayoutRows, got: %q", top2Rows)
	}

	// 3 sections: LayoutColumns (3 side-by-side), LayoutRows (3 stacked), Layout1Top2Bottom, Layout2Top1Bottom
	secs3 := []btSection{s1, s2, s3}

	lines3Cols := m.renderPageSections(secs3, LayoutColumns, 120, 16)
	btAssertFrame(t, lines3Cols, 120, 16, "3 sections columns")
	top3Cols := ansi.Strip(lines3Cols[0])
	if !strings.Contains(top3Cols, "SecAlpha") || !strings.Contains(top3Cols, "SecBeta") || !strings.Contains(top3Cols, "SecGamma") {
		t.Fatalf("expected all 3 sections on top border in 3-col layout, got: %q", top3Cols)
	}

	lines3Rows := m.renderPageSections(secs3, LayoutRows, 120, 18)
	btAssertFrame(t, lines3Rows, 120, 18, "3 sections rows")
	top3Rows := ansi.Strip(lines3Rows[0])
	if !strings.Contains(top3Rows, "SecAlpha") || strings.Contains(top3Rows, "SecBeta") {
		t.Fatalf("expected only SecAlpha on row 0 in 3-row layout, got: %q", top3Rows)
	}

	lines3Top1Bot2 := m.renderPageSections(secs3, Layout1Top2Bottom, 100, 16)
	btAssertFrame(t, lines3Top1Bot2, 100, 16, "3 sections 1-top 2-bottom")
	top1Bot2Row0 := ansi.Strip(lines3Top1Bot2[0])
	if !strings.Contains(top1Bot2Row0, "SecAlpha") || strings.Contains(top1Bot2Row0, "SecBeta") {
		t.Fatalf("expected only SecAlpha on top border in Layout1Top2Bottom, got: %q", top1Bot2Row0)
	}
	joined1Top2Bot := ansi.Strip(strings.Join(lines3Top1Bot2, "\n"))
	if !strings.Contains(joined1Top2Bot, "SecBeta") || !strings.Contains(joined1Top2Bot, "SecGamma") {
		t.Fatalf("expected SecBeta and SecGamma in Layout1Top2Bottom")
	}

	lines3Top2Bot1 := m.renderPageSections(secs3, Layout2Top1Bottom, 100, 16)
	btAssertFrame(t, lines3Top2Bot1, 100, 16, "3 sections 2-top 1-bottom")
	top2Bot1Row0 := ansi.Strip(lines3Top2Bot1[0])
	if !strings.Contains(top2Bot1Row0, "SecAlpha") || !strings.Contains(top2Bot1Row0, "SecBeta") || strings.Contains(top2Bot1Row0, "SecGamma") {
		t.Fatalf("expected SecAlpha and SecBeta (not SecGamma) on top border in Layout2Top1Bottom, got: %q", top2Bot1Row0)
	}

	// 4 sections: LayoutGrid2x2, LayoutColumns, LayoutRows
	secs4 := []btSection{s1, s2, s3, s4}

	lines4Grid := m.renderPageSections(secs4, LayoutGrid2x2, 100, 16)
	btAssertFrame(t, lines4Grid, 100, 16, "4 sections 2x2 grid")
	gridRow0 := ansi.Strip(lines4Grid[0])
	if !strings.Contains(gridRow0, "SecAlpha") || !strings.Contains(gridRow0, "SecBeta") || strings.Contains(gridRow0, "SecGamma") {
		t.Fatalf("expected SecAlpha and SecBeta on top row of 2x2 grid, got: %q", gridRow0)
	}

	lines4Cols := m.renderPageSections(secs4, LayoutColumns, 120, 16)
	btAssertFrame(t, lines4Cols, 120, 16, "4 sections columns")
	cols4Row0 := ansi.Strip(lines4Cols[0])
	for _, name := range []string{"SecAlpha", "SecBeta", "SecGamma", "SecDelta"} {
		if !strings.Contains(cols4Row0, name) {
			t.Fatalf("expected %s on row 0 in 4-col layout, got: %q", name, cols4Row0)
		}
	}

	lines4Rows := m.renderPageSections(secs4, LayoutRows, 100, 20)
	btAssertFrame(t, lines4Rows, 100, 20, "4 sections rows")
}

func TestBTRegisterAddonExtendsSection(t *testing.T) {
	m, _ := newBTTest(t, true)
	triggered := false
	m.registerAddon("theme", btItem{
		num:   21,
		label: "Custom Accent Plugin",
		badge: func(*btModel) string { return stGreen.Render("[Plugin]") },
		run: func(m *btModel) tea.Cmd {
			triggered = true
			return nil
		},
	})

	sec := m.section("theme")
	if len(sec.items) != 3 {
		t.Fatalf("themeSection items = %d, want 3", len(sec.items))
	}
	if !strings.Contains(ansi.Strip(sec.badge), "[3 options]") {
		t.Fatalf("themeSection badge = %q, want [3 options]", ansi.Strip(sec.badge))
	}

	// Typing "21" then Enter from anywhere on the dashboard jumps to Theme and activates the add-on.
	btPress(t, m, "2", "1", "enter")
	if m.dashPage != btDashTheme {
		t.Fatalf("dashPage = %v, want btDashTheme", m.dashPage)
	}
	if !triggered {
		t.Fatal("expected add-on option [21] run callback to be triggered on Enter")
	}
}

func TestBTRunTaskAndDynamicBackendActions(t *testing.T) {
	m, _ := newBTTest(t, true)

	// Test RegisterBackendAction
	actionRan := false
	RegisterBackendAction("custom_check", func(cfg *Config, arg string) (string, error) {
		actionRan = true
		return "Found 42 items in storage.", nil
	})

	// Invoke via m.DoDirect
	cmd := m.DoDirect("custom_check", "")
	if cmd == nil {
		t.Fatal("DoDirect returned nil cmd")
	}
	msg := cmd()
	res, ok := msg.(btResultMsg)
	if !ok {
		t.Fatalf("cmd returned %T, want btResultMsg", msg)
	}
	if !actionRan {
		t.Fatal("custom action handler was not executed")
	}
	if res.text != "Found 42 items in storage." {
		t.Errorf("res.text = %q, want 'Found 42 items in storage.'", res.text)
	}

	// Test RunTask
	taskRan := false
	taskCmd := m.RunTask("task_check", "Analyzing files…", func(cfg Config) (string, error) {
		taskRan = true
		return "Task complete: 100% healthy", nil
	})
	if taskCmd == nil {
		t.Fatal("RunTask returned nil cmd")
	}
	taskMsg := taskCmd()
	taskRes, ok := taskMsg.(btResultMsg)
	if !ok {
		t.Fatalf("taskCmd returned %T, want btResultMsg", taskMsg)
	}
	if !taskRan {
		t.Fatal("task function was not executed")
	}
	if taskRes.text != "Task complete: 100% healthy" {
		t.Errorf("taskRes.text = %q, want %q", taskRes.text, "Task complete: 100% healthy")
	}
}

func TestDashHeaderDisplaysCores(t *testing.T) {
	m, _ := newBTTest(t, true)
	m.snap.Met.OSName = "Linux"
	m.snap.Met.Cores = 16
	header := m.dashHeader(120)
	if !strings.Contains(header, "Linux (16 Cores)") {
		t.Errorf("dashHeader does not contain 'Linux (16 Cores)': %s", header)
	}

	// Floor at 1 when Cores is 0 or negative
	m.snap.Met.Cores = 0
	header = m.dashHeader(120)
	if !strings.Contains(header, "Linux (1 Cores)") {
		t.Errorf("dashHeader does not clamp Cores to 1: %s", header)
	}
}
