package system

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/rows"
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
	if _, err := (Service{}).OpenWeb(t.Context()); err == nil || !strings.Contains(err.Error(), "Start it first: "+rows.Start) {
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
	if msg, err := (Service{}).SetListen(t.Context(), "127.0.0.1:18082"); err != nil || !strings.Contains(msg, rows.Firewall) {
		t.Fatalf("a port change mentions the firewall: %q %v", msg, err)
	}
	if got := config.LoadConfig().ListenAddr; got != "127.0.0.1:18082" {
		t.Fatalf("saved %q", got)
	}
}

func TestSettingsSaveAndRefuse(t *testing.T) {
	savedConfig(t)
	s := Settings{}
	for _, short := range []string{"", "7 chars"} {
		if _, err := s.SetPassword(t.Context(), short); err == nil {
			t.Errorf("the password %q must be refused", short)
		}
	}
	if _, err := s.SetTranscode(t.Context(), "invalid-gpu"); err == nil {
		t.Error("an unknown encoder must be refused")
	}
	if !config.VerifyPassword("test-password", config.LoadConfig().MasterPassword) {
		t.Fatal("refused values must not be saved")
	}
	if msg, err := s.SetPassword(t.Context(), "8 letter"); err != nil || msg == "" {
		t.Fatalf("password: %q %v", msg, err)
	}
	if msg, err := s.SetTranscode(t.Context(), "nvenc"); err != nil || !strings.Contains(msg, "on the next start") {
		t.Fatalf("transcode: %q %v", msg, err)
	}
	got := config.LoadConfig()
	if !config.VerifyPassword("8 letter", got.MasterPassword) || got.HardwareAccel != "nvenc" {
		t.Fatalf("saved: %+v", got)
	}
}

func TestSettingsJunkFilter(t *testing.T) {
	savedConfig(t)
	s := Settings{}
	if !config.LoadConfig().IgnoreOSJunk {
		t.Fatal("the junk file filter must be ON by default")
	}
	if msg, err := s.SetJunk(t.Context(), "on"); err != nil || !strings.Contains(msg, "already on") {
		t.Fatalf("choosing the current value changes nothing: %q %v", msg, err)
	}
	msg, err := s.SetJunk(t.Context(), "off")
	if err != nil || !strings.Contains(msg, "Junk file filter disabled") || config.LoadConfig().IgnoreOSJunk {
		t.Fatalf("off: %q %v", msg, err)
	}
	if !strings.Contains(msg, "on the next start") {
		t.Fatalf("a stopped server is not restarted: %q", msg)
	}
	if _, err := s.SetJunk(t.Context(), "maybe"); err == nil || config.LoadConfig().IgnoreOSJunk {
		t.Fatalf("a value that is neither on nor off must be refused: %v", err)
	}
}

func TestSettingsWebappWhileStopped(t *testing.T) {
	savedConfig(t)
	msg, err := (Settings{}).SetWebapp(t.Context(), "off")
	if err != nil || !strings.Contains(msg, "Web app disabled") || config.LoadConfig().WebappEnabled {
		t.Fatalf("off: %q %v", msg, err)
	}
}

// A saved restart setting restarts a running server and says so; when the
// server does not come back, it says that none runs any more.
func TestApplyByRestart(t *testing.T) {
	cfg := savedConfig(t)
	installFakeSystem(t)
	fakeService(t, 4242, false, true, nil)
	serviceOnline = func(string) bool { return true }
	out := follow(t)
	if msg, err := applyByRestart(t.Context(), cfg, "Saved."); err != nil || !strings.Contains(msg, "Applied: the service has restarted") {
		t.Fatalf("success: %q %v", msg, err)
	}
	out.requireSteps("Stop the service > Start the service", "Start the service")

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
	_, err := applyByRestart(t.Context(), cfg, "Saved.")
	for _, want := range []string{"Saved", "did not start again", rows.Diagnostics, rows.Start} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("failed restart: %v does not say %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "still uses the old value") {
		t.Errorf("no server uses any value now: %v", err)
	}
}

