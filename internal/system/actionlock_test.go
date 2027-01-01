package system

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"

	"cloudvault/internal/config"
)

type action = func(context.Context) (string, error)

// everyAction is each action on the service, as the dashboard and the command
// line call it.
func everyAction(s Service) map[string]action {
	user := func(f func(context.Context, ServiceScope) (string, error)) action {
		return func(ctx context.Context) (string, error) { return f(ctx, ScopeUser) }
	}
	return map[string]action{
		"start": s.Start, "stop": s.Stop, "restart": s.Restart, "boot": func(ctx context.Context) (string, error) { return s.SetBoot(ctx, true) },
		"allow port": s.AllowPort, "block port": s.BlockPort,
		"user start": user(s.StartWithScope), "user stop": user(s.StopWithScope), "user restart": user(s.RestartWithScope),
	}
}

// recorder keeps the commands that would run on the machine.
type recorder struct {
	mu  sync.Mutex
	ran []string
}

func (r *recorder) note(args ...string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ran = append(r.ran, strings.Join(args, " "))
	return nil
}

// take returns the commands so far, and forgets them.
func (r *recorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	ran := r.ran
	r.ran = nil
	return ran
}

// commands records what would run on the machine, in place of all of it.
func commands(t *testing.T) *recorder {
	t.Helper()
	r := &recorder{}
	prevQuiet, prevRun, prevUser, prevAllow, prevBlock := runPrivilegedQuiet, runPrivileged, runUserSystemctl, firewallAllow, firewallBlock
	t.Cleanup(func() {
		runPrivilegedQuiet, runPrivileged, runUserSystemctl, firewallAllow, firewallBlock = prevQuiet, prevRun, prevUser, prevAllow, prevBlock
	})
	runPrivilegedQuiet, runPrivileged, runUserSystemctl = r.note, r.note, r.note
	firewallAllow = func(port string) ([]string, error) { return nil, r.note("allow", port) }
	firewallBlock = func(port string, _ func(...string) error) ([]string, error) { return nil, r.note("block", port) }
	return r
}

