package system

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"cloudvault/internal/config"
	"cloudvault/internal/tailscale"
)

// savedConfig writes a fresh config (password set, nothing listening on its
// address, storage in the test home) and returns it.
func savedConfig(t *testing.T) config.Config {
	t.Helper()
	cfg := freshConfig(t)
	cfg.ListenAddr = "127.0.0.1:1"
	cfg.StorageDir = t.TempDir()
	if err := config.SaveConfig(&cfg); err != nil {
		t.Fatal(err)
	}
	return *config.LoadConfig()
}

// fakeService replaces the service probes for one test: the service runs as
// pid, and once signalled a new process takes over (unless stuck).
func fakeService(t *testing.T, pid int, stuck, comesBack bool, signalErr error) *atomic.Int32 {
	t.Helper()
	var signals atomic.Int32
	var current atomic.Int64
	current.Store(int64(pid))
	prevStatus, prevSignal, prevOnline := serviceStatus, signalProcess, serviceOnline
	t.Cleanup(func() { serviceStatus, signalProcess, serviceOnline = prevStatus, prevSignal, prevOnline })
	serviceStatus = func() ServiceStatus {
		p := int(current.Load())
		return ServiceStatus{Active: p > 0, PID: p}
	}
	signalProcess = func(p int, sig syscall.Signal) error {
		if signalErr != nil {
			return signalErr
		}
		if p != pid || sig != syscall.SIGUSR1 {
			t.Errorf("signalled %d with %v", p, sig)
		}
		signals.Add(1)
		if !stuck {
			current.Store(int64(pid + 1))
		}
		return nil
	}
	serviceOnline = func(string) bool { return comesBack && current.Load() != int64(pid) }
	return &signals
}

func TestRestartNeedsNoSudo(t *testing.T) {
	savedConfig(t)
	sys := installFakeSystem(t)
	signals := fakeService(t, 4242, false, true, nil)
	if st := ReadServiceState(t.Context(), loadConfig()); st.NeedsSudo[ActRestart] {
		t.Fatal("a running service restarts without sudo")
	}
	msg, err := (Service{}).Restart(t.Context())
	if err != nil || signals.Load() != 1 || !strings.Contains(msg, "restarted") || sys.ran("systemctl") {
		t.Fatalf("restart: %q %v, %d signals, cmds %v", msg, err, signals.Load(), sys.cmds)
	}
}

func TestRestartFallsBackToSudo(t *testing.T) {
	tests := map[string]func(t *testing.T){
		"stopped": func(t *testing.T) { fakeService(t, 0, false, true, nil) },
		"refused": func(t *testing.T) { fakeService(t, 4242, false, true, syscall.EPERM) },
		"too old": func(t *testing.T) { fakeService(t, 4242, true, true, nil) },
	}
	for name, setup := range tests {
		t.Run(name, func(t *testing.T) {
			savedConfig(t)
			sys := installFakeSystem(t)
			setup(t)
			if _, err := (Service{}).Restart(t.Context()); err != nil || !sys.ran("systemctl restart cloudvault") {
				t.Fatalf("want the sudo restart, got %v (cmds %v)", err, sys.cmds)
			}
		})
	}

	t.Run("stopped needs sudo", func(t *testing.T) {
		fakeService(t, 0, false, true, nil)
		if st := ReadServiceState(t.Context(), savedConfig(t)); !st.NeedsSudo[ActRestart] {
			t.Fatal("a stopped service needs sudo to restart")
		}
	})

	// It stopped but never came back: a failure to report, not a reason to
	// restart again with sudo.
	t.Run("never came back", func(t *testing.T) {
		savedConfig(t)
		sys := installFakeSystem(t)
		fakeService(t, 4242, false, false, nil)
		if _, err := (Service{}).Restart(t.Context()); err == nil || sys.ran("systemctl restart") {
			t.Fatalf("a server that does not come back: %v (cmds %v)", err, sys.cmds)
		}
	})
}

func TestServiceActionsWhileStopped(t *testing.T) {
	savedConfig(t)
	if _, err := (Service{}).OpenWeb(t.Context()); err == nil || !strings.Contains(err.Error(), "start it with [3] Start the Server first") {
		t.Fatalf("open web: %v", err)
	}
	if _, err := (tailscale.Remote{}).Login(t.Context()); err == nil {
		t.Fatal("login needs the service")
	}
}

