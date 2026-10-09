package main

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testSizes are the terminal sizes every view and modal must fit exactly.
var testSizes = [][2]int{
	{1, 1}, {39, 9}, {40, 10}, {60, 16}, {80, 24}, {100, 24}, {120, 30}, {160, 50}, {250, 80},
}

// assertFrame checks the frame is exactly rows lines of exactly cols columns.
func assertFrame(t *testing.T, name string, lines []string, cols, rows int) {
	t.Helper()
	if len(lines) != rows {
		t.Fatalf("%s %dx%d: got %d lines, want %d", name, cols, rows, len(lines), rows)
	}
	for i, l := range lines {
		if w := TextWidth(l); w != cols {
			t.Fatalf("%s %dx%d: line %d is %d columns wide, want %d: %q", name, cols, rows, i, w, cols, stripANSI(l))
		}
		if strings.ContainsAny(l, "\n\r") {
			t.Fatalf("%s %dx%d: line %d contains a newline", name, cols, rows, i)
		}
	}
}

func TestEveryWidthInBetween(t *testing.T) {
	a, _ := newTestApp(t, true)
	for cols := 1; cols <= 140; cols++ {
		for _, rows := range []int{9, 10, 14, 20, 24, 29, 36, 45} {
			for _, v := range []viewKind{viewDash, viewDebug, viewLogs, viewStreams, viewTailscale, viewPort, viewDrive} {
				a.view = v
				assertCanvas(t, fmt.Sprintf("view%d", v), a.render(cols, rows), cols, rows)
			}
		}
	}
}

func TestCanvasFrameNeverScrolls(t *testing.T) {
	a, _ := newTestApp(t, true)
	a.openResetAll() // with a pop-up on top
	out := a.render(80, 24).String()
	if strings.ContainsAny(out, "\n\r") {
		t.Fatal("frame output must position rows absolutely, never with newlines")
	}
	if !strings.HasPrefix(out, seqSyncBegin) || !strings.HasSuffix(out, seqSyncEnd) {
		t.Fatal("frame must be wrapped in synchronized output")
	}
	if !strings.Contains(out, "\033[24;1H") || strings.Contains(out, "\033[25;1H") {
		t.Fatal("frame must address rows 1..24 exactly")
	}
}

func TestDashboardElementsPreserved(t *testing.T) {
	a, _ := newTestApp(t, true)
	text := stripANSI(strings.Join(frame(a, 160, 50), "\n"))
	for _, want := range []string{
		"CloudVault v1.2.0", "test-host-名前", "Example Linux 1.0", "Load: 1.23", "15:04:05",
		"CloudVault System", "● ONLINE", "cloudvault.service", "CPU", "RAM", "Disk", "Storage", "Net", "Daemon", "Uptime",
		"Tailscale Mesh & Proxy", "● CONNECTED", "wireguard mesh", "IP Addr", "Endpoint", "Proxy", "Peers", "SSL Cert", "Traffic", "Status",
		"≤5M/s · 120s",
		"First-Time Setup", "● 7/7 ready", "[1-7] open a step",
		"[1] Set Master Password", "[2] Choose Storage Folder", "[3] Start the Server", "[4] Start Automatically at Boot",
		"[5] Local Network Access", "[6] Remote Access (Tailscale)", "[7] Drive App Passwords",
		"[✓ Set]", "[✓ Running]", "[✓ On]", "[○ This PC only]", "[✓ Connected]", "[✓ 2 saved]",
		"Quick Actions & Settings", "[8-14] select • [99] uninstall",
		"[8]  Open Web App", "[9]  Restart Server", "[10] Stop Server", "[11] Max Upload Size", "[12] Keep Deleted Files",
		"[13] Diagnostics & Logs", "[14] Reset All Settings", "[99] Uninstall CloudVault",
		"[5000 MB]", "[30 days]", "[Danger]",
		"LIVE 1s", "[o] Web", "[r] Restart", "[d] Diagnostics", "[q] Quit", "> ",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("dashboard is missing %q", want)
		}
	}
}

