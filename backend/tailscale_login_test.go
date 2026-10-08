package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// freshConfigDir gives a test an empty ~/.config inside the test home.
func freshConfigDir(t *testing.T) {
	t.Helper()
	if err := checkIsolated(); err != nil {
		t.Fatal(err)
	}
	cfgDir := filepath.Join(testHome, ".config")
	_ = os.RemoveAll(cfgDir)
	if err := os.MkdirAll(cfgDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(cfgDir) })
}

// ---------------------------------------------------------------------------
// QR code
// ---------------------------------------------------------------------------

func TestRenderQR(t *testing.T) {
	url := "https://login.tailscale.com/a/0123456789abcdef"
	mods, err := qrModules(url)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := renderQR(url)
	if err != nil {
		t.Fatal(err)
	}
	if want := (len(mods) + 1) / 2; len(lines) != want {
		t.Fatalf("rows = %d, want %d (two modules per row)", len(lines), want)
	}
	for i, l := range lines {
		if w := TextWidth(l); w != len(mods) {
			t.Fatalf("row %d is %d columns wide, want %d", i, w, len(mods))
		}
		if !strings.HasSuffix(l, ansiReset) {
			t.Fatalf("row %d does not reset its colours", i)
		}
	}
	// The quiet zone is light on every side.
	for i := 0; i < qrQuietZone; i++ {
		for x := range mods[i] {
			if mods[i][x] || mods[len(mods)-1-i][x] || mods[x][i] || mods[x][len(mods)-1-i] {
				t.Fatal("quiet zone contains dark modules")
			}
		}
	}
	// Explicit black and white TrueColor, so it scans on dark and light themes.
	if !strings.Contains(strings.Join(lines, ""), qrDark) || !strings.Contains(strings.Join(lines, ""), qrLitB) {
		t.Fatal("expected explicit TrueColor black/white")
	}
	if qrFits(lines, 20, 10, 12) {
		t.Fatal("a tiny terminal must not fit the QR code")
	}
	if !qrFits(lines, 200, 80, 12) {
		t.Fatal("a large terminal must fit the QR code")
	}
}

// ---------------------------------------------------------------------------
// Hostname
// ---------------------------------------------------------------------------

func TestNormalizeHostname(t *testing.T) {
	long := strings.Repeat("a", maxHostnameLen) // with the prefix it is too long
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "", want: "cloudvault"},
		{in: "   ", want: "cloudvault"},
		{in: "-", want: "cloudvault"},
		{in: "office", want: "cloudvault-office"},
		{in: "Office PC", want: "cloudvault-office-pc"},
		{in: "home.lab_01", want: "cloudvault-home-lab-01"},
		{in: "cloudvault-x", want: "cloudvault-x"},
		{in: "cloudvault-", want: "cloudvault"},
		{in: "CloudVault", want: "cloudvault"},
		{in: "cloudvault-cloudvault-x", want: "cloudvault-cloudvault-x"}, // only one prefix is stripped
		{in: "--my  server--", want: "cloudvault-my-server"},
		{in: "café!", want: "cloudvault-caf"},
		{in: "!!!", wantErr: true},
		{in: "@#$%", wantErr: true},
		{in: long, wantErr: true},
		{in: strings.Repeat("a", maxHostnameLen-len("cloudvault-")), want: "cloudvault-" + strings.Repeat("a", maxHostnameLen-len("cloudvault-"))},
	}
	for _, c := range cases {
		got, err := normalizeHostname(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("%q: expected an error, got %q", c.in, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%q: got %q, %v; want %q", c.in, got, err, c.want)
		}
		if len(got) > maxHostnameLen || !strings.HasPrefix(got, tailscaleHostnamePrefix) {
			t.Errorf("%q: %q breaks the rule", c.in, got)
		}
	}
}

func TestHostnameMigration(t *testing.T) {
	freshConfigDir(t)
	cfg := defaultConfig()
	cfg.MasterPassword = "test-password"
	cfg.TailscaleHostname = "myserver"
	data, _ := json.Marshal(cfg)
	if err := os.WriteFile(configFilePath(), data, 0600); err != nil {
		t.Fatal(err)
	}

	got := loadConfig()
	if got.TailscaleHostname != "cloudvault-myserver" {
		t.Fatalf("hostname = %q, want cloudvault-myserver", got.TailscaleHostname)
	}
	raw, _ := os.ReadFile(configFilePath())
	if !strings.Contains(string(raw), `"tailscale_hostname": "cloudvault-myserver"`) {
		t.Fatalf("the fixed hostname was not saved: %s", raw)
	}
	// A valid name is left alone; an unusable one falls back to the prefix.
	for stored, want := range map[string]string{"cloudvault-office": "cloudvault-office", "!!!": "cloudvault", "": "cloudvault"} {
		if fixed, _ := migrateHostname(stored); fixed != want {
			t.Errorf("migrate %q = %q, want %q", stored, fixed, want)
		}
	}
}

