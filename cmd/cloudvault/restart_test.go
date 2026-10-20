package main

import (
	"testing"
	"time"
)

func TestRestartDelay(t *testing.T) {
	if _, ok := restartDelay("", time.Hour); ok {
		t.Error("a server not started by systemd must not exit on a restart request")
	}
	if wait, ok := restartDelay("abc123", time.Hour); !ok || wait != 0 {
		t.Errorf("long running: wait %s ok %v, want an immediate restart", wait, ok)
	}
	if wait, ok := restartDelay("abc123", 5*time.Second); !ok || wait != 10*time.Second {
		t.Errorf("just started: wait %s ok %v, want 10s", wait, ok)
	}
}