func TestNarrowFooterKeepsQuitAndPrompt(t *testing.T) {
	a, _ := newTestApp(t, true)
	a.cmd = "9"
	for cols := minCols; cols <= 120; cols++ {
		footer := stripANSI(a.dashFooter(cols))
		if !strings.Contains(footer, "[q] Quit") || !strings.Contains(footer, "> 9") {
			t.Fatalf("footer at %d cols lost Quit or prompt: %q", cols, footer)
		}
		if TextWidth(footer) != cols {
			t.Fatalf("footer at %d cols is %d wide", cols, TextWidth(footer))
		}
	}
}

func TestCompactMenuShowsEnlargeHint(t *testing.T) {
	a, _ := newTestApp(t, true)
	text := stripANSI(strings.Join(frame(a, 60, 16), "\n"))
	if !strings.Contains(text, "enlarge the window") {
		t.Fatalf("expected enlarge hint at 60x16:\n%s", text)
	}
	if !strings.Contains(stripANSI(strings.Join(frame(a, 39, 9), "")), "Terminal too small") {
		t.Fatal("expected too-small notice at 39x9")
	}
}

func TestChooseLayout(t *testing.T) {
	cases := []struct {
		cols, h int
		want    dashLayout
	}{
		{120, 28, layoutWide}, {100, 21, layoutWide}, {99, 30, layoutStacked}, {99, 29, layoutWide}, {80, 22, layoutWide},
		{79, 22, layoutCompact}, {76, 30, layoutStacked}, {75, 30, layoutCompact}, {75, 37, layoutStacked},
		{100, 20, layoutCompact}, {60, 14, layoutCompact},
	}
	for _, c := range cases {
		if got := chooseLayout(c.cols, c.h); got != c.want {
			t.Errorf("chooseLayout(%d,%d) = %d, want %d", c.cols, c.h, got, c.want)
		}
	}
}

// ---------------------------------------------------------------------------
// Text measurement
// ---------------------------------------------------------------------------

func TestTextWidthAndFitWidth(t *testing.T) {
	widths := map[string]int{
		"abc": 3, "✓●■": 3, "⣿⣀": 2, "漢字": 4, "📦": 2, "\033[1;31mred\033[0m": 3, "": 0, "─│╭╮": 4,
	}
	for s, want := range widths {
		if got := TextWidth(s); got != want {
			t.Errorf("TextWidth(%q) = %d, want %d", s, got, want)
		}
	}
	inputs := []string{"hello world", "\033[32m✓ ok\033[0m", "漢字漢字漢字", "📦📦📦 box", "a\033[1mb\033[0mc", ""}
	for _, s := range inputs {
		for n := 0; n <= 14; n++ {
			got := FitWidth(s, n)
			if TextWidth(got) != n {
				t.Errorf("FitWidth(%q, %d) has width %d: %q", s, n, TextWidth(got), got)
			}
			if n > 0 && !strings.HasSuffix(strings.TrimRight(got, " "), ansiReset) {
				t.Errorf("FitWidth(%q, %d) must reset colours: %q", s, n, got)
			}
			if TextWidth(s) > n && n > 0 && !strings.Contains(got, "…") {
				t.Errorf("FitWidth(%q, %d) must mark truncation: %q", s, n, got)
			}
		}
	}
}

func TestSliceColsAndOverlay(t *testing.T) {
	s := "\033[31mab漢字cd\033[0m"
	if got := stripANSI(sliceCols(s, 1, 5)); got != "b漢 " {
		// "漢" covers cols 2-3, "字" cols 4-5: cutting at 5 splits 字 into a space.
		t.Errorf("sliceCols = %q", got)
	}
	if !strings.HasPrefix(sliceCols(s, 2, 4), "\033[31m") {
		t.Error("sliceCols must carry the active colour")
	}
	base := BlankBlock(20, 6)
	box := Panel("T", "", "", 10, 3, nil)
	out := Overlay(base, box, 20)
	for i, l := range out {
		if TextWidth(l) != 20 {
			t.Fatalf("overlay line %d width %d", i, TextWidth(l))
		}
	}
	if !strings.Contains(stripANSI(out[1]), "╭") {
		t.Fatalf("modal not centred: %q", stripANSI(out[1]))
	}
}

