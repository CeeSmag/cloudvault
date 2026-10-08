package main

import (
	"bufio"
	"bytes"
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

// newTestApp returns an app with deterministic, deliberately awkward data
// (long values, emoji, CJK) and a fixed clock. Actions are recorded, never run.
func newTestApp(t *testing.T, populated bool) (*dashApp, *[]string) {
	t.Helper()
	cfg := &Config{
		ListenAddr:        "127.0.0.1:8080",
		StorageDir:        t.TempDir(),
		MasterPassword:    "test-password",
		MaxUploadMB:       5000,
		TrashTTLDays:      30,
		TailscaleHostname: "cloudvault",
	}
	a := newDashApp(cfg)
	now := time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)
	a.now = func() time.Time { return now }
	var actions []string
	a.runAction = func(name string, _ func(*bufio.Reader)) { actions = append(actions, name) }

	if populated {
		a.data.snap = dashSnapshot{
			Ready:    true,
			CVOnline: true,
			Sys:      SystemdStatus{Active: true, Enabled: true, PID: 4242},
			Storage:  StorageStats{TotalGB: 931.5, UsedGB: 412.3, FreeGB: 519.2, Pct: 44.3},
			TS: TailscaleLiveInfo{
				Connected: true, IP: "192.0.2.10", MagicDNS: "cloudvault.example.ts.net",
				ServeURL: "https://cloudvault.example.ts.net", ServeActive: true, PeersCount: 3,
				PeersList: []string{"服务器-节点 [This PC]", "phone 📱 [Online]", "desktop [Online]"},
			},
			TSEnabled: true,
			Met: SystemMetrics{Hostname: "test-host-名前", OSName: "Example Linux 1.0", Load1m: 1.23,
				MemTotalGB: 31.2, MemUsedGB: 12.4, MemPct: 39.7, CloudPID: 4242},
			CPUPct: 12.5, RxRateStr: "1.2 MB/s", TxRateStr: "340.0 KB/s",
			Uptime: "3d 04h 05m", CVUptime: "01h 02m 03s",
		}
		for i := 300; i >= 0; i-- {
			v := 2e4 + 1.5e4*math.Sin(float64(i)/5)
			if i > 40 && i < 46 {
				v = 3.2e6
			}
			a.data.net.Add(now.Add(-time.Duration(i)*time.Second), v)
		}
		a.data.diag = diagSnapshot{
			Report: &DoctorReport{
				OverallStatus: "DEGRADED",
				Checks: []DoctorCheckItem{
					{Name: "Storage", Status: "PASS", Details: "writable"},
					{Name: "Port", Status: "FAIL", Details: "closed", Error: "connection refused ⚠️ with a very long explanation that will not fit"},
				},
				Metrics:       map[string]interface{}{"goroutines": 12, "heap_alloc_mb": 3.2, "sys_ram_mb": 12.0, "cpu_cores": 8},
				ActiveStreams: []ActiveStreamInfo{{ID: "stream-identifier-that-is-quite-long-indeed", Path: "/srv/media/動画/film.mkv", ClientIP: "192.0.2.20", Quality: "1080p", Duration: "3m"}},
				RecentErrors: []LogEntry{
					{Level: LevelError, Category: "HTTP", Message: "upload failed", StatusCode: 500, ClientIP: "192.0.2.30", Details: "disk full"},
					{Level: LevelWarn, Category: "AUTH", Message: "bad login", StatusCode: 401},
				},
			},
			Trashed:  7,
			LogLines: []string{"[INFO] started", "GET /api/files -> 200 (3ms)", "📦 emoji line 漢字"},
		}
		for i := 0; i < 40; i++ {
			a.data.diag.Report.RecentErrors = append(a.data.diag.Report.RecentErrors,
				LogEntry{Level: LevelWarn, Category: "TEST", Message: fmt.Sprintf("warning %d", i)})
		}
	}
	return a, &actions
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

func TestEveryViewFitsEverySize(t *testing.T) {
	type state struct {
		name  string
		view  viewKind
		modal modalKind
	}
	states := []state{
		{"dashboard", viewDash, modalNone},
		{"debug", viewDebug, modalNone},
		{"logs", viewLogs, modalNone},
		{"streams", viewStreams, modalNone},
		{"doctor", viewDebug, modalDoctor},
		{"errors", viewDebug, modalErrors},
		{"export-pending", viewDebug, modalExport},
	}
	for _, populated := range []bool{false, true} {
		a, _ := newTestApp(t, populated)
		a.cmd = "1"
		for _, st := range states {
			for _, sz := range testSizes {
				cols, rows := sz[0], sz[1]
				a.view, a.modal = st.view, st.modal
				name := fmt.Sprintf("%s(populated=%v)", st.name, populated)
				assertFrame(t, name, a.render(cols, rows), cols, rows)

				if st.modal != modalNone && cols >= minCols && rows >= minRows {
					box := a.renderModal(cols, rows)
					if len(box) > rows-2 || TextWidth(box[0]) > cols-2 {
						t.Fatalf("%s %dx%d: modal %dx%d overflows", name, cols, rows, TextWidth(box[0]), len(box))
					}
					for _, l := range box {
						if TextWidth(l) != TextWidth(box[0]) {
							t.Fatalf("%s %dx%d: ragged modal line", name, cols, rows)
						}
					}
				}
			}
		}
		// Export result variants.
		a.view, a.modal = viewDebug, modalExport
		for _, res := range []exportResult{{done: true, path: "/tmp/x.txt", size: 12}, {done: true, err: fmt.Errorf("permission denied")}} {
			a.export = res
			for _, sz := range testSizes {
				assertFrame(t, "export", a.render(sz[0], sz[1]), sz[0], sz[1])
			}
		}
		// Flash message in the footer.
		a.view, a.modal = viewDash, modalNone
		a.setFlash("Invalid option: 42. " + invalidOptHint)
		for _, sz := range testSizes {
			assertFrame(t, "flash", a.render(sz[0], sz[1]), sz[0], sz[1])
		}
	}
}

func TestEveryWidthInBetween(t *testing.T) {
	a, _ := newTestApp(t, true)
	for cols := 1; cols <= 140; cols++ {
		for _, rows := range []int{9, 10, 14, 20, 24, 29, 36, 45} {
			for _, v := range []viewKind{viewDash, viewDebug, viewLogs, viewStreams} {
				a.view = v
				assertFrame(t, fmt.Sprintf("view%d", v), a.render(cols, rows), cols, rows)
			}
		}
	}
}

func TestComposeFrameNeverScrolls(t *testing.T) {
	a, _ := newTestApp(t, true)
	out := composeFrame(a.render(80, 24), true)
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
	text := stripANSI(strings.Join(a.render(160, 50), "\n"))
	for _, want := range []string{
		"CloudVault v1.2.0", "test-host-名前", "Example Linux 1.0", "Load: 1.23", "15:04:05",
		"CloudVault System", "● ONLINE", "cloudvault.service", "CPU", "RAM", "Disk", "Storage", "Net", "Daemon", "Uptime",
		"Tailscale Mesh & Proxy", "● CONNECTED", "wireguard mesh", "IP Addr", "Endpoint", "Proxy", "Peers", "SSL Cert", "Traffic", "Status",
		"≤5M/s · 120s",
		"Quick Actions & Configuration", "[1-14] select • [99] uninstall",
		"[1] Start Service", "[2] Stop Service", "[3] Master Password", "[4] Tailscale Setup", "[5] Storage Directory",
		"[6] Diagnostic Center", "[7] Port Configuration", "[8]  Startup Service", "[9]  Tailscale Embedded",
		"[10] Max Upload Limit", "[11] Trash Retention TTL", "[12] Tailscale HTTPS", "[13] Open Web App", "[99] Full Uninstall",
		"[Running ✓]", "[Ready]", "[Configured ✓]", "[Danger]",
		"LIVE 1s", "[o] Web", "[r] Restart", "[d] Debug", "[q] Quit", "> ",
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
	text := stripANSI(strings.Join(a.render(60, 16), "\n"))
	if !strings.Contains(text, "enlarge the window") {
		t.Fatalf("expected enlarge hint at 60x16:\n%s", text)
	}
	if !strings.Contains(stripANSI(strings.Join(a.render(39, 9), "")), "Terminal too small") {
		t.Fatal("expected too-small notice at 39x9")
	}
}

func TestChooseLayout(t *testing.T) {
	cases := []struct {
		cols, h int
		want    dashLayout
	}{
		{120, 28, layoutWide}, {100, 18, layoutWide}, {99, 27, layoutStacked}, {80, 22, layoutWide},
		{79, 22, layoutCompact}, {76, 27, layoutStacked}, {75, 27, layoutCompact}, {75, 34, layoutStacked},
		{100, 17, layoutCompact}, {60, 14, layoutCompact},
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
		keys   string
		wait   bool // let the 350 ms second-digit timeout elapse
		action string
		view   viewKind
		quit   bool
		flash  bool
	}{
		{keys: "1", wait: true, action: "start"},
		{keys: "1\n", action: "start"},
		{keys: "s", action: "start"},
		{keys: "2", action: "stop"},
		{keys: "x", action: "stop"},
		{keys: "3", action: "password"},
		{keys: "4", action: "tailscale"},
		{keys: "t", action: "tailscale"},
		{keys: "5", action: "storage"},
		{keys: "6", view: viewDebug},
		{keys: "d", view: viewDebug},
		{keys: "D", view: viewDebug},
		{keys: "7", action: "port"},
		{keys: "8", action: "startup"},
		{keys: "9", wait: true, action: "tailscale-embedded"},
		{keys: "9\n", action: "tailscale-embedded"},
		{keys: "10", action: "max-upload"},
		{keys: "11", action: "trash-ttl"},
		{keys: "12", action: "tailscale-https"},
		{keys: "13", action: "open"},
		{keys: "o", action: "open"},
		{keys: "99", action: "uninstall"},
		{keys: "r", action: "restart"},
		{keys: "l", action: "journal"},
		{keys: "q", quit: true},
		{keys: "Q", quit: true},
		{keys: "m"},
		{keys: "\n"},
		{keys: "15", flash: true},
		{keys: "14", action: "drive-access"},
		{keys: "16", flash: true},
		{keys: "0", flash: true},
		{keys: "z", flash: true},
		{keys: "1\x7f2", action: "stop"}, // backspace edits the command line
		{keys: "1\x1b[A", wait: true, action: "start"},
		{keys: "\x1b[<64;40;25M"}, // mouse scroll is ignored
	}
	for _, c := range cases {
		a, actions := newTestApp(t, true)
		start := a.now()
		typeKeys(a, c.keys)
		if c.wait {
			if len(*actions) != 0 {
				t.Errorf("%q: ran %v before the second-digit timeout", c.keys, *actions)
			}
			a.onTick(start.Add(cmdWait + time.Millisecond))
		}
		got := strings.Join(*actions, ",")
		if got != c.action {
			t.Errorf("%q: actions %q, want %q", c.keys, got, c.action)
		}
		if a.view != c.view {
			t.Errorf("%q: view %d, want %d", c.keys, a.view, c.view)
		}
		if a.quit != c.quit {
			t.Errorf("%q: quit %v, want %v", c.keys, a.quit, c.quit)
		}
		if (a.flash != "") != c.flash {
			t.Errorf("%q: flash %q", c.keys, a.flash)
		}
		if c.flash && !strings.HasPrefix(a.flash, "Invalid option: ") {
			t.Errorf("%q: unexpected flash %q", c.keys, a.flash)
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
	a, actions := newTestApp(t, true)
	typeKeys(a, "6")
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
	if len(*actions) != 0 || a.quit {
		t.Fatalf("Diagnostic Center keys must not trigger dashboard actions: %v", *actions)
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
			for _, l := range a.render(sz[0], sz[1]) {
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
	a, _ := newTestApp(t, false)
	a.now = time.Now
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.data.Start(ctx)
	a.setView(viewDebug)
	deadline := time.Now().Add(2500 * time.Millisecond)
	for i := 0; time.Now().Before(deadline); i++ {
		a.view = []viewKind{viewDash, viewDebug, viewLogs, viewStreams}[i%4]
		assertFrame(t, "live", a.render(100, 30), 100, 30)
		a.data.setConfig(a.cfg)
		a.data.Refresh()
		time.Sleep(50 * time.Millisecond)
	}
	if !a.data.Snapshot().Ready {
		t.Error("slow probes never completed")
	}
}

func TestCtrlQStopsServiceAndQuits(t *testing.T) {
	var p keyParser
	if evs := p.feed([]byte{0x11}); len(evs) != 1 || evs[0].kind != keyCtrlQ {
		t.Fatalf("Ctrl+Q parsed as %+v", evs)
	}
	setups := map[string]func(a *dashApp){
		"dashboard":     func(a *dashApp) {},
		"typing a cmd":  func(a *dashApp) { a.cmd = "1" },
		"debug view":    func(a *dashApp) { a.setView(viewDebug) },
		"logs view":     func(a *dashApp) { a.setView(viewLogs) },
		"modal is open": func(a *dashApp) { a.setView(viewDebug); a.openModal(modalDoctor) },
	}
	origStop := stopService
	t.Cleanup(func() { stopService = origStop })
	for name, setup := range setups {
		for _, answer := range []string{"y\n", "yes\n", "n\n", "\n", ""} {
			a, actions := newTestApp(t, true)
			stops := 0
			stopService = func(*Config) bool { stops++; return true }
			a.runAction = func(name string, fn func(*bufio.Reader)) {
				*actions = append(*actions, name)
				fn(bufio.NewReader(strings.NewReader(answer)))
			}
			setup(a)
			typeKeys(a, "\x11")
			want := answer == "y\n" || answer == "yes\n"
			if got := strings.Join(*actions, ","); got != "stop-and-quit" || a.quit != want || (stops == 1) != want {
				t.Errorf("%s, answer %q: actions %q, quit %v, stops %d", name, answer, got, a.quit, stops)
			}
		}
	}
	// Plain q still only quits, without stopping the service.
	a, actions := newTestApp(t, true)
	typeKeys(a, "q")
	if len(*actions) != 0 || !a.quit {
		t.Errorf("q: actions %v, quit %v", *actions, a.quit)
	}
}

func TestFooterShowsCtrlQ(t *testing.T) {
	a, _ := newTestApp(t, true)
	if footer := stripANSI(a.dashFooter(160)); !strings.Contains(footer, "[Ctrl+Q] Stop & Exit") {
		t.Fatalf("wide footer: %q", footer)
	}
}

func TestConfirmStopAndQuitWarns(t *testing.T) {
	var out bytes.Buffer
	if confirmStopAndQuit(&out, bufio.NewReader(strings.NewReader("no\n"))) {
		t.Fatal("\"no\" must cancel")
	}
	text := stripANSI(out.String())
	for _, want := range []string{"STOPS the CloudVault service", "VaultDrive", "Your files are not affected", "press [q] instead", "[y/N]"} {
		if !strings.Contains(text, want) {
			t.Errorf("warning is missing %q", want)
		}
	}
}