func TestTailscaleAPINormalizesHostname(t *testing.T) {
	freshConfigDir(t)
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/system/tailscale", strings.NewReader(body))
		w := httptest.NewRecorder()
		handleSystemTailscale(w, req)
		return w
	}
	w := post(`{"hostname":"My Server"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var resp struct {
		Hostname string `json:"hostname"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Hostname != "cloudvault-my-server" || loadConfig().TailscaleHostname != "cloudvault-my-server" {
		t.Fatalf("saved hostname %q / %q", resp.Hostname, loadConfig().TailscaleHostname)
	}
	if w := post(`{"hostname":"!!!"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid hostname: status %d", w.Code)
	}
	if loadConfig().TailscaleHostname != "cloudvault-my-server" {
		t.Fatal("an invalid hostname must not change the saved one")
	}
}

// ---------------------------------------------------------------------------
// Overwrite warning
// ---------------------------------------------------------------------------

func TestConfirmOverwriteLogin(t *testing.T) {
	running := tsServiceStatus{BackendState: tsStateRunning, LoginName: "user@example.com", Tailnet: "example.ts.net"}
	cases := []struct {
		name  string
		st    tsServiceStatus
		input string
		want  bool
		warn  bool
	}{
		{"not logged in", tsServiceStatus{BackendState: tsStateNeedsLogin}, "", true, false},
		{"stopped", tsServiceStatus{BackendState: tsStateStopped}, "no\n", true, false},
		{"running, yes", running, "yes\n", true, true},
		{"running, y", running, "y\n", false, true},
		{"running, YES", running, "YES\n", false, true},
		{"running, empty", running, "\n", false, true},
		{"running, EOF", running, "", false, true},
	}
	for _, c := range cases {
		var out bytes.Buffer
		got := confirmOverwriteLogin(&out, bufio.NewReader(strings.NewReader(c.input)), c.st)
		if got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
		text := out.String()
		if c.warn != strings.Contains(text, "OVERWRITES") {
			t.Errorf("%s: warning shown = %v, want %v", c.name, !c.warn, c.warn)
		}
		if c.warn && (!strings.Contains(text, "user@example.com (example.ts.net)") || !strings.Contains(text, "cloudvault-1")) {
			t.Errorf("%s: warning text incomplete:\n%s", c.name, text)
		}
	}
}

// ---------------------------------------------------------------------------
// Reset All Settings
// ---------------------------------------------------------------------------

func TestResetAllSettings(t *testing.T) {
	freshConfigDir(t)
	cfg := defaultConfig()
	cfg.MasterPassword = "test-password"
	storage := filepath.Join(testHome, "vault")
	cfg.StorageDir = storage
	if err := saveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(storage, 0755)
	_ = os.WriteFile(filepath.Join(storage, "keep.txt"), []byte("my file"), 0644)
	_ = os.MkdirAll(filepath.Join(storage, ".trash"), 0755)
	_ = os.WriteFile(filepath.Join(storage, ".trash", "old.txt"), []byte("trashed"), 0644)
	stateDir := getTailscaleStateDir()
	_ = os.MkdirAll(stateDir, 0700)
	_ = os.WriteFile(filepath.Join(stateDir, "tailscaled.state"), []byte("{}"), 0600)

	old := serverLocked.Load()
	t.Cleanup(func() { serverLocked.Store(old) })

	w := httptest.NewRecorder()
	handleSystemReset(w, httptest.NewRequest(http.MethodPost, "/api/system/reset", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(configFilePath()); !os.IsNotExist(err) {
		t.Fatal("the config file must be deleted")
	}
	if _, err := os.Stat(stateDir); !os.IsNotExist(err) {
		t.Fatal("the Tailscale state must be deleted")
	}
	for _, f := range []string{filepath.Join(storage, "keep.txt"), filepath.Join(storage, ".trash", "old.txt")} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("stored files must not be touched: %v", err)
		}
	}

	// The running server is locked: no sign-in, no API, no WebDAV.
	if !serverLocked.Load() {
		t.Fatal("server must be locked after a reset")
	}
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/fs/list", nil)
	req.Header.Set("Authorization", "Bearer "+masterPassword)
	authMiddleware(ok).ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("locked API: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	handleLogin(rec, httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"x"}`)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("locked login: %d", rec.Code)
	}

	// After the reset, a fresh config has no password (no built-in default).
	if loadConfig().MasterPassword != "" {
		t.Fatal("a reset config must not have a default password")
	}
}

