package tui

// Test harness for the Bubble Tea dashboard.
//
// The model is driven directly: a message goes in, the returned command is
// run on the spot and its message fed back, and the frame is read out of
// View(). No program loop, no terminal, no timers - so a flow test is as
// deterministic as a unit test.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"cloudvault/internal/config"
)

// btFake is a dashBackend that records what it was asked to do and answers
// from fields the test sets.
type btFake struct {
	mu      sync.Mutex
	snap    dashSnapshot
	diag    diagSnapshot
	net     []tsSample
	cfg     Config
	calls   []string
	updated chan struct{}

	doErr  map[string]error
	doMsg  map[string]string
	setErr map[string]error
	// space is what SpaceFacts answers: by default 500 GB free on the disk
	// and 12 GB stored.
	space    config.SpaceFacts
	spaceErr error
	sudoOK   bool
	sudoErr  error
	browser  bool
	export   exportResult
}

func newBTFake(cfg Config) *btFake {
	return &btFake{
		cfg:     cfg,
		updated: make(chan struct{}, 1),
		doErr:   map[string]error{},
		doMsg:   map[string]string{},
		setErr:  map[string]error{},
		space:   config.SpaceFacts{FreeBytes: 500 << 30, UsedBytes: 12 << 30},
		sudoOK:  true,
		browser: true,
		export:  exportResult{done: true, path: "/home/test/cloudvault-diagnostics.txt", size: 2048},
	}
}

func (f *btFake) record(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
}

// has reports whether a call was recorded.
func (f *btFake) has(call string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c == call {
			return true
		}
	}
	return false
}

// mutating lists the calls that changed something, which is what a test that
// cancels a dialog wants to be empty.
func (f *btFake) mutating() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		if strings.HasPrefix(c, "do:") || strings.HasPrefix(c, "set:") {
			out = append(out, c)
		}
	}
	return out
}

func (f *btFake) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = nil
}

func (f *btFake) Start(context.Context) {}

func (f *btFake) Snapshot() dashSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap
}

func (f *btFake) NetSamples() []tsSample {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]tsSample(nil), f.net...)
}

func (f *btFake) Diag() diagSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.diag
}

func (f *btFake) WantDiag(diag, logs bool) {
	f.record(fmt.Sprintf("wantdiag:%t,%t", diag, logs))
}

func (f *btFake) Refresh()                       { f.record("refresh") }
func (f *btFake) SetRefreshRate(d time.Duration) { f.record(fmt.Sprintf("rate:%v", d)) }
func (f *btFake) Updated() <-chan struct{}       { return f.updated }
func (f *btFake) CanOpenBrowser() bool           { return f.browser }
func (f *btFake) ExportReport() exportResult     { return f.export }
func (f *btFake) FollowJournal()                 { f.record("journal") }

func (f *btFake) Config() Config {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg
}

func (f *btFake) SpaceFacts() (config.SpaceFacts, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.space, f.spaceErr
}

func (f *btFake) SetConfig(key, value string) (string, error) {
	f.record("set:" + key + "=" + value)
	if err := f.setErr[key]; err != nil {
		return "", err
	}
	switch key {
	case setTerminalPageGap:
		if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
			f.mu.Lock()
			f.cfg.TerminalPageGap = config.IntPtr(n)
			f.mu.Unlock()
			btTerminalPageGap = n
		}
	case setPageSectionGap:
		if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
			f.mu.Lock()
			f.cfg.PageSectionGap = config.IntPtr(n)
			f.mu.Unlock()
			btPageSectionGap = n
		}
	case setSectionGap:
		if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
			f.mu.Lock()
			f.cfg.SectionGap = config.IntPtr(n)
			f.mu.Unlock()
			btSectionPadding = n
			btSectionGap = n
		}
	case setSectionOptionGap:
		if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
			f.mu.Lock()
			f.cfg.SectionOptionGap = config.IntPtr(n)
			f.mu.Unlock()
			btSectionOptionGap = n
		}
	case setColorPalette:
		norm := config.NormalizeColorPalette(value)
		f.mu.Lock()
		f.cfg.ColorPalette = norm
		f.mu.Unlock()
		btApplyPalette(btLookupPalette(norm))
	case setWebapp:
		if on, err := parseOnOff(value); err == nil {
			f.mu.Lock()
			f.cfg.WebappEnabled = on
			f.snap.Applied.WebappEnabled = on
			f.mu.Unlock()
		}
	}
	return "Saved " + key + ".", nil
}