func TestPanelExactSize(t *testing.T) {
	badge := colNeonGreen + "● ONLINE" + ansiReset
	for w := 0; w <= 60; w++ {
		for h := 0; h <= 5; h++ {
			p := Panel("CloudVault System", badge, "cloudvault.service", w, h, []string{"x", Divider("METRICS"), "漢字📦"})
			if len(p) != h {
				t.Fatalf("Panel %dx%d returned %d lines", w, h, len(p))
			}
			for _, l := range p {
				if TextWidth(l) != w {
					t.Fatalf("Panel %dx%d line width %d: %q", w, h, TextWidth(l), stripANSI(l))
				}
			}
		}
	}
	// The status badge survives when the title must go.
	if top := stripANSI(panelTop("CloudVault System", badge, 22)); !strings.Contains(top, "● ONLINE") {
		t.Errorf("badge dropped at narrow width: %q", top)
	}
}

// ---------------------------------------------------------------------------
// Input
// ---------------------------------------------------------------------------

func runes(evs []keyEvent) string {
	var b strings.Builder
	for _, e := range evs {
		switch e.kind {
		case keyRune:
			b.WriteRune(e.r)
		case keyEnter:
			b.WriteString("<enter>")
		case keyEsc:
			b.WriteString("<esc>")
		case keyUp:
			b.WriteString("<up>")
		case keyDown:
			b.WriteString("<down>")
		case keyPgUp:
			b.WriteString("<pgup>")
		case keyPgDn:
			b.WriteString("<pgdn>")
		case keyBackspace:
			b.WriteString("<bs>")
		}
	}
	return b.String()
}

func TestKeyParserNeverLeaksEscapeBytes(t *testing.T) {
	cases := map[string]string{
		"q":                     "q",
		"12\n":                  "12<enter>",
		"\x1b[A\x1b[B":          "<up><down>",
		"\x1bOA\x1bOB":          "<up><down>",
		"\x1b[5~\x1b[6~":        "<pgup><pgdn>",
		"\x1b[<64;40;25M":       "",
		"\x1b[<0;10;5m":         "",
		"\x1b[M !!":             "",
		"\x1b[1;5C":             "",
		"\x1b]11;rgb:0/0/0\x07": "",
		"\x1b[I\x1b[O":          "",
		"\x1bq":                 "", // Alt+q is not q
		"a\x1b[Ab":              "a<up>b",
		"\x7f":                  "<bs>",
		"é":                     "é",
	}
	for in, want := range cases {
		var p keyParser
		got := runes(p.feed([]byte(in)))
		got += runes(p.flush())
		if got != want {
			t.Errorf("parse %q = %q, want %q", in, got, want)
		}
	}

	// A sequence split across reads (slow SSH) must not leak letters.
	var p keyParser
	seq := []byte("\x1b[<64;40;25M\x1b[A")
	var got string
	for _, b := range seq {
		got += runes(p.feed([]byte{b}))
	}
	if got != "<up>" {
		t.Errorf("split sequence parsed as %q", got)
	}

	// A lone ESC becomes the Esc key only after the timeout flush.
	p = keyParser{}
	if evs := p.feed([]byte{0x1b}); len(evs) != 0 || !p.hasPending() {
		t.Fatal("lone ESC must wait for the timeout")
	}
	if got := runes(p.flush()); got != "<esc>" {
		t.Errorf("flushed lone ESC = %q", got)
	}
}

// ---------------------------------------------------------------------------
// Key handling and command-line numbers trigger the same actions as before
// ---------------------------------------------------------------------------

func typeKeys(a *dashApp, s string) {
	var p keyParser
	for _, ev := range p.feed([]byte(s)) {
		a.handleKey(ev)
	}
	for _, ev := range p.flush() {
		a.handleKey(ev)
	}
}

