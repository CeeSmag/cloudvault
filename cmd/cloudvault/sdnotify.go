package main

import (
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sdNotifyReady     = "READY=1"
	sdNotifyStopping  = "STOPPING=1"
	sdNotifyReloading = "RELOADING=1"
	sdNotifyWatchdog  = "WATCHDOG=1"
)

func sdNotifyStatusLine(status string) string {
	clean := strings.NewReplacer("\r", "", "\n", " ").Replace(strings.TrimSpace(status))
	return "STATUS=" + clean
}

// sdNotify sends a systemd notification datagram (sd_notify(3)) to
// $NOTIFY_SOCKET when running under a Type=notify systemd unit.
// Returns false and does nothing when $NOTIFY_SOCKET is unset or invalid.
func sdNotify(state string) bool {
	sock := strings.TrimSpace(os.Getenv("NOTIFY_SOCKET"))
	if sock == "" || (!strings.HasPrefix(sock, "/") && !strings.HasPrefix(sock, "@")) {
		return false
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: sock, Net: "unixgram"})
	if err != nil {
		return false
	}
	defer func() {
		// Best effort: datagram socket close after write.
		_ = conn.Close()
	}()
	_, err = conn.Write([]byte(state))
	return err == nil
}

// sdWatchdogInterval parses systemd's WATCHDOG_USEC (and optional WATCHDOG_PID)
// and returns half the watchdog timeout so heartbeats arrive safely before the
// deadline. Returns (0, false) when watchdog is not enabled for this process.
func sdWatchdogInterval() (time.Duration, bool) {
	if pidStr := strings.TrimSpace(os.Getenv("WATCHDOG_PID")); pidStr != "" {
		pid, err := strconv.Atoi(pidStr)
		if err != nil || pid != os.Getpid() {
			return 0, false
		}
	}
	usecStr := strings.TrimSpace(os.Getenv("WATCHDOG_USEC"))
	if usecStr == "" {
		return 0, false
	}
	usec, err := strconv.ParseInt(usecStr, 10, 64)
	if err != nil || usec <= 0 {
		return 0, false
	}
	interval := time.Duration(usec) * time.Microsecond / 2
	if interval < 100*time.Millisecond {
		interval = 100 * time.Millisecond
	}
	return interval, true
}

// startSDWatchdog spawns a context-owned goroutine that periodically notifies
// systemd with WATCHDOG=1 when WatchdogSec is active on the unit.
func startSDWatchdog(ctx context.Context, wg *sync.WaitGroup) {
	interval, ok := sdWatchdogInterval()
	if !ok {
		return
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sdNotify(sdNotifyWatchdog)
			}
		}
	}()
}