func (f *btFake) Do(action, arg string) (string, error) {
	call := "do:" + action
	if arg != "" {
		call += ":" + arg
	}
	f.record(call)
	if err := f.doErr[action]; err != nil {
		return "", err
	}
	if msg, ok := f.doMsg[action]; ok {
		return msg, nil
	}
	cfg := f.Config()
	if msg, err, ok := runCustomBackendAction(&cfg, action, arg); ok {
		return msg, err
	}
	return "Did " + action + ".", nil
}

func (f *btFake) NeedsSudo(action string) bool { return privilegedActions[action] }
func (f *btFake) SudoReady() bool              { return f.sudoOK }

func (f *btFake) SudoAuth() error {
	f.record("sudo-auth")
	return f.sudoErr
}

func (f *btFake) OpenURL(url string) error {
	f.record("open:" + url)
	return nil
}

// btClock is the fixed time every test renders at.
var btClock = time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)

// newBTTest builds a model on a fake backend. With populated set, the data is
// deliberately awkward: CJK and emoji names, a traffic burst, a degraded
// health report and a long error list.
func newBTTest(t *testing.T, populated bool) (*btModel, *btFake) {
	t.Helper()
	cfg := Config{
		MasterPassword:    "test-password",
		ListenAddr:        "0.0.0.0:8080",
		StorageDir:        "/home/test/VaultStorage",
		DiskReserveMB:     10240,
		TrashTTLDays:      30,
		TailscaleEnabled:  true,
		TailscaleHostname: "cloudvault",
		TailscaleHTTPS:    true,
		IgnoreOSJunk:      true, // the default
		WebappEnabled:     true, // the default
	}
	f := newBTFake(cfg)
	if populated {
		btPopulate(f)
	}
	m := newBTModel(f)
	m.now = func() time.Time { return btClock }
	m.ticker = func(time.Duration) tea.Cmd { return nil } // no real waiting in tests
	m.exec = func(name string, run func() error, done func(error) tea.Msg) tea.Cmd {
		f.record("suspend:" + name)
		err := run()
		return func() tea.Msg { return done(err) }
	}
	return m, f
}