func TestNoBuiltInPassword(t *testing.T) {
	if defaultConfig().MasterPassword != "" {
		t.Fatal("defaultConfig must not contain a master password")
	}
}

func TestFirstTimeSetupRequiresPassword(t *testing.T) {
	freshConfigDir(t)
	orig := stdinIsTerminal
	stdinIsTerminal = func() bool { return false }
	t.Cleanup(func() { stdinIsTerminal = orig })

	cfg := defaultConfig()
	var out bytes.Buffer
	in := "short\nlong-enough-1\ndifferent-one\nlong-enough-1\nlong-enough-1\n"
	if err := ensureMasterPassword(cfg, bufio.NewReader(strings.NewReader(in)), &out); err != nil {
		t.Fatalf("setup: %v\n%s", err, out.String())
	}
	if cfg.MasterPassword != "long-enough-1" || loadConfig().MasterPassword != "long-enough-1" {
		t.Fatal("the new password was not saved")
	}
	if !strings.Contains(out.String(), "at least 8") || !strings.Contains(out.String(), "do not match") {
		t.Fatalf("expected the length and mismatch messages:\n%s", out.String())
	}

	// No input: setup fails and nothing is saved.
	freshConfigDir(t)
	cfg = defaultConfig()
	if err := ensureMasterPassword(cfg, bufio.NewReader(strings.NewReader("")), &out); !errors.Is(err, errSetupAborted) {
		t.Fatalf("empty input: %v", err)
	}
	if cfg.MasterPassword != "" {
		t.Fatal("no password may be set without input")
	}
}

// ---------------------------------------------------------------------------
// Login flow (fake node)
// ---------------------------------------------------------------------------

type fakeLoginNode struct {
	mu         sync.Mutex
	state      string
	url        string
	starts     int
	forced     int
	onStart    func(n *fakeLoginNode)
	onForced   func(n *fakeLoginNode)
	afterPolls map[int]func(n *fakeLoginNode)
	polls      int
}

func (n *fakeLoginNode) LoginStatus() (string, string) {
	n.mu.Lock()
	n.polls++
	if f := n.afterPolls[n.polls]; f != nil {
		f(n)
	}
	defer n.mu.Unlock()
	return n.state, n.url
}

func (n *fakeLoginNode) StartLoginInteractive(context.Context) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.starts++
	if n.onStart != nil {
		n.onStart(n)
	}
	return nil
}

func (n *fakeLoginNode) RestartForceLogin() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.forced++
	if n.onForced != nil {
		n.onForced(n)
	}
	return nil
}

var fastTimings = loginTimings{poll: 5 * time.Millisecond, urlWait: 60 * time.Millisecond, forcedWait: 60 * time.Millisecond, callTimeout: time.Second}

func TestLoginFlowURLThenRunning(t *testing.T) {
	n := &fakeLoginNode{
		state:   tsStateNeedsLogin,
		onStart: func(n *fakeLoginNode) { n.url = "https://login.tailscale.com/a/test" },
		afterPolls: map[int]func(*fakeLoginNode){
			20: func(n *fakeLoginNode) { n.state = tsStateRunning },
		},
	}
	called := false
	err := runLoginFlow(context.Background(), n, fastTimings, func() error { called = true; return nil })
	if err != nil || !called {
		t.Fatalf("err=%v called=%v", err, called)
	}
	if n.starts != 1 || n.forced != 0 {
		t.Fatalf("starts=%d forced=%d; a URL arrived, so no forced login", n.starts, n.forced)
	}
}

