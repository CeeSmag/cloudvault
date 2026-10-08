package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeBackend is the dashboard's backend in tests: it serves a configurable
// snapshot and records every action, setting and terminal hand-over.
type fakeBackend struct {
	mu      sync.Mutex
	snap    dashSnapshot
	diag    diagSnapshot
	net     *timeSeries
	cfg     Config
	calls   []string         // "do:start", "do:apppass_revoke:ab12", "set:ts_hostname=office", "suspend:sudo", ...
	doErr   map[string]error // per action
	setErr  map[string]error // per setting key
	doMsg   map[string]string
	sudoOK  bool  // SudoReady
	sudoErr error // SudoAuth result
	browser bool
	updated chan struct{}
}

func newFakeBackend(cfg Config) *fakeBackend {
	return &fakeBackend{
		cfg:     cfg,
		net:     newTimeSeries(10 * time.Minute),
		doErr:   map[string]error{},
		setErr:  map[string]error{},
		doMsg:   map[string]string{},
		sudoOK:  true,
		browser: true,
		updated: make(chan struct{}, 1),
	}
}

func (f *fakeBackend) record(c string) {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
}

// has reports whether call c was recorded.
func (f *fakeBackend) has(c string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, x := range f.calls {
		if x == c {
			return true
		}
	}
	return false
}

// mutating returns the recorded calls that change something (not suspends).
func (f *fakeBackend) mutating() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		if strings.HasPrefix(c, "do:") || strings.HasPrefix(c, "set:") || strings.HasPrefix(c, "newapp:") {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeBackend) reset() {
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
}

func (f *fakeBackend) setSnap(fn func(s *dashSnapshot)) {
	f.mu.Lock()
	fn(&f.snap)
	f.mu.Unlock()
}

func (f *fakeBackend) Start(context.Context) {}
func (f *fakeBackend) Snapshot() dashSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap
}
func (f *fakeBackend) NetSamples() []tsSample {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.net.Samples()
}
func (f *fakeBackend) Diag() diagSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.diag
}
func (f *fakeBackend) WantDiag(bool, bool)      {}
func (f *fakeBackend) Refresh()                 {}
func (f *fakeBackend) Updated() <-chan struct{} { return f.updated }
func (f *fakeBackend) Config() Config {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg
}

func (f *fakeBackend) SetConfig(key, value string) (string, error) {
	f.mu.Lock()
	err := f.setErr[key]
	f.mu.Unlock()
	if err != nil {
		return "", err
	}
	f.record("set:" + key + "=" + value)
	return "Saved " + key + ".", nil
}

func (f *fakeBackend) Do(action, arg string) (string, error) {
	c := "do:" + action
	if arg != "" {
		c += ":" + arg
	}
	f.record(c)
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.doErr[action]; err != nil {
		return "", err
	}
	if msg, ok := f.doMsg[action]; ok {
		return msg, nil
	}
	return action + " done.", nil
}

func (f *fakeBackend) NeedsSudo(action string) bool { return privilegedActions[action] }
func (f *fakeBackend) SudoReady() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sudoOK
}
func (f *fakeBackend) SudoAuth() error {
	f.record("sudo-auth")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sudoErr == nil {
		f.sudoOK = true
	}
	return f.sudoErr
}
func (f *fakeBackend) FollowJournal() { f.record("journal") }
func (f *fakeBackend) NewAppPassword(name string) (string, error) {
	f.record("newapp:" + name)
	return "abcd-efgh-ijkl-mnop", nil
}
func (f *fakeBackend) CanOpenBrowser() bool { return f.browser }
func (f *fakeBackend) OpenURL(url string) error {
	f.record("open:" + url)
	return nil
}
func (f *fakeBackend) ExportReport() exportResult {
	return exportResult{done: true, path: "/tmp/report.txt", size: 12}
}

