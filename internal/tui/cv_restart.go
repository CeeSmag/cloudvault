package tui

// Restarting the server without sudo.
//
// The service runs as the same user as the dashboard, and a process may
// signal another process of its own user. So the dashboard sends the server
// SIGUSR1: the server shuts down cleanly and exits with code 75, and systemd
// (Restart=on-failure) starts it again. No password, no system file changed.
// When that cannot work (the service is stopped, the signal is refused, the
// process does not go away) the dashboard falls back to sudo systemctl
// restart.

import (
	"errors"
	"fmt"
	"syscall"
	"time"
)

var (
	// errNoSelfRestart: the server could not be asked to restart itself; the
	// sudo restart is the way left.
	errNoSelfRestart = errors.New("the server cannot restart itself")
	// errRestartNeedsSudo asks the model for the sudo password, after which
	// it continues with actRestartSudo.
	errRestartNeedsSudo = errors.New("restarting needs administrator rights")
)

// These are variables so tests never read or signal the real service.
var (
	serviceStatus = getCloudVaultServiceStatus
	signalProcess = func(pid int, sig syscall.Signal) error { return syscall.Kill(pid, sig) }
	serviceOnline = func(cfg *Config) bool { online, _ := checkCloudVaultStatus(cfg.ListenAddr); return online }
	restartTiming = struct {
		poll time.Duration
		// stopWithin covers the server's wait in its first 15 s (so systemd
		// does not give up on a unit restarted too often) plus its clean
		// shutdown of up to 5 s.
		stopWithin time.Duration
		// upWithin covers systemd's RestartSec (5 s) and the start-up.
		upWithin time.Duration
	}{poll: 250 * time.Millisecond, stopWithin: 25 * time.Second, upWithin: 30 * time.Second}
)

// selfRestart asks the running service to restart itself and waits until a
// new process answers. errNoSelfRestart means nothing happened and the sudo
// restart should be used.
func selfRestart(cfg *Config) error {
	st := serviceStatus()
	if !st.Active || st.PID <= 0 {
		return errNoSelfRestart
	}
	if err := signalProcess(st.PID, syscall.SIGUSR1); err != nil {
		return fmt.Errorf("%w: %v", errNoSelfRestart, err)
	}
	if !waitFor(restartTiming.stopWithin, func() bool { return serviceStatus().PID != st.PID }) {
		// Too old to know the request, or stuck: the sudo restart still works.
		return fmt.Errorf("%w: it did not stop within %s", errNoSelfRestart, restartTiming.stopWithin)
	}
	if !waitFor(restartTiming.upWithin, func() bool { return serviceOnline(cfg) }) {
		return fmt.Errorf("the server stopped but did not answer again within %s; see [16] Diagnostics", restartTiming.upWithin)
	}
	return nil
}

// waitFor polls ok until it is true or d has passed.
func waitFor(d time.Duration, ok func() bool) bool {
	deadline := time.Now().Add(d)
	for {
		if ok() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(restartTiming.poll)
	}
}

// notApplied reports whether a saved setting differs from what the running
// server uses, i.e. it waits for a restart. Unknown (server down, or it did
// not answer) is never reported as not applied.
func (m *btModel) notApplied(key string) bool {
	a, c := m.snap.Applied, m.cfg
	if !a.Known || !m.snap.CVOnline {
		return false
	}
	switch key {
	case setStorageLimit:
		return a.StorageLimitMB != c.StorageLimitMB
	case setDiskReserve:
		return a.DiskReserveMB != c.DiskReserveMB
	case setIgnoreJunk:
		return a.IgnoreOSJunk != c.IgnoreOSJunk
	case setWebapp:
		return a.WebappEnabled != c.WebappEnabled
	case setHardwareAccel:
		return a.HardwareAccel != normalizeHardwareAccel(c.HardwareAccel)
	case setUploadWorkers:
		if a.UploadWorkersMode != "" && c.UploadWorkersMode != "" && a.UploadWorkersMode != c.UploadWorkersMode {
			return true
		}
		return a.UploadWorkers != normalizeUploadWorkers(c.UploadWorkers)
	}
	return false
}

// withNotApplied adds a marker to a row's badge while one of its settings
// waits for a restart.
func (m *btModel) withNotApplied(badge string, keys ...string) string {
	for _, k := range keys {
		if m.notApplied(k) {
			return badge + " " + stAmber.Render("[not applied]")
		}
	}
	return badge
}

// restartBadge is [8]'s badge: its shortcut, amber while a saved setting
// waits for the restart.
func (m *btModel) restartBadge() string {
	keys := btRestartSettings
	if len(m.restartSettings) > 0 {
		keys = m.restartSettings
	}
	for k := range keys {
		if m.notApplied(k) {
			return stAmber.Render("[r · restart to apply]")
		}
	}
	return stOrange.Render("[r]")
}