func TestCommandLineDispatch(t *testing.T) {
	cases := []struct {
		keys  string
		wait  bool   // let the 350 ms second-digit timeout elapse
		call  string // backend call recorded (after background work settles)
		view  viewKind
		modal modalKind
		edit  string // editor opened for this setting
		quit  bool
		flash bool // "Invalid option" flash
	}{
		{keys: "1", wait: true, modal: modalEdit, edit: setPassword},
		{keys: "1\n", modal: modalEdit, edit: setPassword},
		{keys: "2", modal: modalEdit, edit: setStorage},
		{keys: "3"}, // already running: says so, runs nothing
		{keys: "s"}, // same
		{keys: "4", call: "do:startup"},
		{keys: "5", view: viewPort},
		{keys: "6", view: viewTailscale},
		{keys: "t", view: viewTailscale},
		{keys: "7", view: viewDrive},
		{keys: "8", call: "do:open_web"},
		{keys: "o", call: "do:open_web"},
		{keys: "9", wait: true, call: "do:restart"},
		{keys: "9\n", call: "do:restart"},
		{keys: "r", call: "do:restart"},
		{keys: "10", call: "do:stop"},
		{keys: "x", call: "do:stop"},
		{keys: "11", modal: modalEdit, edit: setMaxUpload},
		{keys: "12", modal: modalEdit, edit: setTrashTTL},
		{keys: "13", view: viewDebug},
		{keys: "d", view: viewDebug},
		{keys: "D", view: viewDebug},
		{keys: "14", modal: modalTyped},
		{keys: "99", modal: modalTyped},
		{keys: "l", call: "journal"},
		{keys: "q", quit: true},
		{keys: "Q", quit: true},
		{keys: "m"},
		{keys: "\n"},
		{keys: "15", flash: true},
		{keys: "16", flash: true},
		{keys: "0", flash: true},
		{keys: "z", flash: true},
		{keys: "1\x7f8", call: "do:open_web"}, // backspace edits the command line
		{keys: "1\x1b[A", wait: true, modal: modalEdit, edit: setPassword},
		{keys: "\x1b[<64;40;25M"}, // mouse scroll is ignored
	}
	for _, c := range cases {
		a, fb := newTestApp(t, true)
		start := a.now()
		typeKeys(a, c.keys)
		if c.wait {
			settle(a)
			if len(fb.mutating()) != 0 {
				t.Errorf("%q: ran %v before the second-digit timeout", c.keys, fb.mutating())
			}
			a.onTick(start.Add(cmdWait + time.Millisecond))
		}
		settle(a)
		calls := append(fb.mutating(), "")
		if fb.has("journal") {
			calls[0] = "journal"
		}
		if got := calls[0]; got != c.call {
			t.Errorf("%q: backend call %q, want %q (all: %v)", c.keys, got, c.call, fb.calls)
		}
		if a.view != c.view {
			t.Errorf("%q: view %d, want %d", c.keys, a.view, c.view)
		}
		if a.modal != c.modal {
			t.Errorf("%q: modal %d, want %d", c.keys, a.modal, c.modal)
		}
		if c.edit != "" && (a.edit == nil || a.edit.key != c.edit) {
			t.Errorf("%q: editor %+v, want %s", c.keys, a.edit, c.edit)
		}
		if a.quit != c.quit {
			t.Errorf("%q: quit %v, want %v", c.keys, a.quit, c.quit)
		}
		invalid := strings.HasPrefix(a.flash, "Invalid option: ")
		if invalid != c.flash {
			t.Errorf("%q: flash %q", c.keys, a.flash)
		}
	}
}

func TestPromptShowsTypedDigits(t *testing.T) {
	a, _ := newTestApp(t, true)
	typeKeys(a, "1")
	if !strings.Contains(stripANSI(a.dashFooter(80)), "> 1") {
		t.Fatalf("prompt should echo the pending digit: %q", stripANSI(a.dashFooter(80)))
	}
}

func TestDiagnosticCenterKeys(t *testing.T) {
	a, fb := newTestApp(t, true)
	typeKeys(a, "13")
	steps := []struct {
		keys  string
		view  viewKind
		modal modalKind
	}{
		{"1", viewDebug, modalDoctor},
		{"\x1b[B\x1b[B", viewDebug, modalDoctor}, // scrolling keeps the modal
		{"\x1b", viewDebug, modalNone},           // Esc closes (was broken before)
		{"3", viewDebug, modalErrors},
		{"\n", viewDebug, modalNone},
		{"2", viewLogs, modalNone},
		{"q", viewDebug, modalNone},
		{"4", viewStreams, modalNone},
		{" ", viewDebug, modalNone},
		{"x", viewDebug, modalNone}, // unknown keys are ignored
		{"b", viewDash, modalNone},
		{"d", viewDebug, modalNone},
		{"\x1b", viewDash, modalNone},
	}
	for _, s := range steps {
		typeKeys(a, s.keys)
		if a.view != s.view || a.modal != s.modal {
			t.Fatalf("after %q: view %d modal %d, want view %d modal %d", s.keys, a.view, a.modal, s.view, s.modal)
		}
	}
	if len(fb.mutating()) != 0 || a.quit {
		t.Fatalf("Diagnostic Center keys must not trigger dashboard actions: %v", fb.mutating())
	}
}