// A running server is not stopped for a restart that is known to end with no
// server: its folder is gone, and the next start refuses.
func TestRestartLeavesAServerThatCouldNotStartAgain(t *testing.T) {
	gone(t)
	if err := CheckStorageFolder(loadConfig()); err == nil {
		t.Fatal("the folder is not gone")
	}
	installFakeSystem(t)
	signals := fakeService(t, 4242, false, false, nil) // it stops, and does not come back
	_, err := (Service{}).Restart(t.Context())
	if n := signals.Load(); n != 0 {
		t.Errorf("the running server was stopped (%d signal), though the start is known to be refused", n)
	}
	if err == nil || !strings.Contains(err.Error(), "disk") {
		t.Errorf("the message does not say why: %v", err)
	}
}

// A setting that is saved while the folder is gone does not stop the server for
// its restart, nor does it say of a stopped one that it uses the old value.
func TestASettingLeavesAServerThatCouldNotStartAgain(t *testing.T) {
	cfg := gone(t)
	installFakeSystem(t)
	signals := fakeService(t, 4242, false, false, nil)
	prev := serviceOnline
	serviceOnline = func(string) bool { return signals.Load() == 0 } // it runs until it is asked to restart
	t.Cleanup(func() { serviceOnline = prev })
	_, err := applyByRestart(t.Context(), cfg, "Upload workers set to 4.")
	if err == nil {
		t.Fatal("it cannot have worked")
	}
	if signals.Load() > 0 && strings.Contains(err.Error(), "still uses the old value") {
		t.Errorf("no server runs any more, but: %v", err)
	}
}

// Whatever keeps a server from starting is found before the running one is stopped.
func TestRestartLooksForWhatWouldKeepTheServerFromStarting(t *testing.T) {
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	save := func(t *testing.T, change func(*config.Config)) {
		if err := config.Update(change); err != nil {
			t.Fatal(err)
		}
	}
	listen := func(addr string) func(*testing.T) {
		return func(t *testing.T) { save(t, func(c *config.Config) { c.ListenAddr = addr }) }
	}
	tests := map[string]struct {
		prepare func(*testing.T)
		runsOn  string // what the running server says it listens on
		why     string // "" when nothing keeps it from starting
	}{
		"nothing": {func(*testing.T) {}, "127.0.0.1:1", ""},
		"settings damaged": {func(t *testing.T) {
			if err := os.WriteFile(config.ConfigFilePath(), []byte(`{"listen_addr": `), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "", ": JSON syntax error in line 1"},
		"settings unreadable": {func(t *testing.T) {
			if err := errors.Join(os.Remove(config.ConfigFilePath()), os.Mkdir(config.ConfigFilePath(), 0o700)); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Remove(config.ConfigFilePath()) })
		}, "", "invalid configuration file"},
		"no password": {func(t *testing.T) { save(t, func(c *config.Config) { c.MasterPassword = "" }) }, "", "the master password is not set"},
		"a file for a folder": {func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "file")
			if err := os.WriteFile(file, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			save(t, func(c *config.Config) { c.StorageDir = file })
		}, "", "not a directory"},
		"a trash that cannot be made": {func(t *testing.T) { // its disk is away, and the place is the system's
			media := filepath.Join(t.TempDir(), "media")
			if err := os.Mkdir(media, 0o555); err != nil {
				t.Fatal(err)
			}
			save(t, func(c *config.Config) { c.TrashDir = filepath.Join(media, "disk", "trash") })
		}, "", "failed to create trash dir"},
		"another program's port":  {listen(other.Addr().String()), "127.0.0.1:1", "in use by another process"},
		"its own port":            {listen(other.Addr().String()), other.Addr().String(), ""},
		"a port nobody speaks of": {listen(other.Addr().String()), "", ""},
		"no address of this PC":   {listen("192.0.2.1:9"), "192.0.2.1:9", "not an IP address of this host"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			savedConfig(t)
			tt.prepare(t)
			installFakeSystem(t)
			signals := fakeService(t, 4242, false, true, nil)
			prev := runningListenAddr
			runningListenAddr = func() string { return tt.runsOn }
			t.Cleanup(func() { runningListenAddr = prev })
			_, err := (Service{}).Restart(t.Context())
			if tt.why == "" {
				if err != nil || signals.Load() != 1 {
					t.Fatalf("restart: %v, %d signals", err, signals.Load())
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.why) || !strings.Contains(err.Error(), "service not restarted") || signals.Load() != 0 {
				t.Fatalf("restart: %v, %d signals", err, signals.Load())
			}
		})
	}
}