// busy holds the lock as another action would, until the returned function.
func busy(t *testing.T) (done func()) {
	t.Helper()
	done, err := lockActions(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	return done
}

func TestASecondActionIsRefused(t *testing.T) {
	savedConfig(t)
	ran := commands(t)
	for name, act := range everyAction(Service{}) {
		t.Run(name, func(t *testing.T) {
			ran.take()
			done := busy(t)
			_, err := act(t.Context())
			done()
			if got := ran.take(); !errors.Is(err, errBusy) || len(got) != 0 {
				t.Fatalf("while another action runs: %v, commands %q", err, got)
			}
			_, err = act(t.Context())
			if got := ran.take(); errors.Is(err, errBusy) || len(got) == 0 {
				t.Fatalf("after it has ended: %v, commands %q", err, got)
			}
		})
	}
}

// The service is never stopped in the middle of its start.
func TestStopDuringStart(t *testing.T) {
	savedConfig(t)
	ran := commands(t)
	var during error
	runPrivilegedQuiet = func(args ...string) error {
		if slices.Equal(args, []string{"systemctl", "start", "cloudvault"}) {
			_, during = (Service{}).Stop(t.Context())
		}
		return ran.note(args...)
	}
	_, _ = (Service{}).Start(t.Context()) // nothing answers in tests, so the start itself fails
	if got := ran.take(); !errors.Is(during, errBusy) || slices.Contains(got, "systemctl stop cloudvault") {
		t.Fatalf("stop during the start: %v, commands %q", during, got)
	}
}

// waits checks that act does nothing while another action runs, and all it has
// to do afterwards.
func waits(t *testing.T, ran *recorder, act action) {
	t.Helper()
	ran.take()
	synctest.Test(t, func(t *testing.T) {
		done := busy(t)
		var err error
		ended := make(chan struct{})
		go func() { defer close(ended); _, err = act(t.Context()) }()
		synctest.Wait()
		select {
		case <-ended:
			t.Fatalf("did not wait: %v", err)
		default:
		}
		if got := ran.take(); len(got) != 0 {
			t.Fatalf("commands while another action runs: %q", got)
		}
		done()
		<-ended
		if got := ran.take(); errors.Is(err, errBusy) || len(got) == 0 {
			t.Fatalf("after the wait: %v, commands %q", err, got)
		}
	})
}

func TestTheCommandLineWaits(t *testing.T) {
	savedConfig(t)
	ran := commands(t)
	acts := everyAction(Service{Wait: true})
	acts["boot at the command line"] = func(context.Context) (string, error) { return SetBootEnabled(ScopeSystem, true) }
	acts["stop and exit"] = Service{}.StopForExit // the user leaves and cannot try again
	for name, act := range acts {
		t.Run(name, func(t *testing.T) {
			waits(t, ran, act)
		})
	}
}

// A setting is saved already when its restart comes to it, so it waits. The
// action under way may be a start or a restart: the server that is away now is
// back afterwards, with the old value.
func TestASettingWaitsForTheActionUnderWay(t *testing.T) {
	cfg := savedConfig(t)
	ran := commands(t)
	prevOnline := serviceOnline
	t.Cleanup(func() { serviceOnline = prevOnline })
	var online atomic.Bool
	serviceOnline = func(string) bool { return online.Load() }
	synctest.Test(t, func(t *testing.T) {
		done := busy(t)
		var msg string
		var err error
		ended := make(chan struct{})
		go func() { defer close(ended); msg, err = applyByRestart(t.Context(), cfg, "Saved.") }()
		synctest.Wait()
		if got := ran.take(); len(got) != 0 {
			t.Fatalf("commands while another action runs: %q", got)
		}
		online.Store(true)
		done()
		<-ended
		if got := ran.take(); err != nil || !strings.Contains(msg, "Applied: the service has restarted") || !slices.Equal(got, []string{"systemctl restart cloudvault"}) {
			t.Fatalf("%q %v, commands %q", msg, err, got)
		}
	})
}

func TestWaitingEnds(t *testing.T) {
	savedConfig(t)
	ran := commands(t)
	synctest.Test(t, func(t *testing.T) {
		defer busy(t)()
		if _, err := (Service{Wait: true}).Stop(t.Context()); !errors.Is(err, errBusy) {
			t.Fatalf("an action that never ends: %v", err)
		}
		if _, err := applyByRestart(t.Context(), loadConfig(), "Limit set."); err == nil || !strings.Contains(err.Error(), "Limit set. Saved but not applied") {
			t.Fatalf("a setting whose restart never gets its turn: %v", err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := (Service{Wait: true}).Stop(ctx); !errors.Is(err, errBusy) {
			t.Fatalf("a cancelled wait: %v", err)
		}
	})
	if got := ran.take(); len(got) != 0 {
		t.Fatalf("commands %q", got)
	}
}

// Another program holds the lock, as the command line does beside the
// dashboard, and dies with it.
func TestTheLockHoldsBetweenPrograms(t *testing.T) {
	savedConfig(t)
	ran := commands(t)
	if _, err := (Service{}).Stop(t.Context()); errors.Is(err, errBusy) {
		t.Fatal(err)
	}
	ran.take()
	other := exec.Command(os.Args[0], "-test.run=^TestHelperHoldsTheLock$")
	other.Env = append(os.Environ(), "CLOUDVAULT_TEST_LOCK="+config.StateDir())
	in, err := other.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := other.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "held\n" {
		t.Fatalf("the other program says %q (%v)", line, err)
	}
	_, err = (Service{}).Stop(t.Context())
	if got := ran.take(); !errors.Is(err, errBusy) || len(got) != 0 {
		t.Fatalf("while another program acts: %v, commands %q", err, got)
	}
	_ = other.Process.Kill()
	_ = other.Wait() // killed: its error says so
	if _, err := (Service{}).Stop(t.Context()); errors.Is(err, errBusy) {
		t.Fatal("the lock outlives the program that held it")
	}
}

// TestHelperHoldsTheLock is the other program: it takes the lock and keeps it
// until it is killed.
func TestHelperHoldsTheLock(t *testing.T) {
	dir := os.Getenv("CLOUDVAULT_TEST_LOCK")
	if dir == "" {
		t.Skip("run by TestTheLockHoldsBetweenPrograms")
	}
	f, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	fmt.Println("held")
	_, _ = io.Copy(io.Discard, os.Stdin) // until the parent ends
}

// A state folder that cannot be used must not keep anybody from stopping.
func TestNoLockIsNoReasonNotToAct(t *testing.T) {
	savedConfig(t)
	ran := commands(t)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", file)
	_, err := (Service{}).Stop(t.Context())
	if got := ran.take(); err != nil || !slices.Contains(got, "systemctl stop cloudvault") {
		t.Fatalf("stop without a state folder: %v, commands %q", err, got)
	}
}

// A question for the sudo password that nobody answers keeps nobody else from
// stopping the service, and the command follows once it is answered.
func TestAPasswordPromptHoldsNoLock(t *testing.T) {
	savedConfig(t)
	ran := commands(t)
	asked, answer := make(chan struct{}), make(chan struct{})
	var once sync.Once
	runPrivileged = func(args ...string) error {
		once.Do(func() { close(asked); <-answer })
		return ran.note(args...)
	}
	done := make(chan struct{})
	go func() { defer close(done); _, _ = SetBootEnabled(ScopeSystem, true) }()
	<-asked
	_, err := (Service{}).Stop(t.Context())
	close(answer)
	<-done
	if errors.Is(err, errBusy) {
		t.Errorf("`cloudvault service boot on` waits at its password prompt, and Stop CloudVault says: %v", err)
	}
	if got := ran.take(); !slices.Contains(got, "systemctl enable cloudvault") {
		t.Errorf("commands %q: the answer came, and nothing followed", got)
	}
}

// Opening the dashboard repairs and starts nothing while another action is under
// way, says so, and does it at the next launch.
func TestLaunchLeavesAnActionUnderWayAlone(t *testing.T) {
	cfg := savedConfig(t)
	sys := installFakeSystem(t)
	runningWhenStarted(t, sys)
	if err := markResume(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(clearResumeMarker)
	done := busy(t)
	var out strings.Builder
	LaunchChecks(cfg, &out)
	done()
	if sys.ran("systemctl start cloudvault") {
		t.Errorf("started while another action was under way: %v", sys.cmds)
	}
	if !strings.Contains(out.String(), "another action is still in progress") || !hasResumeMarker() {
		t.Errorf("it is not said, or forgotten: %s", out.String())
	}
	LaunchChecks(cfg, &out)
	if !sys.ran("systemctl start cloudvault") || hasResumeMarker() {
		t.Errorf("the next launch does not make up for it: %v", sys.cmds)
	}
}

// Installing and uninstalling wait for their turn like everything else, and do
// not wait for themselves.
func TestInstallingWaits(t *testing.T) {
	cfg := savedConfig(t)
	ran := commands(t)
	for name, act := range map[string]func(){
		"install":        func() { _ = InstallService(cfg, io.Discard) },
		"install user":   func() { _ = InstallUserService(cfg, io.Discard) },
		"uninstall":      func() { _ = UninstallSystemService(io.Discard) },
		"uninstall user": func() { _ = UninstallUserService() },
		"uninstall all":  func() { Uninstall(cfg, "", nil, io.Discard) },
	} {
		t.Run(name, func(t *testing.T) {
			writeUserUnit(t)
			waits(t, ran, func(context.Context) (string, error) { act(); return "", nil })
		})
	}
}

// A password that is refused is asked for once, not before every command.
func TestARefusedPasswordIsNotAskedForAgain(t *testing.T) {
	savedConfig(t)
	commands(t)
	refused, asked := errors.New("3 incorrect password attempts"), 0
	runPrivileged = func(...string) error { asked++; return refused }
	if err := UninstallSystemService(io.Discard); !errors.Is(err, ErrNoRights) || asked != 1 {
		t.Fatalf("%v, asked %d times", err, asked)
	}
	_, err := (Service{}).Stop(t.Context())
	if errors.Is(err, errBusy) {
		t.Fatal("the lock was not given back")
	}
}

// cloudvault start, stop and restart ask for the password in the terminal, as service boot does.
func TestTheCommandLineAsksForThePassword(t *testing.T) {
	savedConfig(t)
	ran := commands(t)
	runPrivilegedQuiet = func(...string) error { return errors.New("sudo: a password is required") }
	line := Service{Wait: true}
	for verb, act := range map[string]func(context.Context, ServiceScope) (string, error){"start": line.StartWithScope, "stop": line.StopWithScope, "restart": line.RestartWithScope} {
		_, err := act(t.Context(), ScopeSystem)
		got := ran.take()
		if slices.Index(got, "-v -p "+sudoPrompt) != 0 || !slices.Contains(got, "systemctl "+verb+" cloudvault") {
			t.Errorf("%s: %v, ran %q", verb, err, got)
		}
		if _, _ = act(t.Context(), ScopeUser); slices.ContainsFunc(ran.take(), func(c string) bool { return strings.HasPrefix(c, "-v") }) {
			t.Errorf("%s: the service of the own account asks for a password", verb)
		}
	}
	runPrivileged = func(...string) error { return errors.New("exit status 1") }
	if _, err := line.StopWithScope(t.Context(), ScopeSystem); err == nil || !strings.Contains(err.Error(), "sudo authentication failed, or this user is not in the sudoers list") {
		t.Errorf("refused: %v", err)
	}
}

// The service is stopped by somebody while the launch waits for the password. The restart
// for the new version is one that leaves a stopped service alone.
func TestStoppedWhileThePasswordWasAskedStaysStopped(t *testing.T) {
	cfg := savedConfig(t)
	noUnit(t)
	ran := commands(t)
	prev := systemctlQuery
	t.Cleanup(func() { systemctlQuery = prev })
	systemctlQuery = func(verb string) bool { return verb == "is-active" }
	if err := errors.Join(os.MkdirAll(filepath.Dir(serviceUnitPath), 0o755), os.WriteFile(serviceUnitPath, []byte("[Service]\nExecStart="+InstalledBinaryPath()+" --server\n"), 0o600),
		os.RemoveAll(filepath.Dir(InstalledBinaryPath()))); err != nil {
		t.Fatal(err)
	}
	runPrivileged = func(args ...string) error {
		if args[0] == "-v" {
			if _, err := (Service{}).Stop(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		return ran.note(args...)
	}
	LaunchChecks(cfg, io.Discard)
	if got := ran.take(); !slices.Contains(got, "systemctl stop cloudvault") || !slices.Contains(got, "systemctl try-restart cloudvault") || slices.Contains(got, "systemctl restart cloudvault") {
		t.Errorf("commands: %q", got)
	}
}
