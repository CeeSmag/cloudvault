package system

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"cloudvault/internal/config"
)

func TestUserServiceUnitAndInstallLifecycle(t *testing.T) {
	home := t.TempDir()
	cfgHome := filepath.Join(home, "cfg")
	dataHome := filepath.Join(home, "data")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	t.Setenv("XDG_DATA_HOME", dataHome)

	unit := UserServiceUnit(ServiceUnitParams{
		WorkDir:       home,
		XDGConfigHome: cfgHome,
		XDGStateHome:  filepath.Join(home, "state"),
		Executable:    filepath.Join(home, ".local", "lib", "cloudvault", "cloudvault"),
	})
	for _, want := range []string{
		"Documentation=man:cloudvault(1)",
		"Type=notify",
		"ExecReload=/bin/kill -HUP $MAINPID",
		"WatchdogSec=30s",
		"MemoryDenyWriteExecute=true",
		"WantedBy=default.target",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("UserServiceUnit missing %q:\n%s", want, unit)
		}
	}
	if strings.Contains(unit, "\nUser=") || strings.Contains(unit, "\nGroup=") {
		t.Fatalf("UserServiceUnit must not set User= or Group=:\n%s", unit)
	}

	origRun := runUserSystemctl
	origQuery := queryUserSystemctl
	origLinger := enableUserLinger
	t.Cleanup(func() {
		runUserSystemctl = origRun
		queryUserSystemctl = origQuery
		enableUserLinger = origLinger
	})

	var calls [][]string
	runUserSystemctl = func(args ...string) error {
		calls = append(calls, append([]string(nil), args...))
		return nil
	}
	queryUserSystemctl = func(verb string) bool { return verb == "is-active" }
	enableUserLinger = func() error { return nil }

	var out bytes.Buffer
	cfg := *config.DefaultConfig()
	if err := InstallUserService(cfg, &out); err != nil {
		t.Fatalf("InstallUserService: %v", err)
	}
	unitPath := UserServiceUnitPath()
	if _, err := os.Stat(unitPath); err != nil {
		t.Fatalf("expected user unit at %s: %v", unitPath, err)
	}
	if got := DetectServiceScope(); got != ScopeUser {
		t.Fatalf("DetectServiceScope = %q, want %q", got, ScopeUser)
	}
	if len(calls) < 2 || calls[0][0] != "daemon-reload" || calls[1][0] != "enable" {
		t.Fatalf("unexpected user systemctl calls: %v", calls)
	}

	// Reload in user scope uses systemctl --user reload.
	if msg, err := (Service{}).Reload(context.Background()); err != nil || !strings.Contains(msg, "reloaded") {
		t.Fatalf("Reload(user) = (%q, %v)", msg, err)
	}

	UninstallUserService()
	if _, err := os.Stat(unitPath); !os.IsNotExist(err) {
		t.Fatalf("expected user unit removed, err=%v", err)
	}
}

func TestServiceReloadSendsSIGHUP(t *testing.T) {
	origScopeQuery := queryUserSystemctl
	origPIDs := serverPIDs
	origSig := signalProcess
	t.Cleanup(func() {
		queryUserSystemctl = origScopeQuery
		serverPIDs = origPIDs
		signalProcess = origSig
	})

	queryUserSystemctl = func(string) bool { return false }
	serverPIDs = func() []int { return []int{4242} }
	var gotPID int
	var gotSig syscall.Signal
	signalProcess = func(pid int, sig syscall.Signal) error {
		gotPID = pid
		gotSig = sig
		return nil
	}

	msg, err := (Service{}).Reload(context.Background())
	if err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if gotPID != 4242 || gotSig != syscall.SIGHUP || !strings.Contains(msg, "SIGHUP") {
		t.Fatalf("got pid=%d sig=%v msg=%q", gotPID, gotSig, msg)
	}
}