// The storage settings are checked against the real disk of the temporary
// storage folder before they are saved.
func TestSettingsStorageLimits(t *testing.T) {
	savedConfig(t)
	s := Settings{}
	disk := ReadDisk(config.ResolveStorageDir(loadConfig().StorageDir))
	if !disk.Readable {
		t.Fatal("the test disk cannot be read")
	}
	freeMB := disk.FreeBytes >> 20
	if _, err := s.SetStorageLimit(t.Context(), "lots"); err == nil {
		t.Error("an unreadable size must be refused")
	}
	if _, err := s.SetDiskReserve(t.Context(), "-1"); err == nil {
		t.Error("a negative reserve must be refused")
	}
	for _, v := range []string{"100MB", strconv.FormatInt(freeMB*4, 10)} {
		if _, err := s.SetStorageLimit(t.Context(), v); err == nil || !strings.Contains(err.Error(), "the storage limit cannot be") {
			t.Errorf("storage limit %s must be refused, with what is allowed: %v", v, err)
		}
		if w := s.ReadSettings(loadConfig()).LimitWarning(false, v); w != "" {
			t.Errorf("%s is refused, and yet asked about: %s", v, w)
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
	if msg, err := s.SetStorageLimit(t.Context(), "0"); err != nil || !strings.Contains(msg, "Unchanged") {
		t.Fatalf("no limit is the saved value: %q %v", msg, err)
	}
	if msg, err := s.SetDiskReserve(t.Context(), "1GB"); err != nil || !strings.Contains(msg, "Unchanged") {
		t.Fatalf("1 GB is the saved reserve: %q %v", msg, err)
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
	if w := s.ReadSettings(loadConfig()).LimitWarning(true, strconv.FormatInt(freeMB-100, 10)); !strings.Contains(w, "less than its 1 GB limit") {
		t.Fatalf("a reserve that leaves less than the limit: %q", w)
	}
	if w := s.ReadSettings(loadConfig()).LimitWarning(true, "600MB"); w != "" {
		t.Fatalf("a reserve that leaves enough: %q", w)
	}
	s.Vault = &VaultMeter{dir: loadConfig().StorageDir, last: Vault{Ready: true, VaultBytes: 3 << 30}, at: time.Now()}
	if w := s.ReadSettings(loadConfig()).LimitWarning(false, "2GB"); !strings.Contains(w, "already uses 3.0 GB, more than 2 GB") {
		t.Fatalf("a limit below what is stored: %q", w)
	}
	if w := s.ReadSettings(loadConfig()).LimitWarning(false, "100MB"); w != "" {
		t.Fatalf("100 MB cannot be saved anyway: %q", w)
	}
	if w := s.ReadSettings(loadConfig()).LimitWarning(false, "0"); w != "" {
		t.Fatalf("no limit is below nothing: %q", w)
	}
	if msg, err := s.SetStorageLimit(t.Context(), "0"); err != nil || !strings.Contains(msg, "No limit") {
		t.Fatalf("no limit: %q %v", msg, err)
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
	err := sudoError(errors.New("exit status 1"), []byte("line one\nFailed to stop cloudvault.service\n"))
	if err == nil || err.Error() != "Failed to stop cloudvault.service" {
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
	for in, want := range map[string]string{"": "not set", dir: "", dir + "/missing": "missing", file: "not a directory"} {
		if got := storageProblem(in); got != want {
			t.Errorf("storageProblem(%q) = %q, want %q", in, got, want)
		}
	}
}
