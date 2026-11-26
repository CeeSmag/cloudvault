package tray

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// TestMain isolates all tray tests from the live desktop session and real /proc
// so running `go test ./internal/tray` can never signal or interfere with the
// user's running desktop tray icon.
func TestMain(m *testing.M) {
	fakeProc, err := os.MkdirTemp("", "cloudvault-tray-test-proc-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "TestMain:", err)
		os.Exit(1)
	}
	procRoot = fakeProc
	killProcess = func(pid int, sig syscall.Signal) error {
		return fmt.Errorf("killProcess blocked in tests: pid=%d sig=%v", pid, sig)
	}
	code := m.Run()
	_ = os.RemoveAll(fakeProc) // best effort cleanup of temp test dir
	os.Exit(code)
}

func TestTerminalCommandPrefersDesktopTerminal(t *testing.T) {
	bin := t.TempDir()
	for _, name := range []string{"konsole", "kgx", "xterm", "xfce4-terminal"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("TERMINAL", "")

	cases := map[string][]string{
		"KDE":          {"konsole", "-e", "/x/cloudvault", "--dashboard"},
		"ubuntu:GNOME": {"kgx", "--", "/x/cloudvault", "--dashboard"},
		"XFCE":         {"xfce4-terminal", "-x", "/x/cloudvault", "--dashboard"},
		"SWAY":         {"konsole", "-e", "/x/cloudvault", "--dashboard"},
	}
	for desktop, want := range cases {
		t.Setenv("XDG_CURRENT_DESKTOP", desktop)
		cmd, err := TerminalCommand([]string{"/x/cloudvault", "--dashboard"})
		if err != nil {
			t.Fatalf("%s: %v", desktop, err)
		}
		got := append([]string{filepath.Base(cmd.Path)}, cmd.Args[1:]...)
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("%s: got %q, want %q", desktop, got, want)
		}
	}

	// $TERMINAL overrides DE fallback when installed.
	t.Setenv("XDG_CURRENT_DESKTOP", "KDE")
	t.Setenv("TERMINAL", "xterm")
	cmd, err := TerminalCommand([]string{"/x/cloudvault", "--dashboard"})
	if err != nil {
		t.Fatalf("TERMINAL=xterm: %v", err)
	}
	if filepath.Base(cmd.Path) != "xterm" {
		t.Fatalf("expected xterm from $TERMINAL, got %q", cmd.Path)
	}

	// xdg-terminal-exec takes highest priority when present.
	if err := os.WriteFile(filepath.Join(bin, "xdg-terminal-exec"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd, err = TerminalCommand([]string{"/x/cloudvault", "--dashboard"})
	if err != nil {
		t.Fatalf("xdg-terminal-exec: %v", err)
	}
	if filepath.Base(cmd.Path) != "xdg-terminal-exec" {
		t.Fatalf("expected xdg-terminal-exec, got %q", cmd.Path)
	}

	t.Setenv("TERMINAL", "")
	t.Setenv("PATH", t.TempDir())
	if _, err := TerminalCommand([]string{"x"}); err == nil {
		t.Error("expected an error when no terminal is installed")
	}
}

func TestTrayAutostartEntryAndXDGPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")

	exe := "/opt/Cloud Vault/100%/cloudvault"
	if err := InstallAutostart(home, exe, os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(AutostartPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("autostart file mode = %o, want 0644", info.Mode().Perm())
	}
	data, err := os.ReadFile(AutostartPath(home))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{
		"Version=1.0",
		"TryExec=/opt/Cloud Vault/100%/cloudvault",
		`Exec="/opt/Cloud Vault/100%%/cloudvault" --tray`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("autostart entry missing %q:\n%s", want, text)
		}
	}

	RemoveAutostart(home)
	if _, err := os.Stat(AutostartPath(home)); !os.IsNotExist(err) {
		t.Fatal("autostart entry was not removed")
	}

	// Rename failure when the target .desktop path is an existing directory must fail and clean up.
	dirTarget := AutostartPath(home)
	if err := os.MkdirAll(dirTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := InstallAutostart(home, exe, -1, -1); err == nil {
		t.Fatal("expected InstallAutostart error when target path is a directory")
	}
	entries, err := os.ReadDir(filepath.Dir(dirTarget))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			t.Fatalf("leftover temp file after failed InstallAutostart: %s", e.Name())
		}
	}
	_ = os.RemoveAll(dirTarget)

	// Absolute XDG_CONFIG_HOME is honored when home matches $HOME or is empty.
	customXDG := filepath.Join(home, "custom-xdg")
	t.Setenv("XDG_CONFIG_HOME", customXDG)
	if got, want := AutostartPath(home), filepath.Join(customXDG, "autostart", AutostartFileName); got != want {
		t.Fatalf("AutostartPath(home) = %q, want %q", got, want)
	}
	if got, want := AutostartPath(""), filepath.Join(customXDG, "autostart", AutostartFileName); got != want {
		t.Fatalf("AutostartPath('') = %q, want %q", got, want)
	}
	// A different home (e.g. SUDO_USER) is NOT redirected to caller's XDG_CONFIG_HOME.
	otherHome := t.TempDir()
	if got, want := AutostartPath(otherHome), filepath.Join(otherHome, ".config", "autostart", AutostartFileName); got != want {
		t.Fatalf("AutostartPath(otherHome) = %q, want %q", got, want)
	}
	// Relative XDG_CONFIG_HOME is ignored per spec.
	t.Setenv("XDG_CONFIG_HOME", "relative/cfg")
	if got, want := AutostartPath(home), filepath.Join(home, ".config", "autostart", AutostartFileName); got != want {
		t.Fatalf("AutostartPath(relative) = %q, want %q", got, want)
	}
}

