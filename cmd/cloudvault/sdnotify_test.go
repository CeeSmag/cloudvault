package main

import (
	"net"
	"path/filepath"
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

	// Valid unixgram socket receives READY=1 and STOPPING=1 datagrams.
	sockPath := filepath.Join(t.TempDir(), "notify.sock")
	ln, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: sockPath, Net: "unixgram"})
	if err != nil {
		t.Fatalf("ListenUnixgram: %v", err)
	}
	defer func() { _ = ln.Close() }()

	t.Setenv("NOTIFY_SOCKET", sockPath)
	for _, want := range []string{sdNotifyReady, sdNotifyStopping} {
		if !sdNotify(want) {
			t.Fatalf("sdNotify(%q) = false, want true", want)
		}
		_ = ln.SetReadDeadline(time.Now().Add(time.Second))
		buf := make([]byte, 64)
		n, err := ln.Read(buf)
		if err != nil {
			t.Fatalf("Read(%q): %v", want, err)
		}
		if got := string(buf[:n]); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}
