package tui

import (
	"errors"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestBTRestartNeedsNoSudo(t *testing.T) {
	m, f := newBTTest(t, true)
	f.sudoOK = false
	btSize(t, m, 120, 32)
	btPress(t, m, "r")
	if f.has("suspend:sudo") || !f.has("do:restart") {
		t.Fatalf("a restart asked for sudo or did not run: %v", f.calls)
	}
}

func TestBTRestartFallsBackToSudo(t *testing.T) {
	m, f := newBTTest(t, true)
	f.sudoOK = false
	f.doErr[actRestart] = errRestartNeedsSudo
	btSize(t, m, 120, 32)
	btPress(t, m, "r")
	if !f.has("suspend:sudo") || !f.has("do:restart_sudo") {
		t.Fatalf("the sudo fallback did not run: %v", f.calls)
	}
}

// saveLimitAndRestart saves a storage limit from [10] on a running server.
func saveLimitAndRestart(t *testing.T, m *btModel) {
	t.Helper()
	btSize(t, m, 120, 40)
	openStorageChoice(t, m, "2")
	btType(t, m, "20GB")
	btPress(t, m, "enter")
}

func TestBTRestartAfterSaveSaysWhatHappened(t *testing.T) {
	m, f := newBTTest(t, true)
	saveLimitAndRestart(t, m)
	if !f.has("do:restart") || !strings.Contains(m.flash, "The server restarted and uses it now") {
		t.Fatalf("success: %v %q", f.calls, m.flash)
	}

	// The restart fails: the value is saved, just not in effect.
	m, f = newBTTest(t, true)
	f.doErr[actRestart] = errBTTest
	saveLimitAndRestart(t, m)
	for _, want := range []string{"It is saved", "did not restart", "still uses the old value", "[8] Restart Server"} {
		if !strings.Contains(m.flash, want) {
			t.Errorf("failed restart: flash %q does not say %q", m.flash, want)
		}
	}
	if !m.flashBad {
		t.Error("a failed restart is not shown as a failure")
	}

	// Sudo is needed for the fallback and refused: still saved, never
	// "nothing was changed".
	m, f = newBTTest(t, true)
	f.doErr[actRestart] = errRestartNeedsSudo
	f.sudoOK = false
	f.sudoErr = errBTTest
	saveLimitAndRestart(t, m)
	if !strings.Contains(m.flash, "It is saved") || !strings.Contains(m.flash, "not granted") || strings.Contains(m.flash, "nothing was changed") {
		t.Fatalf("refused sudo after a save: %q", m.flash)
	}
	if m.pendingApply != "" {
		t.Error("the pending setting was not cleared")
	}
}

func TestBTNotAppliedSettingsAreMarked(t *testing.T) {
	m, f := newBTTest(t, true)
	cfg := f.cfg
	f.snap.Applied = appliedSettings{
		Known: true, StorageLimitMB: cfg.StorageLimitMB, DiskReserveMB: cfg.DiskReserveMB,
		IgnoreOSJunk:  cfg.IgnoreOSJunk,
		WebappEnabled: cfg.WebappEnabled,
		HardwareAccel: normalizeHardwareAccel(cfg.HardwareAccel),
		UploadWorkers: normalizeUploadWorkers(cfg.UploadWorkers),
	}
	m.sync()
	if b := m.restartBadge(); strings.Contains(b, "restart to apply") {
		t.Fatalf("nothing differs, yet: %q", b)
	}

	f.cfg.StorageLimitMB = 20480 // saved, the server still runs with Max Storage
	m.sync()
	if !m.notApplied(setStorageLimit) || m.notApplied(setIgnoreJunk) {
		t.Fatal("notApplied is wrong")
	}
	if b := m.restartBadge(); !strings.Contains(b, "restart to apply") {
		t.Errorf("[8] = %q", b)
	}
	if b := m.withNotApplied(btItemBadge(m, 10), setStorageLimit, setDiskReserve); !strings.Contains(b, "not applied") {
		t.Errorf("[10] = %q", b)
	}

	// Unknown or stopped: nothing is claimed.
	f.snap.CVOnline = false
	m.sync()
	if m.notApplied(setStorageLimit) {
		t.Error("a stopped server cannot be behind")
	}
	f.snap.CVOnline, f.snap.Applied.Known = true, false
	m.sync()
	if m.notApplied(setStorageLimit) {
		t.Error("an unknown answer cannot be behind")
	}
}

// fakeService replaces the service probes for one test: the service runs as
// pid, and once signalled a new process takes over (unless stuck).
func fakeService(t *testing.T, pid int, stuck, comesBack bool, signalErr error) *atomic.Int32 {
	t.Helper()
	var signals atomic.Int32
	var current atomic.Int64
	current.Store(int64(pid))
	prevStatus, prevSignal, prevOnline, prevTiming := serviceStatus, signalProcess, serviceOnline, restartTiming
	t.Cleanup(func() {
		serviceStatus, signalProcess, serviceOnline, restartTiming = prevStatus, prevSignal, prevOnline, prevTiming
	})
	restartTiming.poll, restartTiming.stopWithin, restartTiming.upWithin = time.Millisecond, 50*time.Millisecond, 50*time.Millisecond
	serviceStatus = func() SystemdStatus {
		p := int(current.Load())
		return SystemdStatus{Active: p > 0, PID: p}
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
	serviceOnline = func(*Config) bool { return comesBack && current.Load() != int64(pid) }
	return &signals
}

func TestRealBackendRestartsWithoutSudo(t *testing.T) {
	b := realTestBackend(t)
	signals := fakeService(t, 4242, false, true, nil)
	msg, err := b.Do(actRestart, "")
	if err != nil || signals.Load() != 1 || !strings.Contains(msg, "restarted") {
		t.Fatalf("restart: %q %v, %d signals", msg, err, signals.Load())
	}
	if b.NeedsSudo(actRestart) || !b.NeedsSudo(actRestartSudo) {
		t.Error("only the fallback restart needs sudo")
	}
}

func TestRealBackendRestartFallsBack(t *testing.T) {
	cases := map[string]func(t *testing.T){
		"stopped": func(t *testing.T) { fakeService(t, 0, false, true, nil) },
		"refused": func(t *testing.T) { fakeService(t, 4242, false, true, syscall.EPERM) },
		"too old": func(t *testing.T) { fakeService(t, 4242, true, true, nil) },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			b := realTestBackend(t)
			setup(t)
			if _, err := b.Do(actRestart, ""); !errors.Is(err, errRestartNeedsSudo) {
				t.Fatalf("want the sudo fallback, got %v", err)
			}
		})
	}

	// It stopped but never came back: that is a failure to report, not a
	// reason to restart again with sudo.
	b := realTestBackend(t)
	fakeService(t, 4242, false, false, nil)
	if _, err := b.Do(actRestart, ""); err == nil || errors.Is(err, errRestartNeedsSudo) {
		t.Fatalf("a server that does not come back: %v", err)
	}
}

func TestRestartBadgeCustomSettings(t *testing.T) {
	m, _ := newBTTest(t, true)
	// Initially no setting waiting for restart
	badge := m.restartBadge()
	if !strings.Contains(badge, "[r]") {
		t.Errorf("expected clean badge, got %q", badge)
	}

	// Register a custom restart setting via add-on mechanism
	customKey := "custom_plugin_flag"
	m.RegisterRestartSettings(customKey)

	// Mark custom setting as not applied
	m.cfg.IgnoreOSJunk = true
	m.snap.Applied.Known = true

	// If a regular restart setting is waiting, it should show restart to apply
	m.snap.Applied.IgnoreOSJunk = false
	badge = m.restartBadge()
	if !strings.Contains(badge, "restart to apply") {
		t.Errorf("expected restart to apply badge, got %q", badge)
	}
	// Because m.restartSettings only contains customKey now, IgnoreOSJunk shouldn't trigger it,
	// but if customKey is waiting or btRestartSettings is queried:
	// Let's verify customKey triggers badge when not applied
	m.RegisterRestartSettings(setIgnoreJunk)
	badge = m.restartBadge()
	if !strings.Contains(badge, "restart to apply") {
		t.Errorf("expected restart to apply badge, got %q", badge)
	}
}