// ---------------------------------------------------------------------------
// Graphs
// ---------------------------------------------------------------------------

func TestResampleFixedWindow(t *testing.T) {
	end := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var samples []tsSample
	for i := 300; i >= 0; i-- {
		v := 10.0
		if i == 60 {
			v = 1000 // one-second burst 60 s ago
		}
		samples = append(samples, tsSample{end.Add(-time.Duration(i) * time.Second), v})
	}
	for _, n := range []int{8, 30, 120, 240, 500} {
		vals := resampleWindow(samples, end, graphWindow, n)
		if len(vals) != n {
			t.Fatalf("n=%d: got %d values", n, len(vals))
		}
		peakAt := -1
		for i, v := range vals {
			if v == 1000 {
				peakAt = i
			}
			if math.IsNaN(v) {
				t.Fatalf("n=%d: NaN inside covered history at %d", n, i)
			}
		}
		if peakAt < 0 {
			t.Fatalf("n=%d: burst lost when compressing/stretching", n)
		}
		// The burst sits half way through the 120 s window at every width
		// (measured at the end of the bucket that holds it).
		if pos := float64(peakAt+1) / float64(n); math.Abs(pos-0.5) > 0.01 {
			t.Errorf("n=%d: burst at %.2f of the window, want ~0.5", n, pos)
		}
	}

	// Stretching interpolates between samples.
	two := []tsSample{{end.Add(-10 * time.Second), 0}, {end, 100}}
	vals := resampleWindow(two, end, 10*time.Second, 100)
	if vals[50] < 40 || vals[50] > 60 {
		t.Errorf("interpolated midpoint = %v, want ~50", vals[50])
	}

	// No history yet: NaN (drawn blank), not a fake baseline.
	short := []tsSample{{end.Add(-5 * time.Second), 1}, {end, 1}}
	if v := resampleWindow(short, end, graphWindow, 10)[0]; !math.IsNaN(v) {
		t.Errorf("bucket before the first sample = %v, want NaN", v)
	}
}

func TestNiceScale(t *testing.T) {
	cases := map[float64]float64{0: 1, 1: 1, 1.5: 2, 2: 2, 2.1: 5, 7: 10, 3.2e6: 5e6, 1.1e7: 2e7, 4.9e7: 5e7, 999: 1000}
	for in, want := range cases {
		if got := niceCeil(in); got != want {
			t.Errorf("niceCeil(%v) = %v, want %v", in, got, want)
		}
	}
	if got := formatRateShort(5e7); got != "50M/s" {
		t.Errorf("formatRateShort = %q", got)
	}
	if got := formatRateShort(1500); got != "1.5K/s" {
		t.Errorf("formatRateShort = %q", got)
	}
	if got := graphScale([]float64{math.NaN(), 10}); got != 1000 {
		t.Errorf("idle scale = %v, want the 1K/s floor", got)
	}
}

func TestBrailleGraphShape(t *testing.T) {
	vals := []float64{0, 10, 20, 30, 40, 50, 60, 70, 80, 90, 100, math.NaN()}
	for _, h := range []int{1, 2, 5, 10} {
		rows := brailleGraph(vals, 100, 6, h)
		if len(rows) != h {
			t.Fatalf("h=%d: %d rows", h, len(rows))
		}
		for _, r := range rows {
			if TextWidth(r) != 6 {
				t.Fatalf("h=%d: row width %d", h, TextWidth(r))
			}
		}
		// The full-scale sample reaches the top row.
		if top := stripANSI(rows[0]); !strings.ContainsAny(top, "⡇⣇⣧⣷⣿⣸⢸") {
			t.Errorf("h=%d: peak does not reach the top row: %q", h, top)
		}
	}
	if got := graphRows(60, 20); got != 5 {
		t.Errorf("graphRows(60) = %d, want 5", got)
	}
	if got := graphRows(250, 20); got != 10 {
		t.Errorf("graphRows(250) = %d, want 10 (capped)", got)
	}
	if got := graphRows(120, 1); got != 0 {
		t.Errorf("graphRows with no spare rows = %d, want 0", got)
	}
}

