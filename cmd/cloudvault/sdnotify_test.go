package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestSDNotify(t *testing.T) {
	// Unset NOTIFY_SOCKET is a safe no-op.
	t.Setenv("NOTIFY_SOCKET", "")
	if sdNotify(sdNotifyReady) {
		t.Fatal("expected false when NOTIFY_SOCKET is empty")
	}

	// Relative path is ignored.
	t.Setenv("NOTIFY_SOCKET", "relative.sock")
	if sdNotify(sdNotifyReady) {
		t.Fatal("expected false for relative NOTIFY_SOCKET")
	}

	// Valid unixgram socket receives READY=1, RELOADING=1, STATUS=, and STOPPING=1 datagrams.
	sockPath := filepath.Join(t.TempDir(), "notify.sock")
	ln, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: sockPath, Net: "unixgram"})
	if err != nil {
		t.Fatalf("ListenUnixgram: %v", err)
	}
	defer func() { _ = ln.Close() }()

	t.Setenv("NOTIFY_SOCKET", sockPath)
	for _, want := range []string{
		sdNotifyReady,
		sdNotifyReloading,
		sdNotifyStatusLine("Serving :8080"),
		sdNotifyStopping,
	} {
		if !sdNotify(want) {
			t.Fatalf("sdNotify(%q) = false, want true", want)
		}
		_ = ln.SetReadDeadline(time.Now().Add(time.Second))
		buf := make([]byte, 128)
		n, err := ln.Read(buf)
		if err != nil {
			t.Fatalf("Read(%q): %v", want, err)
		}
		if got := string(buf[:n]); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

func TestSDWatchdog(t *testing.T) {
	t.Setenv("WATCHDOG_USEC", "")
	t.Setenv("WATCHDOG_PID", "")
	if _, ok := sdWatchdogInterval(); ok {
		t.Fatal("expected watchdog disabled when WATCHDOG_USEC unset")
	}

	t.Setenv("WATCHDOG_USEC", "400000")
	t.Setenv("WATCHDOG_PID", "99999999")
	if _, ok := sdWatchdogInterval(); ok {
		t.Fatal("expected watchdog disabled when WATCHDOG_PID does not match current PID")
	}

	sockPath := filepath.Join(t.TempDir(), "wd.sock")
	ln, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: sockPath, Net: "unixgram"})
	if err != nil {
		t.Fatalf("ListenUnixgram: %v", err)
	}
	defer func() { _ = ln.Close() }()

	t.Setenv("NOTIFY_SOCKET", sockPath)
	t.Setenv("WATCHDOG_PID", strconv.Itoa(os.Getpid()))
	t.Setenv("WATCHDOG_USEC", "200000") // 100ms heartbeat interval

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	startSDWatchdog(ctx, &wg)

	_ = ln.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 64)
	n, err := ln.Read(buf)
	cancel()
	wg.Wait()
	if err != nil {
		t.Fatalf("expected WATCHDOG=1 datagram: %v", err)
	}
	if got := string(buf[:n]); got != sdNotifyWatchdog {
		t.Fatalf("got %q, want %q", got, sdNotifyWatchdog)
	}
}
