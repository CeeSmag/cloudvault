package system

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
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
		"ExecStart=/usr/bin/env /",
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
	cfg.ListenAddr = "127.0.0.1:1"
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

// writeUserUnit gives this account a service of its own, and the computer none.
func writeUserUnit(t *testing.T) {
	t.Helper()
	noUnit(t)
	if err := errors.Join(os.MkdirAll(filepath.Dir(UserServiceUnitPath()), 0o755), os.WriteFile(UserServiceUnitPath(), []byte("[Service]\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(UserServiceUnitPath()) }) // gone when it was uninstalled
}

// userUnit is writeUserUnit, and records what systemctl --user is told.
func userUnit(t *testing.T) (ran *[]string) {
	t.Helper()
	writeUserUnit(t)
	prev := runUserSystemctl
	ran = &[]string{}
	runUserSystemctl = func(args ...string) error { *ran = append(*ran, strings.Join(args, " ")); return nil }
	t.Cleanup(func() { runUserSystemctl = prev })
	return ran
}

// Who runs CloudVault as a service of their own account starts, stops and
// restarts that one, not the one of the computer, which is not there.
func TestEveryActionKnowsTheUserService(t *testing.T) {
	savedConfig(t)
	sys := installFakeSystem(t)
	user, online := userUnit(t), serviceOnline
	t.Cleanup(func() { serviceOnline = online })
	serviceOnline = func(string) bool { return len(*user) == 1 }
	if _, err := (Service{}).Start(t.Context()); err != nil || !slices.Contains(*user, "start cloudvault") {
		t.Fatalf("Start = %v %v", err, *user)
	}
	msg, err := (Service{}).Stop(t.Context())
	if !slices.Contains(*user, "stop cloudvault") {
		t.Errorf("Stop left the service of the user running; it says %q %v, and ran %v", msg, err, sys.cmds)
	}
	_, _ = (Service{}).Restart(t.Context())
	if !slices.Contains(*user, "restart cloudvault") {
		t.Errorf("Restart did not reach it either: %v", sys.cmds)
	}
}

// Who has no administrator rights has a service of their own, and is not asked
// for a password that they do not have.
func TestTheUserServiceNeedsNoSudo(t *testing.T) {
	cfg := savedConfig(t)
	installFakeSystem(t)
	userUnit(t)
	need := ReadServiceState(t.Context(), cfg).NeedsSudo
	for _, act := range []string{ActStart, ActStop, ActRestart, ActBoot, ActStopForExit} {
		if need[act] {
			t.Errorf("%s: systemctl --user needs no administrator", act)
		}
	}
	if !need[ActFirewall] {
		t.Error("the firewall is the computer's, whoever runs the service")
	}
}

func TestBootOfTheUserService(t *testing.T) {
	savedConfig(t)
	sys := installFakeSystem(t)
	user := userUnit(t)
	if _, err := (Service{}).SetBoot(t.Context(), true); err != nil || !slices.Contains(*user, "enable cloudvault") || len(sys.cmds) != 0 {
		t.Fatalf("boot on: %v, user %v, system %v", err, *user, sys.cmds)
	}
	if args := (Service{}).JournalCommand().Args; !slices.Contains(args, "--user") {
		t.Fatalf("the log of another service: %v", args)
	}
}

func TestBootOfTheSystemService(t *testing.T) {
	savedConfig(t)
	noUnit(t)
	sys := installFakeSystem(t)
	for verb, on := range map[string]bool{"systemctl disable cloudvault": false, "systemctl enable cloudvault": true} {
		sys.cmds = nil
		if _, err := (Service{}).SetBoot(t.Context(), on); err != nil || !sys.ran(verb) {
			t.Errorf("SetBoot(%v): %v, ran %v", on, err, sys.cmds)
		}
	}
}

// What Ctrl+Q stopped is started again where it was stopped.
func TestStopAndExitOfTheUserService(t *testing.T) {
	cfg := savedConfig(t)
	sys := installFakeSystem(t)
	user := userUnit(t)
	if _, err := (Service{}).StopForExit(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(clearResumeMarker)
	LaunchChecks(cfg, &bytes.Buffer{})
	if !slices.Equal(*user, []string{"stop cloudvault", "start cloudvault"}) || len(sys.cmds) != 0 {
		t.Fatalf("user %v, system %v", *user, sys.cmds)
	}
}

// --system means the computer's service, also for who has one of their own.
func TestTheScopeThatIsAskedForIsUsed(t *testing.T) {
	savedConfig(t)
	sys := installFakeSystem(t)
	user := userUnit(t)
	if _, err := (Service{}).StopWithScope(t.Context(), ScopeSystem); err != nil || !sys.ran("systemctl stop cloudvault") || len(*user) != 0 {
		t.Fatalf("stop --system: %v, user %v, system %v", err, *user, sys.cmds)
	}
	signals := fakeService(t, 4242, false, true, nil) // the process of the user's service
	if _, err := (Service{}).RestartWithScope(t.Context(), ScopeSystem); err != nil || signals.Load() != 0 || !sys.ran("systemctl restart cloudvault") {
		t.Fatalf("restart --system: %v, %d signals, system %v", err, signals.Load(), sys.cmds)
	}
}