// ---------------------------------------------------------------------------
// Snapshots: CLOUDVAULT_SNAPSHOT_DIR=dir go test -run TestWriteSnapshots
// ---------------------------------------------------------------------------

func TestWriteSnapshots(t *testing.T) {
	dir := os.Getenv("CLOUDVAULT_SNAPSHOT_DIR")
	if dir == "" {
		t.Skip("set CLOUDVAULT_SNAPSHOT_DIR to write plain-text snapshots")
	}
	a, _ := newTestApp(t, true)
	sizes := [][2]int{{80, 24}, {120, 32}, {60, 16}, {40, 10}, {100, 24}}
	if c, r := getTerminalSize(); c > 0 && r > 0 {
		sizes = append(sizes, [2]int{c, r})
	}
	views := []struct {
		name  string
		view  viewKind
		modal modalKind
	}{
		{"dashboard", viewDash, modalNone}, {"debug", viewDebug, modalNone},
		{"doctor", viewDebug, modalDoctor}, {"logs", viewLogs, modalNone}, {"streams", viewStreams, modalNone},
	}
	for _, v := range views {
		for _, sz := range sizes {
			a.view, a.modal = v.view, v.modal
			var b strings.Builder
			for _, l := range frame(a, sz[0], sz[1]) {
				b.WriteString(stripANSI(l) + "\n")
			}
			name := filepath.Join(dir, fmt.Sprintf("%s-%dx%d.txt", v.name, sz[0], sz[1]))
			if err := os.WriteFile(name, []byte(b.String()), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestLiveCollectorsWhileRendering runs the real background probes while the
// UI renders, so `go test -race` covers the collector/renderer hand-off.
func TestLiveCollectorsWhileRendering(t *testing.T) {
	if testing.Short() {
		t.Skip("probes the live system")
	}
	cfg := defaultConfig()
	cfg.ListenAddr = "127.0.0.1:1" // nothing listens: never the real service
	cfg.StorageDir = t.TempDir()
	b := newRealBackend(cfg)
	a := newDashApp(b)
	ctx, cancel := context.WithCancel(context.Background())
	b.Start(ctx)
	defer func() {
		cancel()
		b.data.Wait() // no collector may outlive the test (they read globals later tests change)
	}()
	a.setView(viewDebug)
	deadline := time.Now().Add(2500 * time.Millisecond)
	for i := 0; time.Now().Before(deadline); i++ {
		a.view = []viewKind{viewDash, viewDebug, viewLogs, viewStreams, viewTailscale, viewPort, viewDrive}[i%7]
		assertCanvas(t, "live", a.render(100, 30), 100, 30)
		b.Refresh()
		time.Sleep(50 * time.Millisecond)
	}
	if !b.Snapshot().Ready {
		t.Error("slow probes never completed")
	}
}

func TestFooterShowsCtrlQ(t *testing.T) {
	a, _ := newTestApp(t, true)
	if footer := stripANSI(a.dashFooter(160)); !strings.Contains(footer, "[Ctrl+Q] Stop & Exit") {
		t.Fatalf("wide footer: %q", footer)
	}
}

// ---------------------------------------------------------------------------
// First-Time Setup indicators
// ---------------------------------------------------------------------------

func TestSetupStepIndicators(t *testing.T) {
	a, fb := newTestApp(t, true)
	statusOf := func() []stepStatus {
		var out []stepStatus
		for _, st := range setupSteps(fb.Snapshot(), a.cfg) {
			out = append(out, st.status)
		}
		return out
	}
	want := []stepStatus{stepDone, stepDone, stepDone, stepDone, stepOptional, stepDone, stepDone}
	if got := statusOf(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("populated: %v, want %v", got, want)
	}

	// Everything still to do on a fresh machine.
	fb.cfg.MasterPassword, fb.cfg.AppPasswords, fb.cfg.ListenAddr = "", nil, "0.0.0.0:8080"
	fb.setSnap(func(s *dashSnapshot) {
		s.StoreErr = "folder missing"
		s.CVOnline, s.Sys = false, SystemdStatus{}
		s.FW = fwState{Installed: true, Enabled: true}
		s.TSS, s.TSSErr = tsServiceStatus{}, errServiceDown.Error()
	})
	a.syncConfig()
	want = []stepStatus{stepTodo, stepTodo, stepTodo, stepTodo, stepWrong, stepTodo, stepTodo}
	if got := statusOf(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("fresh: %v, want %v", got, want)
	}
	text := stripANSI(strings.Join(frame(a, 160, 50), "\n"))
	for _, s := range []string{"[✗ Not set]", "[✗ Folder missing]", "[✗ Stopped]", "[✗ Off]", "[⚠ Firewall blocks 8080]",
		"[✗ Start server first]", "[✗ None yet]", "● 0/7 ready"} {
		if !strings.Contains(text, s) {
			t.Errorf("fresh dashboard is missing %q", s)
		}
	}

	// Wrong settings are told apart from missing ones.
	fb.cfg.MasterPassword = "test-password"
	fb.setSnap(func(s *dashSnapshot) {
		s.StoreErr = "not writable"
		s.Sys.Active = true // running but not answering
		s.TSSErr = errStalePassword.Error()
		s.FW = fwState{}
	})
	a.syncConfig()
	steps := setupSteps(fb.Snapshot(), a.cfg)
	for i, w := range []stepStatus{stepWrong, stepWrong, stepWrong} {
		if steps[i].status != w {
			t.Errorf("step %d: %v, want %v (%s)", i+1, steps[i].status, w, steps[i].detail)
		}
	}
	if steps[4].status != stepDone {
		t.Errorf("no ufw: the port is open, got %v", steps[4].status)
	}

	fb.cfg.TailscaleEnabled = false
	a.syncConfig()
	if st := setupSteps(fb.Snapshot(), a.cfg)[5]; st.status != stepOptional {
		t.Errorf("Tailscale off is optional, got %v", st.status)
	}
}

func TestMenusHaveNoDuplicates(t *testing.T) {
	a, fb := newTestApp(t, true)
	setup, actions := menuItems(fb.Snapshot(), a.cfg)
	seen := map[string]bool{}
	for _, it := range append(setup, actions...) {
		label := strings.TrimSpace(it.label[strings.Index(it.label, "]")+1:])
		num := it.label[:strings.Index(it.label, "]")+1]
		if seen[label] || seen[num] {
			t.Errorf("duplicate menu entry %q", it.label)
		}
		seen[label], seen[num] = true, true
	}
	for _, v := range []viewKind{viewTailscale, viewPort, viewDrive} {
		a.view = v
		for _, it := range a.subView().items {
			label := strings.TrimSpace(it.label[strings.Index(it.label, "]")+1:])
			if seen[label] {
				t.Errorf("%q is in a sub-menu and on the dashboard", label)
			}
		}
	}
}

func TestFinishedSetupCollapsesWhenShort(t *testing.T) {
	a, _ := newTestApp(t, true)
	// 80x24 has room for both menus in full.
	if text := stripANSI(strings.Join(frame(a, 80, 24), "\n")); !strings.Contains(text, "[7] Drive App Passwords") {
		t.Fatalf("80x24 shows every setup step:\n%s", text)
	}
	// 60x16 does not: the finished list becomes one line.
	text := stripANSI(strings.Join(frame(a, 60, 16), "\n"))
	if !strings.Contains(text, "All steps done") || strings.Contains(text, "[1] Set Master Password") {
		t.Fatalf("60x16 collapses the finished setup list:\n%s", text)
	}
	// An unfinished list is never collapsed.
	a.b.(*fakeBackend).cfg.AppPasswords = nil
	a.syncConfig()
	if text := stripANSI(strings.Join(frame(a, 60, 16), "\n")); strings.Contains(text, "All steps done") {
		t.Fatalf("an unfinished setup list stays:\n%s", text)
	}
}