func TestLoginFlowForcesLoginWhenNoURL(t *testing.T) {
	n := &fakeLoginNode{state: tsStateNeedsLogin}
	n.onForced = func(n *fakeLoginNode) {
		n.url = "https://login.tailscale.com/a/forced"
		n.afterPolls = map[int]func(*fakeLoginNode){n.polls + 5: func(n *fakeLoginNode) { n.state = tsStateRunning }}
	}
	if err := runLoginFlow(context.Background(), n, fastTimings, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if n.forced != 1 {
		t.Fatalf("forced = %d, want 1", n.forced)
	}
}

func TestLoginFlowGivesUpWithoutURL(t *testing.T) {
	n := &fakeLoginNode{state: tsStateNeedsLogin}
	err := runLoginFlow(context.Background(), n, fastTimings, func() error { t.Fatal("must not succeed"); return nil })
	if !errors.Is(err, errNoLoginURL) || n.forced != 1 {
		t.Fatalf("err=%v forced=%d", err, n.forced)
	}
}

func TestLoginFlowMachineAuthIsNotATimeout(t *testing.T) {
	n := &fakeLoginNode{state: tsStateNeedsMachineAuth}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err := runLoginFlow(ctx, n, fastTimings, func() error { return nil })
	if !errors.Is(err, context.DeadlineExceeded) || n.forced != 0 {
		t.Fatalf("waiting for approval must not force a new login: err=%v forced=%d", err, n.forced)
	}
}

func TestLoginFlowCancel(t *testing.T) {
	n := &fakeLoginNode{state: tsStateNeedsLogin, url: "https://login.tailscale.com/a/x"}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(30 * time.Millisecond); cancel() }()
	if err := runLoginFlow(ctx, n, fastTimings, func() error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestBeginLoginSavesOnlyOnSuccess(t *testing.T) {
	freshConfigDir(t)
	cfg := defaultConfig()
	cfg.MasterPassword = "test-password"
	cfg.TailscaleEnabled = false
	cfg.TailscaleAuthKey = "tskey-auth-stale-test"
	if err := saveConfig(cfg); err != nil {
		t.Fatal(err)
	}

	// Cancelled before completion: the saved config is unchanged.
	beginTailscaleLogin(&fakeLoginNode{state: tsStateNeedsLogin}, true)
	if active, _ := tailscaleLoginProgress(); !active {
		t.Fatal("login should be active")
	}
	cancelTailscaleLogin(false)
	time.Sleep(50 * time.Millisecond)
	if got := loadConfig(); got.TailscaleEnabled || got.TailscaleAuthKey == "" {
		t.Fatalf("a cancelled login changed the config: %+v", got)
	}

	// Completed: Tailscale enabled and the stale key cleared.
	beginTailscaleLogin(&fakeLoginNode{state: tsStateRunning}, true)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if active, errText := tailscaleLoginProgress(); !active {
			if errText != "" {
				t.Fatal(errText)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("login did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := loadConfig(); !got.TailscaleEnabled || got.TailscaleAuthKey != "" {
		t.Fatalf("after login: enabled=%v key=%q", got.TailscaleEnabled, got.TailscaleAuthKey)
	}
}

func TestLoginEndpointRefusesWhenLoggedIn(t *testing.T) {
	freshConfigDir(t)
	globalTailscaleMu.Lock()
	oldNode, oldHandler := globalEmbeddedTailscale, globalServerHandler
	globalEmbeddedTailscale = &EmbeddedTailscale{status: TailscaleLiveInfo{
		BackendState: tsStateRunning, Connected: true, LoginName: "user@example.com", Tailnet: "example.ts.net",
	}}
	globalServerHandler = http.NotFoundHandler()
	globalTailscaleMu.Unlock()
	t.Cleanup(func() {
		globalTailscaleMu.Lock()
		globalEmbeddedTailscale, globalServerHandler = oldNode, oldHandler
		globalTailscaleMu.Unlock()
	})

	w := httptest.NewRecorder()
	handleTailscaleLogin(w, httptest.NewRequest(http.MethodPost, "/api/system/tailscale/login", strings.NewReader(`{"force":false}`)))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "user@example.com") {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}

	// GET reports the new fields.
	w = httptest.NewRecorder()
	handleSystemTailscale(w, httptest.NewRequest(http.MethodGet, "/api/system/tailscale", nil))
	var st tsServiceStatus
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.BackendState != tsStateRunning || st.LoginName != "user@example.com" || st.Tailnet != "example.ts.net" {
		t.Fatalf("status fields: %+v", st)
	}
	if !strings.Contains(loginStateLine(st, nil), "Logged in as user@example.com (example.ts.net)") {
		t.Fatalf("state line: %q", loginStateLine(st, nil))
	}
}

func TestLoginStateLine(t *testing.T) {
	cases := map[string]tsServiceStatus{
		"Not logged in":              {BackendState: tsStateNeedsLogin},
		"Waiting for login approval": {BackendState: tsStateNeedsMachineAuth},
	}
	for want, st := range cases {
		if got := stripANSI(loginStateLine(st, nil)); !strings.Contains(got, want) {
			t.Errorf("%+v: %q", st, got)
		}
	}
	if got := stripANSI(loginStateLine(tsServiceStatus{}, errServiceDown)); !strings.Contains(got, "start it with [1] first") {
		t.Errorf("service down: %q", got)
	}
}

func TestCallServiceNotRunning(t *testing.T) {
	cfg := defaultConfig()
	cfg.ListenAddr = "127.0.0.1:1" // nothing listens there
	if _, _, err := callService(cfg, http.MethodGet, "/api/system/tailscale", nil, 2*time.Second); !errors.Is(err, errServiceDown) {
		t.Fatalf("err = %v, want errServiceDown", err)
	}
}