func TestHasGraphicalSessionAndDesktopExecQuote(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	if HasGraphicalSession() {
		t.Errorf("expected false when neither DISPLAY nor WAYLAND_DISPLAY is set")
	}
	// StartTrayNow must be a safe no-op with no graphical session.
	StartTrayNow("/nonexistent/cloudvault")

	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	if !HasGraphicalSession() {
		t.Errorf("expected true when WAYLAND_DISPLAY is set")
	}

	if got := DesktopExecQuote("/usr/bin/cloudvault"); got != "/usr/bin/cloudvault" {
		t.Errorf("plain path was modified: %q", got)
	}
	if got := DesktopExecQuote(`/opt/my "vault"/$bin`); got != `"/opt/my \"vault\"/\$bin"` {
		t.Errorf("quoted path = %q", got)
	}
	if got := DesktopExecQuote(`/opt/100%vault/cloudvault`); got != `/opt/100%%vault/cloudvault` {
		t.Errorf("percent path = %q", got)
	}
	if got := DesktopExecQuote(`/opt/a&b/cloudvault`); got != `"/opt/a&b/cloudvault"` {
		t.Errorf("ampersand path = %q", got)
	}
}

func TestStopTrayProcessesFiltersByUIDAndArgv(t *testing.T) {
	fakeProc := t.TempDir()
	prevProc, prevKill, prevUID, prevSelf := procRoot, killProcess, currentEUID, selfPID
	t.Cleanup(func() {
		procRoot, killProcess, currentEUID, selfPID = prevProc, prevKill, prevUID, prevSelf
	})

	procRoot = fakeProc
	selfPID = func() int { return 100 }
	currentEUID = os.Geteuid

	mkProc := func(pid string, cmdline string) {
		dir := filepath.Join(fakeProc, pid)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(cmdline), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mkProc("1", "/usr/bin/cloudvault\x00--tray\x00")                 // PID 1 (init) -> never kill
	mkProc("100", "/usr/bin/cloudvault\x00--tray\x00")               // self -> skip
	mkProc("201", "/home/u/.local/lib/cloudvault/cloudvault\x00--tray\x00")
	mkProc("202", "/home/u/.local/lib/cloudvault/cloudvault\x00--debug\x00--tray\x00") // reordered flag -> match!
	mkProc("203", "/home/u/.local/lib/cloudvault/cloudvault\x00--server\x00")          // server -> skip
	mkProc("204", "/usr/bin/other\x00--tray\x00")                                      // other binary -> skip

	var killed []int
	killProcess = func(pid int, sig syscall.Signal) error {
		if sig != syscall.SIGTERM {
			t.Errorf("unexpected signal %v for pid %d", sig, pid)
		}
		killed = append(killed, pid)
		return nil
	}

	StopTrayProcesses()
	if len(killed) != 2 || !((killed[0] == 201 && killed[1] == 202) || (killed[0] == 202 && killed[1] == 201)) {
		t.Fatalf("killed = %v, want [201 202]", killed)
	}

	// Changing currentEUID to a different UID must skip all processes owned by the test user.
	killed = nil
	currentEUID = func() int { return os.Geteuid() + 1 }
	StopTrayProcesses()
	if len(killed) != 0 {
		t.Fatalf("UID filter failed: killed = %v, want empty", killed)
	}
}

type fakeTrayUI struct {
	mu      sync.Mutex
	tooltip string
	status  string
	icons   int
	quits   int
}

func (f *fakeTrayUI) setIcon([]byte) {
	f.mu.Lock()
	f.icons++
	f.mu.Unlock()
}
func (f *fakeTrayUI) setTooltip(tip string) {
	f.mu.Lock()
	f.tooltip = tip
	f.mu.Unlock()
}
func (f *fakeTrayUI) setStatusTitle(title string) {
	f.mu.Lock()
	f.status = title
	f.mu.Unlock()
}
func (f *fakeTrayUI) quit() {
	f.mu.Lock()
	f.quits++
	f.mu.Unlock()
}

func TestTrayRunnerPollAndMenuLifecycle(t *testing.T) {
	var ticks atomic.Int32
	var online atomic.Bool
	var dashClicks, webClicks, debugLogs atomic.Int32

	r := newTrayRunner(context.Background(), Callbacks{
		CheckStatus: func() (bool, error) {
			ticks.Add(1)
			if online.Load() {
				return true, nil
			}
			return false, errors.New("offline")
		},
		LaunchDash: func() { dashClicks.Add(1) },
		LaunchWeb:  func() { webClicks.Add(1) },
		LogDebug:   func(string, ...any) { debugLogs.Add(1) },
	})
	r.pollInterval = 2 * time.Millisecond

	ui := &fakeTrayUI{}
	dashCh := make(chan struct{}, 1)
	webCh := make(chan struct{}, 1)
	quitCh := make(chan struct{}, 1)

	r.wg.Add(2)
	go func() { defer r.wg.Done(); r.handleMenuEvents(ui, dashCh, webCh, quitCh) }()
	go func() { defer r.wg.Done(); r.pollStatusLoop(ui) }()

	// Wait for 5 steady offline ticks: ticks 0,1,2 update (3 times), ticks 3,4 skip updates.
	waitUntil := func(cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
		t.Fatal("condition timed out")
	}
	waitUntil(func() bool { return ticks.Load() >= 5 })
	ui.mu.Lock()
	offlineIcons := ui.icons
	offlineStatus := ui.status
	offlineTip := ui.tooltip
	ui.mu.Unlock()
	if offlineStatus != "● Server is stopped" || offlineTip != "CloudVault: server is stopped" {
		t.Fatalf("offline state = (%q, %q)", offlineStatus, offlineTip)
	}
	if offlineIcons != 3 {
		t.Fatalf("steady offline icons updates = %d, want 3 (ticks 0..2 only)", offlineIcons)
	}
	if debugLogs.Load() < 1 {
		t.Fatal("expected CheckStatus error to be logged via LogDebug")
	}

	// Wait through tick 10 (periodic refresh even when status unchanged).
	waitUntil(func() bool { return ticks.Load() >= 12 })
	ui.mu.Lock()
	afterRefreshIcons := ui.icons
	ui.mu.Unlock()
	if afterRefreshIcons != 4 {
		t.Fatalf("icons after tick 10 refresh = %d, want 4", afterRefreshIcons)
	}

	// Transition to online + menu actions.
	dashCh <- struct{}{}
	webCh <- struct{}{}
	online.Store(true)
	waitUntil(func() bool {
		ui.mu.Lock()
		defer ui.mu.Unlock()
		return ui.status == "● Server is running" && dashClicks.Load() == 1 && webClicks.Load() == 1
	})

	quitCh <- struct{}{}
	r.onExit() // must return promptly with all goroutines stopped

	ui.mu.Lock()
	defer ui.mu.Unlock()
	if ui.quits != 1 {
		t.Fatalf("quits = %d, want 1", ui.quits)
	}
	if ui.tooltip != "CloudVault: server is running" || ui.status != "● Server is running" {
		t.Fatalf("final state = (%q, %q)", ui.tooltip, ui.status)
	}
}

func TestWaitForWatcherAndSystrayIcon(t *testing.T) {
	// Immediate success
	if err := waitForWatcher(context.Background(), time.Second, time.Millisecond, func() (bool, error) {
		return true, nil
	}); err != nil {
		t.Fatalf("expected immediate watcher success, got %v", err)
	}

	// Context cancellation stops waiting immediately
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := waitForWatcher(ctx, 5*time.Second, time.Millisecond, func() (bool, error) {
		return false, nil
	}); err == nil {
		t.Fatal("expected error on cancelled context")
	}

	// Timeout returns helpful error
	if err := waitForWatcher(context.Background(), 10*time.Millisecond, 2*time.Millisecond, func() (bool, error) {
		return false, nil
	}); err == nil || !strings.Contains(err.Error(), "AppIndicator") {
		t.Fatalf("expected AppIndicator timeout hint, got %v", err)
	}

	// Verify SystrayIcon pixel conversion math on a synthetic 2x2 NRGBA PNG.
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	src.SetNRGBA(0, 0, color.NRGBA{R: 0, G: 0, B: 0, A: 0})       // transparent -> stays 0
	src.SetNRGBA(1, 0, color.NRGBA{R: 100, G: 50, B: 25, A: 128}) // semi-transparent -> ceil(v*255/a)
	src.SetNRGBA(0, 1, color.NRGBA{R: 200, G: 100, B: 50, A: 255})
	src.SetNRGBA(1, 1, color.NRGBA{R: 10, G: 20, B: 30, A: 64})
	var inBuf bytes.Buffer
	if err := png.Encode(&inBuf, src); err != nil {
		t.Fatal(err)
	}
	outBytes := SystrayIcon(inBuf.Bytes())
	decoded, err := png.Decode(bytes.NewReader(outBytes))
	if err != nil {
		t.Fatalf("decoded SystrayIcon output: %v", err)
	}
	nrgba64, ok := decoded.(*image.NRGBA64)
	if !ok {
		t.Fatalf("expected *image.NRGBA64, got %T", decoded)
	}
	if p := nrgba64.NRGBA64At(0, 0); p != (color.NRGBA64{}) {
		t.Fatalf("transparent pixel (0,0) = %+v, want zero", p)
	}
	// At (1,0): a=128 => ceil(100*255/128)=200, ceil(50*255/128)=100, ceil(25*255/128)=50, A=128*257=32896
	wantSemi := color.NRGBA64{R: 200, G: 100, B: 50, A: 128 * 257}
	if p := nrgba64.NRGBA64At(1, 0); p != wantSemi {
		t.Fatalf("semi pixel (1,0) = %+v, want %+v", p, wantSemi)
	}
	// At (0,1): a=255 => R=200, G=100, B=50, A=65535
	wantOpaque := color.NRGBA64{R: 200, G: 100, B: 50, A: 65535}
	if p := nrgba64.NRGBA64At(0, 1); p != wantOpaque {
		t.Fatalf("opaque pixel (0,1) = %+v, want %+v", p, wantOpaque)
	}
	// At (1,1): a=64 => ceil(10*255/64)=40, ceil(20*255/64)=80, ceil(30*255/64)=120, A=64*257=16448
	wantLow := color.NRGBA64{R: 40, G: 80, B: 120, A: 64 * 257}
	if p := nrgba64.NRGBA64At(1, 1); p != wantLow {
		t.Fatalf("low-alpha pixel (1,1) = %+v, want %+v", p, wantLow)
	}

	// Embedded icons decode cleanly; invalid bytes pass through unchanged.
	if out := SystrayIcon(trayIconOn); len(out) == 0 {
		t.Fatal("SystrayIcon(trayIconOn) returned empty")
	}
	if out := SystrayIcon([]byte("not-a-png")); string(out) != "not-a-png" {
		t.Fatalf("invalid png was altered: %q", out)
	}
}

func TestTrayDisabledWithoutDesktop(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	if reason := TrayUnavailableReason(); !strings.Contains(reason, "no desktop session") {
		t.Fatalf("TrayUnavailableReason = %q, want no desktop session", reason)
	}
}