// newTestApp returns an app on a fake backend with deterministic,
// deliberately awkward data (long values, emoji, CJK) and a fixed clock.
func newTestApp(t *testing.T, populated bool) (*dashApp, *fakeBackend) {
	t.Helper()
	cfg := Config{
		ListenAddr:        "127.0.0.1:8080",
		StorageDir:        t.TempDir(),
		MasterPassword:    "test-password",
		MaxUploadMB:       5000,
		TrashTTLDays:      30,
		TailscaleHostname: "cloudvault",
	}
	fb := newFakeBackend(cfg)
	now := time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)
	if populated {
		fb.cfg.TailscaleEnabled, fb.cfg.TailscaleHTTPS = true, true
		fb.cfg.AppPasswords = []AppPassword{{ID: "ab12cd34", Name: "Windows 笔记本 💻", CreatedAt: now.Unix()}, {ID: "ef56ab78", Name: "phone", CreatedAt: now.Unix()}}
		fb.snap = dashSnapshot{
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
			Home: "/home/example", ConfigFile: "/home/example/.config/couldvault-config.json",
			TSS: tsServiceStatus{Enabled: true, Connected: true, BackendState: tsStateRunning, IP: "192.0.2.10",
				ServeURL: "https://cloudvault.example.ts.net", LoginName: "user@example.com", Tailnet: "example.ts.net", LoginMethod: "interactive"},
			FW:  fwState{Installed: true, Enabled: true, Allowed: []fwRule{{Source: "0.0.0.0/0", Proto: "tcp"}, {Source: "192.168.1.0/24", Proto: "tcp", Comment: "cloudvault"}}},
			LAN: []string{"http://192.0.2.10:8080"},
		}
		for i := 300; i >= 0; i-- {
			v := 2e4 + 1.5e4*math.Sin(float64(i)/5)
			if i > 40 && i < 46 {
				v = 3.2e6
			}
			fb.net.Add(now.Add(-time.Duration(i)*time.Second), v)
		}
		fb.diag = diagSnapshot{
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
			fb.diag.Report.RecentErrors = append(fb.diag.Report.RecentErrors,
				LogEntry{Level: LevelWarn, Category: "TEST", Message: fmt.Sprintf("warning %d", i)})
		}
	}
	a := newDashApp(fb)
	a.now = func() time.Time { return now }
	a.suspend = func(name string, fn func()) {
		fb.record("suspend:" + name)
		fn()
	}
	return a, fb
}

// settle applies the results of background work (posted back to the UI
// loop) until nothing has arrived for a short while.
func settle(a *dashApp) {
	for {
		select {
		case f := <-a.posts:
			f(a)
		case <-time.After(150 * time.Millisecond):
			return
		}
	}
}

// frame renders cols × rows and returns the composited rows.
func frame(a *dashApp, cols, rows int) []string { return a.render(cols, rows).Composite() }

// assertCanvas checks the base frame and every pop-up fit cols × rows.
func assertCanvas(t *testing.T, name string, c *Canvas, cols, rows int) {
	t.Helper()
	assertFrame(t, name, c.Lines(), cols, rows)
	assertFrame(t, name+"(composited)", c.Composite(), cols, rows)
	for _, o := range c.overlays {
		if len(o.lines) == 0 {
			continue
		}
		if o.y < 0 || o.y+len(o.lines) > rows {
			t.Fatalf("%s %dx%d: pop-up rows %d..%d outside the frame", name, cols, rows, o.y, o.y+len(o.lines))
		}
		w := TextWidth(o.lines[0])
		for _, l := range o.lines {
			if TextWidth(l) != w {
				t.Fatalf("%s %dx%d: ragged pop-up line %q", name, cols, rows, stripANSI(l))
			}
		}
		if o.x < 0 || o.x+w > cols {
			t.Fatalf("%s %dx%d: pop-up %d wide at x=%d overflows", name, cols, rows, w, o.x)
		}
	}
	out := c.String()
	if strings.ContainsAny(out, "\n\r") {
		t.Fatalf("%s %dx%d: frame output contains a newline", name, cols, rows)
	}
}

var errTest = errors.New("test failure")

// boxText is the open pop-up's text with borders and line breaks removed, so
// wrapped sentences can be searched.
func boxText(a *dashApp) string {
	var parts []string
	for _, l := range a.modalBox(200, 80) {
		l = strings.Trim(stripANSI(l), "│╭╮╰╯─┐┌┘└ ")
		if l != "" {
			parts = append(parts, l)
		}
	}
	return strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
}