func TestSetListen(t *testing.T) {
	savedConfig(t)
	for _, bad := range []string{"not-an-address", "127.0.0.1:0", "127.0.0.1:99999"} {
		if _, err := (Service{}).SetListen(t.Context(), bad); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
	if msg, err := (Service{}).SetListen(t.Context(), "127.0.0.1:18082"); err != nil || !strings.Contains(msg, "port changed") {
		t.Fatalf("a port change mentions the firewall: %q %v", msg, err)
	}
	if got := config.LoadConfig().ListenAddr; got != "127.0.0.1:18082" {
		t.Fatalf("saved %q", got)
	}
}

func TestSettingsSaveAndRefuse(t *testing.T) {
	savedConfig(t)
	s := Settings{}
	if _, err := s.SetPassword(t.Context(), ""); err == nil {
		t.Error("an empty password must be refused")
	}
	if _, err := s.SetTranscode(t.Context(), "invalid-gpu"); err == nil {
		t.Error("an unknown encoder must be refused")
	}
	if !config.VerifyPassword("test-password", config.LoadConfig().MasterPassword) {
		t.Fatal("refused values must not be saved")
	}
	if msg, err := s.SetPassword(t.Context(), "a"); err != nil || msg == "" {
		t.Fatalf("password: %q %v", msg, err)
	}
	if msg, err := s.SetTranscode(t.Context(), "nvenc"); err != nil || !strings.Contains(msg, "applies when the server starts") {
		t.Fatalf("transcode: %q %v", msg, err)
	}
	got := config.LoadConfig()
	if !config.VerifyPassword("a", got.MasterPassword) || got.HardwareAccel != "nvenc" {
		t.Fatalf("saved: %+v", got)
	}
}

func TestSettingsJunkFilter(t *testing.T) {
	savedConfig(t)
	s := Settings{}
	if !config.LoadConfig().IgnoreOSJunk {
		t.Fatal("the junk file filter must be ON by default")
	}
	if msg, err := s.SetJunk(t.Context(), "on"); err != nil || !strings.Contains(msg, "already ON") {
		t.Fatalf("choosing the current value changes nothing: %q %v", msg, err)
	}
	msg, err := s.SetJunk(t.Context(), "off")
	if err != nil || !strings.Contains(msg, "OFF") || config.LoadConfig().IgnoreOSJunk {
		t.Fatalf("off: %q %v", msg, err)
	}
	if !strings.Contains(msg, "applies when the server starts") {
		t.Fatalf("a stopped server is not restarted: %q", msg)
	}
	if _, err := s.SetJunk(t.Context(), "maybe"); err == nil || config.LoadConfig().IgnoreOSJunk {
		t.Fatalf("a value that is neither on nor off must be refused: %v", err)
	}
}

func TestSettingsWebappWhileStopped(t *testing.T) {
	savedConfig(t)
	msg, err := (Settings{}).SetWebapp(t.Context(), "off")
	if err != nil || !strings.Contains(msg, "OFF") || config.LoadConfig().WebappEnabled {
		t.Fatalf("off: %q %v", msg, err)
	}
}

// A saved restart setting restarts a running server and says so; a failed
// restart says the value is saved but not in effect.
func TestApplyByRestart(t *testing.T) {
	cfg := savedConfig(t)
	installFakeSystem(t)
	fakeService(t, 4242, false, true, nil)
	serviceOnline = func(string) bool { return true }
	if msg, err := applyByRestart(cfg, "Saved."); err != nil || !strings.Contains(msg, "The server restarted and uses it now") {
		t.Fatalf("success: %q %v", msg, err)
	}

	// The server stops when asked but never answers again.
	var signalled atomic.Bool
	serviceStatus = func() ServiceStatus {
		if signalled.Load() {
			return ServiceStatus{Active: true, PID: 4243}
		}
		return ServiceStatus{Active: true, PID: 4242}
	}
	signalProcess = func(int, syscall.Signal) error { signalled.Store(true); return nil }
	serviceOnline = func(string) bool { return !signalled.Load() }
	_, err := applyByRestart(cfg, "Saved.")
	for _, want := range []string{"It is saved", "did not restart", "still uses the old value", "[8] Restart Server"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("failed restart: %v does not say %q", err, want)
		}
	}
}