// btPopulate fills the fake with the sort of data that breaks layouts.
func btPopulate(f *btFake) {
	f.snap = dashSnapshot{
		Ready:    true,
		CVOnline: true,
		Sys:      SystemdStatus{Active: true, Enabled: true, PID: 4242, UptimeStr: "1h 2m"},
		Storage:  StorageStats{TotalGB: 931.5, UsedGB: 412.3, FreeGB: 519.2, Pct: 44.3, Path: "/home/test/VaultStorage"},
		TS: TailscaleLiveInfo{
			Connected: true, IP: "100.64.0.1", MagicDNS: "cloudvault.example.ts.net",
			ServeURL: "https://cloudvault.example.ts.net", ServeActive: true,
			PeersCount: 3, PeersList: []string{"服务器-节点", "phone 📱", "laptop"},
			ActivePeersCount: 2, ActivePeersList: []string{"服务器-节点", "phone 📱"},
			BackendState: "Running", LoginName: "user@example.com", Tailnet: "example.ts.net",
		},
		TSEnabled: true,
		Met: SystemMetrics{
			Hostname: "test-host-名前", OSName: "Example Linux 1.0", Load1m: 1.23,
			MemTotalGB: 31.2, MemUsedGB: 12.4, MemPct: 39.7, CloudPID: 4242,
			CloudThreads: 8, Goroutines: 142,
		},
		CPUPct: 12.5, RxRate: 1.2e6, TxRate: 340000,
		Uptime: "3d 04h 05m", CVUptime: "01h 02m 03s",
		Home: "/home/test", ConfigFile: "/home/test/.config/couldvault-config.json",
		TSS: tsServiceStatus{
			Enabled: true, Connected: true, IP: "100.64.0.1", BackendState: "Running",
			LoginName: "user@example.com", Tailnet: "example.ts.net", HTTPSEnabled: true,
			ServeURL: "https://cloudvault.example.ts.net", LoginMethod: "interactive",
			PeersCount: 3, PeersList: []string{"服务器-节点", "phone 📱", "laptop"},
			ActivePeersCount: 2, ActivePeersList: []string{"服务器-节点", "phone 📱"},
		},
		FW:  fwState{Installed: true, Enabled: true, Allowed: []fwRule{{Source: "192.0.2.0/24", Proto: "tcp", Comment: "cloudvault"}}},
		LAN: []string{"http://192.0.2.10:8080"},
	}
	for i := 0; i <= 300; i++ {
		v := 500000 * (1 + math.Sin(float64(i)/9))
		if i == 250 {
			v = 3.2e6
		}
		f.net = append(f.net, tsSample{T: btClock.Add(-time.Duration(300-i) * time.Second), V: v})
	}
	errs := make([]LogEntry, 0, 42)
	for i := 0; i < 42; i++ {
		level := LevelError
		if i%3 == 0 {
			level = LevelWarn
		}
		errs = append(errs, LogEntry{
			ID: int64(i), Timestamp: btClock.Add(-time.Duration(i) * time.Minute), Level: level,
			Category: "FS", Message: "upload of 名前/映画 📦.mkv failed", Details: "write: no space left on device",
			StatusCode: 507, ClientIP: "192.0.2.33", Method: "POST", Path: "/api/fs/upload",
		})
	}
	f.diag = diagSnapshot{
		Report: &DoctorReport{
			Timestamp:     btClock,
			OverallStatus: "DEGRADED",
			Checks: []DoctorCheckItem{
				{Name: "Storage folder", Status: "PASS", Details: "/home/test/VaultStorage is writable"},
				{Name: "Disk space", Status: "WARN", Details: "519.2 GB free", Error: ""},
				{Name: "Listen port", Status: "FAIL", Details: "0.0.0.0:8080", Error: "bind: address already in use"},
			},
			Metrics:      map[string]interface{}{"heap_alloc_mb": 42.5, "sys_memory_mb": 128.0},
			RecentErrors: errs,
			ActiveStreams: []ActiveStreamInfo{{
				ID: "stream-0123456789abcdef0123456789", Path: "/home/test/VaultStorage/映画/名前 📦.mkv",
				ClientIP: "192.0.2.33", Quality: "1080p", Duration: "12m 3s",
			}},
			ActiveOptimizations: []ActiveOptimizeInfo{{
				SrcPath: "/home/test/VaultStorage/映画/raw.mkv", DestFilename: "名前 📦.opt.mp4",
				Status: "transcoding", Progress: 42.5, Speed: "1.8x", ETASeconds: 95, Duration: "3m",
			}},
			VerboseDebug: true,
		},
		Trashed:  7,
		LogLines: btFakeLogLines(),
		Updated:  btClock,
	}
}

// btRunCmd runs a command and feeds every message it produces back into the
// model, which is the test's stand-in for the Bubble Tea loop. Tick commands
// are dropped so a test cannot loop forever.
func btRunCmd(t *testing.T, m *btModel, cmd tea.Cmd) {
	t.Helper()
	for depth := 0; cmd != nil && depth < 20; depth++ {
		msg := cmd()
		switch msg.(type) {
		case nil, btTickMsg, btDataMsg:
			return
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, c := range batch {
				btRunCmd(t, m, c)
			}
			return
		}
		_, cmd = m.Update(msg)
	}
}

// btSend delivers one message and runs whatever it asks for.
func btSend(t *testing.T, m *btModel, msg tea.Msg) {
	t.Helper()
	_, cmd := m.Update(msg)
	btRunCmd(t, m, cmd)
}