// The storage settings are checked against the real disk of the temporary
// storage folder before they are saved.
func TestSettingsStorageLimits(t *testing.T) {
	savedConfig(t)
	s := Settings{}
	limits, err := s.Limits()
	if err != nil || limits.FreeBytes <= 0 {
		t.Fatalf("Limits: %+v %v", limits, err)
	}
	freeMB := limits.FreeBytes >> 20
	if _, err := s.SetStorageLimit(t.Context(), "lots"); err == nil {
		t.Error("an unreadable size must be refused")
	}
	if _, err := s.SetDiskReserve(t.Context(), "-1"); err == nil {
		t.Error("a negative reserve must be refused")
	}
	for _, v := range []string{"100MB", strconv.FormatInt(freeMB*4, 10)} {
		if _, err := s.SetStorageLimit(t.Context(), v); err == nil {
			t.Errorf("storage limit %s must be refused", v)
		}
		c, err := s.CheckStorageLimit(v)
		if err != nil || !c.OutOfRange || !c.Fits || c.NearestMB < c.MinMB || c.NearestMB > c.MaxMB {
			t.Errorf("check %s: %+v %v", v, c, err)
		}
	}
	for _, v := range []string{"499", strconv.FormatInt(freeMB+1024, 10)} {
		if _, err := s.SetDiskReserve(t.Context(), v); err == nil {
			t.Errorf("reserve %s must be refused", v)
		}
	}
	if got := config.LoadConfig(); got.StorageLimitMB != 0 || got.DiskReserveMB != config.DefaultDiskReserveMB {
		t.Fatalf("refused values were saved: limit %d reserve %d", got.StorageLimitMB, got.DiskReserveMB)
	}
	if c, err := s.CheckStorageLimit("0"); err != nil || !c.Unchanged {
		t.Fatalf("Max Storage is the saved value: %+v %v", c, err)
	}

	if freeMB < 2*1024 {
		t.Skipf("only %d MB free on the test disk", freeMB)
	}
	if msg, err := s.SetDiskReserve(t.Context(), "500MB"); err != nil || !strings.Contains(msg, "500 MB") {
		t.Fatalf("reserve 500MB: %q %v", msg, err)
	}
	if msg, err := s.SetStorageLimit(t.Context(), "1GB"); err != nil || !strings.Contains(msg, "1 GB") {
		t.Fatalf("limit 1GB: %q %v", msg, err)
	}
	if got := config.LoadConfig(); got.StorageLimitMB != 1024 || got.DiskReserveMB != 500 {
		t.Fatalf("saved: limit %d reserve %d", got.StorageLimitMB, got.DiskReserveMB)
	}
	if c, err := s.CheckReserve(strconv.FormatInt(freeMB-100, 10)); err != nil || !c.LimitSqueezed {
		t.Fatalf("a reserve that leaves less than the limit is flagged: %+v %v", c, err)
	}
	if msg, err := s.SetStorageLimit(t.Context(), "0"); err != nil || !strings.Contains(msg, "Max Storage") {
		t.Fatalf("Max Storage: %q %v", msg, err)
	}
}

func TestResetAllWhileServiceDown(t *testing.T) {
	savedConfig(t)
	if err := os.MkdirAll(tailscale.DefaultStateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := (Settings{ExtraCleanupPaths: []string{tailscale.DefaultStateDir()}}).ResetAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tailscale.DefaultStateDir()); !os.IsNotExist(err) {
		t.Fatal("the Tailscale identity is deleted")
	}
	if config.LoadConfig().MasterPassword != "" {
		t.Fatal("no password after a reset")
	}
}

func TestSudoErrorIsOneLine(t *testing.T) {
	t.Parallel()
	err := sudoError(errors.New("exit status 1"), []byte("line one\nsudo: a password is required\n"))
	if err == nil || err.Error() != "sudo: a password is required" {
		t.Fatalf("%v", err)
	}
	if sudoError(nil, []byte("x")) != nil {
		t.Fatal("no error")
	}
}

func TestStorageProblem(t *testing.T) {
	dir := t.TempDir()
	file := dir + "/file"
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{"": "not set", dir: "", dir + "/missing": "folder missing", file: "not a folder"} {
		if got := storageProblem(in); got != want {
			t.Errorf("storageProblem(%q) = %q, want %q", in, got, want)
		}
	}
}