// btKey builds a keypress from a name: "j", "1", "enter", "esc", "ctrl+q",
// "shift+tab".
func btKey(name string) tea.KeyPressMsg {
	switch name {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "pgup":
		return tea.KeyPressMsg{Code: tea.KeyPgUp}
	case "pgdown":
		return tea.KeyPressMsg{Code: tea.KeyPgDown}
	case "home":
		return tea.KeyPressMsg{Code: tea.KeyHome}
	case "end":
		return tea.KeyPressMsg{Code: tea.KeyEnd}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "ctrl+q":
		return tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	}
	r := []rune(name)
	return tea.KeyPressMsg{Code: r[0], Text: name}
}

// btPress sends one key and runs what it asks for.
func btPress(t *testing.T, m *btModel, keys ...string) {
	t.Helper()
	for _, k := range keys {
		btSend(t, m, btKey(k))
	}
}

// btType types a string one key at a time.
func btType(t *testing.T, m *btModel, s string) {
	t.Helper()
	for _, r := range s {
		btSend(t, m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

// btSize tells the model how big the terminal is.
func btSize(t *testing.T, m *btModel, cols, rows int) {
	t.Helper()
	btSend(t, m, tea.WindowSizeMsg{Width: cols, Height: rows})
}

// btFrameOf renders at a size and returns the rows.
func btFrameOf(t *testing.T, m *btModel, cols, rows int) []string {
	t.Helper()
	btSize(t, m, cols, rows)
	return strings.Split(m.View().Content, "\n")
}

// btPlain is the frame as plain text, for substring checks.
func btPlain(t *testing.T, m *btModel, cols, rows int) string {
	t.Helper()
	return ansi.Strip(strings.Join(btFrameOf(t, m, cols, rows), "\n"))
}

// btModalText is the open pop-up as collapsed plain text, so wrapped prose
// can be searched without caring where the lines broke.
func btModalText(m *btModel, cols, rows int) string {
	plain := ansi.Strip(strings.Join(m.modalBox(cols, rows), " "))
	for _, r := range []string{"│", "╭", "╮", "╰", "╯", "─", "┐", "┌", "┘", "└", "├", "┤"} {
		plain = strings.ReplaceAll(plain, r, " ")
	}
	return strings.Join(strings.Fields(plain), " ")
}

// errBTTest is a stand-in failure from the backend.
var errBTTest = errors.New("something went wrong")

// btRefreshForTest is what the model does when the collectors report new
// data. The message itself cannot be sent through Update in a test, because
// the command it returns waits on the collector channel.
func btRefreshForTest(m *btModel) {
	m.sync()
	m.holdLogView()
}

// btAppendLogLines adds n new journal lines, the way a live log grows. The
// tag makes each batch recognisable on screen.
func btAppendLogLines(f *btFake, n int, tag string) {
	for i := 1; i <= n; i++ {
		btAppendLogLine(f, fmt.Sprintf("15:02:%02d cloudvault: new line %s%d", i, tag, i))
	}
}

// btAppendLogLine adds one journal line as it is.
func btAppendLogLine(f *btFake, line string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.diag.LogLines = append(f.diag.LogLines, line)
}

// btPageBody is the open panel's rows as plain text, without the header, the
// panel's own title and subtitle rows or the footer - the part a scroll is
// supposed to move.
func btPageBody(t *testing.T, m *btModel, cols, rows int) string {
	t.Helper()
	frame := btFrameOf(t, m, cols, rows)
	if len(frame) < 5 {
		return ""
	}
	body := make([]string, 0, len(frame))
	for _, row := range frame[2 : len(frame)-2] {
		body = append(body, ansi.Strip(row))
	}
	return strings.Join(body, "\n")
}

// btFakeLogLines is the sort of journal history the logs page has to scroll.
func btFakeLogLines() []string {
	lines := make([]string, 0, 120)
	for i := 0; i < 120; i++ {
		lines = append(lines, fmt.Sprintf("15:%02d:%02d cloudvault: GET /api/fs/list?path=名前/映画 -> 200 (%dms)", i/60, i%60, i))
	}
	return lines
}
