package system

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/CeeSmag/dashygotui/logs"

	"cloudvault/internal/config"
	"cloudvault/internal/fsatomic"
	"cloudvault/internal/release"
	"cloudvault/internal/release/fakegithub"
	"cloudvault/internal/rows"
	"cloudvault/internal/tray"
)

const (
	before = "2027.1.1.1"
	after  = "2027.1.5.2"
)

// program is one that says that it is version. serves is what it does as a server: "well",
// "slowly", "briefly", "again" (it dies after a while, and another process serves), "dies" or "hangs".
func program(version, serves, prepares string) []byte {
	return []byte("#!/bin/sh\n# serves " + serves + "\ncase \"$1\" in\nversion) echo 'cloudvault " + version + " (abc)' ;;\nupdate) " + prepares + " ;;\nesac\n")
}

// machine is a computer with a CloudVault whose service runs, and what systemd does with it.
type updated struct {
	t   *testing.T
	g   *fakegithub.GitHub
	pid int
	mu  sync.Mutex

	runs, state   string // the version that runs, and how
	since, served time.Time
	signals       []syscall.Signal
	stop          func() // has the server end in good order
}

func updating(t *testing.T) *updated {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	savedConfig(t)
	noUnit(t)
	m := &updated{t: t, g: fakegithub.New(t), pid: 1 << 30, stop: func() {}}
	writeExe(t, InstalledBinaryPath(), string(program(before, "well", "")), time.Now().Add(-time.Hour))
	m.offer(after, program(after, "well", "echo ready"))

	prevVersion, prevStatus, prevOnline, prevRunning, prevSignal, prevLook, prevTiming := config.Version, serviceStatus, serviceOnline, serviceVersion, signalProcess, look, restartTiming
	t.Cleanup(func() {
		m.stop()
		config.Version, serviceStatus, serviceOnline, serviceVersion, signalProcess, look, restartTiming = prevVersion, prevStatus, prevOnline, prevRunning, prevSignal, prevLook, prevTiming
	})
	config.Version = before
	restartTiming.stopWithin, restartTiming.upWithin = 100*time.Millisecond, 100*time.Millisecond
	locked := func(f func()) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if goes := !m.served.IsZero() && time.Since(m.served) > 100*time.Millisecond; goes && m.state == "again" {
			m.pid, m.state = m.pid+1, "well"
		} else if goes && m.state == "briefly" {
			m.boot()
		}
		f()
	}
	serviceStatus = func() (st ServiceStatus) {
		locked(func() { st = ServiceStatus{Active: m.pid > 0, PID: m.pid} })
		return st
	}
	serviceVersion = func(string) (version string) {
		locked(func() {
			if m.pid == 0 || m.state == "hangs" || m.state == "slowly" && time.Since(m.since) < 130*time.Millisecond {
				return
			}
			version = m.runs
			if m.served.IsZero() {
				m.served = time.Now()
			}
		})
		return version
	}
	serviceOnline = func(addr string) bool { return serviceVersion(addr) != "" }
	signalProcess = func(pid int, sig syscall.Signal) error {
		var err error
		locked(func() {
			m.signals = append(m.signals, sig)
			if pid != m.pid {
				t.Errorf("%v goes to %d, and not to %d", sig, pid, m.pid)
			}
			m.boot()
		})
		return err
	}
	m.boot()
	return m
}

// boot has systemd start what is installed, again and again until something stays.
func (m *updated) boot() {
	m.t.Helper()
	m.stop()
	m.stop = func() {}
	defer func(own string) { config.Version = own }(config.Version)
	for range 9 {
		data, err := os.ReadFile(InstalledBinaryPath())
		if err != nil {
			m.t.Fatalf("there is no program: %v", err)
		}
		m.pid, m.since, m.served = m.pid+1, time.Now(), time.Time{}
		_, m.state, _ = strings.Cut(string(data), "# serves ")
		m.state, _, _ = strings.Cut(m.state, "\n")
		_, m.runs, _ = strings.Cut(string(data), "echo 'cloudvault ")
		m.runs, _, _ = strings.Cut(m.runs, " ")
		config.Version = m.runs
		if UndoFailedUpdate(InstalledBinaryPath()) || m.state == "dies" {
			continue
		}
		if m.state == "well" {
			ctx, stop := context.WithCancel(context.Background())
			var serving sync.WaitGroup
			serving.Go(func() { FinishUpdate(ctx, InstalledBinaryPath()) })
			m.stop = func() { stop(); serving.Wait() }
		}
		return
	}
	m.t.Fatal("it never stops dying")
}

// offer puts version on the release page, and look finds it.
func (m *updated) offer(version string, data []byte) {
	f := m.g.Offer("/CeeSmag/cloudvault/releases/download/v"+version+"/cloudvault-"+release.Computer, data)
	look = func(context.Context) (release.List, error) {
		return release.List{Version: version, News: []string{"It is faster."}, Files: map[string]release.File{release.Computer: f}}, nil
	}
}

// is complains unless version is installed, and runs if any does, and nothing else is left of an update.
func (m *updated) is(version string) {
	m.t.Helper()
	data, err := os.ReadFile(InstalledBinaryPath())
	if err != nil || !strings.Contains(string(data), "cloudvault "+version+" ") || m.pid > 0 && serviceVersion("") != version {
		m.t.Errorf("%s runs %s, and installed is %v\n%s", m.runs, m.state, err, data)
	}
	m.tidy()
	if fi, err := os.Stat(InstalledBinaryPath()); err != nil || fi.Mode().Perm() != 0o755 {
		m.t.Errorf("it cannot be started: %v, %v", fi.Mode(), err)
	}
}

// tidy waits until nothing is left of an update.
func (m *updated) tidy() {
	m.t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		left, _ := filepath.Glob(InstalledBinaryPath() + ".*")
		if len(left) == 0 {
			return
		}
		if time.Now().After(end) {
			m.t.Errorf("there is still %q", left)
			return
		}
	}
}

// followed is what somebody hears who follows some work.
type followed struct {
	logs.Output
	t     *testing.T
	steps []string // each with those that are to come, as it was said
}

func (f *followed) Step(name string, next ...string) {
	fmt.Fprintln(&f.Output, name)
	f.steps = append(f.steps, strings.Join(append([]string{name}, next...), " > "))
}

func (f *followed) requireSteps(want ...string) {
	f.t.Helper()
	if !slices.Equal(f.steps, want) {
		f.t.Errorf("the steps are %q, want %q", f.steps, want)
	}
}

// follow follows whatever is done until the end of the test.
func follow(t *testing.T) *followed {
	t.Helper()
	f, prev := &followed{t: t}, TaskOutput
	t.Cleanup(func() { TaskOutput = prev })
	TaskOutput = func(context.Context) io.Writer { return f }
	return f
}

func TestAnUpdate(t *testing.T) {
	m := updating(t)
	const script = "#!/bin/sh\nXDG_CONFIG_HOME=/srv/settings exec cloudvault\n"
	writeExe(t, userCommandLink(), script, time.Now()) // the command is one of the user's own
	out := follow(t)
	msg, err := (Service{}).InstallUpdate(t.Context(), after)
	if err != nil || msg != "CloudVault "+after+" is installed. Your cloud has restarted and uses it." || fmt.Sprint(m.signals) != "[user defined signal 1]" {
		t.Errorf("%q, %v, signals %v", msg, err, m.signals)
	}
	m.is(after)
	if got := strings.Join(out.Lines(), "\n"); got != "Download version "+after+"\nFrom github.com (0.0 MB)\nCheck that it runs on this computer\nready\nRestart your cloud\nThis takes up to a minute.\nSee whether it works" {
		t.Errorf("meanwhile it says %q", got)
	}
	out.requireSteps("Download version "+after+" > Check that it runs on this computer > Restart your cloud > See whether it works",
		"Check that it runs on this computer", "Restart your cloud", "See whether it works")
	if got, err := os.ReadFile(userCommandLink()); string(got) != script {
		t.Errorf("the command of the user is %q, %v", got, err)
	}
}

// Whatever is wrong is found before anything is changed, and said in a sentence.
func TestAnUpdateThatDoesNotCome(t *testing.T) {
	for name, tt := range map[string]struct {
		says  string
		spoil func(*updated)
	}{
		"a wrong signature": {release.ErrNotSigned.Error(), func(*updated) {
			look = func(context.Context) (release.List, error) { return release.List{}, release.ErrNotSigned }
		}},
		"an older version by now": {"the newest version is 2026.12.1.1 now, and not " + after + ". Nothing was changed: look at it again", func(m *updated) { m.offer("2026.12.1.1", program("2026.12.1.1", "well", "")) }},
		"a newer version by now":  {"the newest version is 2027.1.6.1 now, and not " + after, func(m *updated) { m.offer("2027.1.6.1", program("2027.1.6.1", "well", "")) }},
		"one that was agreed to and is older by now": {"version 2027.1.6.1 is installed already. If your cloud does not use it yet: " + rows.Restart, func(*updated) {
			writeExe(t, InstalledBinaryPath(), string(program("2027.1.6.1", "well", "")), time.Now())
		}},
		"it comes a little at a time": {"the download took too long, so nothing was changed", func(m *updated) {
			prev := fetchLimit
			t.Cleanup(func() { fetchLimit = prev })
			fetchLimit = 200 * time.Millisecond
			m.offer(after, append(program(after, "well", ""), make([]byte, 100_000)...)) // for a quarter of an hour
			m.g.Answer = func(w http.ResponseWriter, r *http.Request) bool {
				for err := error(nil); err == nil && r.Host != "github.com"; time.Sleep(10 * time.Millisecond) {
					_, err = w.Write([]byte("#"))
					_ = http.NewResponseController(w).Flush()
				}
				return r.Host != "github.com"
			}
		}},
		"another program": {"what came is not the right file", func(m *updated) {
			m.g.Offer("/CeeSmag/cloudvault/releases/download/v"+after+"/cloudvault-"+release.Computer, []byte(strings.Replace(string(program(after, "well", "echo ready")), "ready", "READY", 1)))
		}},
		"the network goes away": {"github.com could not be reached, or the connection broke off", func(m *updated) {
			m.g.Answer = func(w http.ResponseWriter, r *http.Request) bool {
				if r.Host == "github.com" {
					return false
				}
				w.Header().Set("Content-Length", "1000000")
				_, _ = w.Write([]byte("#!/bin/sh"))
				return true
			}
		}},
		"it does not start":     {"version " + after + " does not run on this computer, so nothing was changed: it gives no reason", func(m *updated) { m.offer(after, []byte("\x7fELF of another computer")) }},
		"it stops at once":      {"does not run on this computer, so nothing was changed: no such library", func(m *updated) { m.offer(after, []byte("#!/bin/sh\necho no such library >&2; exit 1\n")) }},
		"it is another version": {"does not run on this computer, so nothing was changed: it says that it is " + after + "0", func(m *updated) { m.offer(after, program(after+"0", "well", "")) }},
		"it cannot go on from here": {"version " + after + " cannot be used here, so nothing was changed: line 3 has a comma too many", func(m *updated) {
			m.offer(after, program(after, "well", "echo 'Error: line 3 has a comma too many' >&2; exit 1"))
		}},
		"another update is under way": {"another update is under way already", func(*updated) {
			t.Cleanup(updates(t))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			m := updating(t)
			tt.spoil(m)
			msg, err := (Service{}).InstallUpdate(t.Context(), after)
			if err == nil || !strings.Contains(err.Error(), tt.says) || strings.Contains(err.Error(), "Error:") || msg != "" {
				t.Errorf("%q, %v", msg, err)
			}
			if len(m.signals) > 0 {
				t.Errorf("it was restarted: %v", m.signals)
			}
			if name == "one that was agreed to and is older by now" {
				m.runs = "2027.1.6.1"
			}
			m.is(m.runs)
		})
	}
}

// Who stops it gets away at any moment before the new version is in its place.
func TestAnUpdateCanBeStopped(t *testing.T) {
	m := updating(t)
	ctx, stop := context.WithCancel(t.Context())
	m.offer(after, program(after, "well", "exec sleep 9"))
	prev := TaskOutput
	t.Cleanup(func() { TaskOutput = prev })
	TaskOutput = func(context.Context) io.Writer { time.AfterFunc(50*time.Millisecond, stop); return io.Discard }
	if _, err := (Service{}).InstallUpdate(ctx, after); err == nil || !strings.Contains(err.Error(), "stopped") {
		t.Error(err)
	}
	m.is(before)
}

// updates holds the lock of somebody who updates.
func updates(t *testing.T) (done func()) {
	t.Helper()
	unlock, err := fsatomic.LockDir(t.Context(), filepath.Dir(InstalledBinaryPath()))
	if err != nil {
		t.Fatal(err)
	}
	return unlock
}

// Two at the same time: one of them does it, and the other says so.
func TestTwoUpdatesAtOnce(t *testing.T) {
	m := updating(t)
	comes, let := make(chan bool), make(chan bool)
	m.g.Answer = func(http.ResponseWriter, *http.Request) bool { comes <- true; <-let; return false }
	first := make(chan error)
	go func() { _, err := (Service{}).InstallUpdate(t.Context(), after); first <- err }()
	<-comes
	m.g.Answer = nil
	if _, err := (Service{Wait: true}).InstallUpdate(t.Context(), after); err == nil || !strings.Contains(err.Error(), "another update is under way already") {
		t.Errorf("the second: %v", err)
	}
	close(let)
	if err := <-first; err != nil {
		t.Errorf("the first: %v", err)
	}
	m.is(after)
}

// One that takes longer than a restart is not taken for one that hangs.
func TestASlowUpdate(t *testing.T) {
	m := updating(t)
	m.offer(after, program(after, "slowly", ""))
	if _, err := (Service{}).InstallUpdate(t.Context(), after); err != nil {
		t.Error(err)
	}
	if m.runs != after || release.ReadFound().Failed != "" {
		t.Errorf("%s runs, and %q has failed", m.runs, release.ReadFound().Failed)
	}
}

// A new version that does not go on serving is gone by itself, the one before runs, and it is
// known what did not work.
func TestAnUpdateGoesBack(t *testing.T) {
	const says = "version " + after + " did not work on this computer, so " + before + " is back and runs. Your files are as they were. " + rows.Diagnostics + " says why"
	for serves, signals := range map[string]string{
		"dies":    "[user defined signal 1]",
		"hangs":   "[user defined signal 1 killed]",
		"briefly": "[user defined signal 1]",
		"again":   "[user defined signal 1 killed]",
	} {
		t.Run(serves, func(t *testing.T) {
			m := updating(t)
			m.stop() // it reads what is changed here
			restartTiming.settle = 200 * time.Millisecond
			m.offer(after, program(after, serves, ""))
			msg, err := (Service{}).InstallUpdate(t.Context(), after)
			if msg != "" || fmt.Sprint(err) != says || fmt.Sprint(m.signals) != signals {
				t.Errorf("%q, %v, signals %v", msg, err, m.signals)
			}
			if failed := release.ReadFound().Failed; failed != after {
				t.Errorf("it is noted that %q has failed", failed)
			}
			m.is(before)
		})
	}
	t.Run("the one before does not come either", func(t *testing.T) {
		m := updating(t)
		m.offer(after, program(after, "hangs", ""))
		writeExe(t, InstalledBinaryPath(), string(program(before, "hangs", "")), time.Now())
		_, err := (Service{}).InstallUpdate(t.Context(), after)
		if err == nil || !strings.Contains(err.Error(), "the one before does not answer yet: nobody can reach your cloud now. "+rows.Start+" tries again") {
			t.Error(err)
		}
		m.state = "well"
		m.is(before)
	})
}

// A cloud that is off stays so, and one that cannot be restarted is not blamed on the new version.
func TestAnUpdateWithoutARestart(t *testing.T) {
	for name, set := range map[string]func(*updated){
		"off":                    func(m *updated) { m.pid = 0 },
		"it cannot be restarted": func(*updated) { signalProcess = func(int, syscall.Signal) error { return syscall.EPERM } },
	} {
		for serves, want := range map[string]string{"well": after, "dies": before} { // it has to show that it can when it starts next
			m := updating(t)
			m.stop()
			m.offer(after, program(after, serves, ""))
			writeExe(t, beside("tried"), "", time.Now()) // of an update that a power cut has ended
			set(m)
			out := follow(t)
			msg, err := (Service{}).InstallUpdate(t.Context(), after)
			if err != nil || msg != "CloudVault "+after+" is installed. It is in use when your cloud starts next." || len(m.signals) > 0 || release.ReadFound().Failed != "" {
				t.Errorf("%s: %q, %v, signals %v", name, msg, err, m.signals)
			}
			if said := strings.Join(out.Lines(), " "); strings.Contains(said, "Restart") || strings.Contains(said, "See") || name == "off" && strings.Contains(out.steps[0], "Restart") {
				t.Errorf("%s: nothing is restarted, and it says %q, %q", name, said, out.steps)
			}
			m.boot()
			m.is(want)
		}
	}
}

// The share of the download ends with it: a row that stays at 100% while the cloud restarts looks stuck.
func TestTheDownloadEndsWithItsStep(t *testing.T) {
	updating(t)
	var out logs.Output
	prev, signal := TaskOutput, signalProcess
	t.Cleanup(func() { TaskOutput = prev })
	TaskOutput = func(context.Context) io.Writer { return &out }
	signalProcess = func(pid int, sig syscall.Signal) error {
		if pct, known := out.Percent(); known {
			t.Errorf("while the cloud restarts it is at %v%%", pct)
		}
		return signal(pid, sig)
	}
	if _, err := (Service{}).InstallUpdate(t.Context(), after); err != nil {
		t.Fatal(err)
	}
	if names, at := out.Steps(); len(names) != 4 || at != 3 {
		t.Errorf("the steps are %q, and it ends at %d", names, at)
	}
}

// A cloud that does not stop has not restarted, and nobody is told that it has.
func TestAnUpdateOfACloudThatDoesNotStop(t *testing.T) {
	m, out := updating(t), follow(t)
	signalProcess = func(int, syscall.Signal) error { return nil }
	msg, err := (Service{}).InstallUpdate(t.Context(), after)
	if msg != "" || err == nil || err.Error() != "CloudVault "+after+" is installed. But your cloud did not stop for the restart. If it does not use the new version yet: "+rows.Restart {
		t.Errorf("%q, %v", msg, err)
	}
	if last := out.steps[len(out.steps)-1]; last != "Restart your cloud" {
		t.Errorf("it ends at the step %q", last)
	}
	m.boot()
	m.is(after)
}

// The first dashboard after an update says that the new version is installed, and no other one does.
func TestANewVersionSaysThatItIsInstalled(t *testing.T) {
	uses, off := "Version "+after+" is installed. Your cloud uses it.", "Version "+after+" is installed. Your cloud uses it when it starts next."
	m := updating(t)
	says := func(when, want string) {
		t.Helper()
		if got := JustInstalled(loadConfig()); got != want {
			t.Errorf("%s: %q, want %q", when, got, want)
		}
	}
	says("on a new computer", "")
	if err := config.WriteFileAtomic(release.FoundPath(), fmt.Appendf(nil, `{"looked":"2027-01-01T08:00:00Z","failed":"","version":%q}`, after), 0o600); err != nil { // by 2027.1.1.12
		t.Fatal(err)
	}
	says("before the update", "")
	if _, err := (Service{}).InstallUpdate(t.Context(), after); err != nil {
		t.Fatal(err)
	}
	config.Version = after
	says("after it", uses)
	says("the next time", "")

	release.NoteFailed(after) // it did not come to run after all
	config.Version = before
	says("the version of before again", "")
	config.Version, m.pid = after, 0
	says("installed once more, and the cloud is off", off)
}

// "cloudvault start" after an update of a cloud that was off. The first start of a bad version
// fails, and the system starts the one before some seconds later: that is waited for, and said.
func TestStartSaysThatTheVersionOfBeforeIsBack(t *testing.T) {
	timing := startTiming
	t.Cleanup(func() { startTiming = timing })
	startTiming.poll, startTiming.tries = 10*time.Millisecond, 20
	for serves, want := range map[string]string{
		"well": "Your cloud is on.",
		"dies": "Your cloud is on. Version " + after + " did not come to run, so the one before is back.",
	} {
		for _, scope := range []ServiceScope{ScopeUser, ScopeSystem} {
			m := updating(t)
			m.pid = 0
			m.offer(after, program(after, serves, ""))
			if _, err := (Service{}).InstallUpdate(t.Context(), after); err != nil {
				t.Fatal(err)
			}
			commands(t)
			systemd := func(args ...string) error {
				if !slices.Contains(args, "start") {
					return nil
				}
				var failed error
				if serves == "dies" {
					UndoFailedUpdate(InstalledBinaryPath())
					failed = errors.New("exit status 1")
				}
				time.AfterFunc(50*time.Millisecond, func() { m.mu.Lock(); defer m.mu.Unlock(); m.boot() })
				return failed
			}
			runUserSystemctl, runPrivilegedQuiet = systemd, systemd
			writeExe(t, serviceUnitPath, "[Service]\nExecStart="+viaEnv+InstalledBinaryPath()+" --server\n", time.Now())
			msg, err := (Service{}).StartWithScope(t.Context(), scope)
			if msg = strings.Replace(msg, ": http://127.0.0.1:1.", ".", 1); err != nil || msg != want {
				t.Errorf("%s, %s: %q, %v", serves, scope, msg, err)
			}
		}
	}
	updating(t).pid = 0
	commands(t)
	runUserSystemctl = func(...string) error { return errors.New("exit status 1") }
	if _, err := (Service{}).StartWithScope(t.Context(), ScopeUser); err == nil || !strings.Contains(err.Error(), "your cloud did not start") {
		t.Errorf("without an update there is nothing to wait for: %v", err)
	}
}

// The disk with the files comes late, for which the service tries again for five minutes. No
// version can start without it, so that is not the fault of the new one.
func TestADiskThatComesLateIsNoFailedUpdate(t *testing.T) {
	m := updating(t)
	disk := filepath.Join(t.TempDir(), "disk")
	if _, err := UseStorageFolder(disk, config.Update); err != nil {
		t.Fatal(err)
	}
	m.pid = 0
	if _, err := (Service{}).InstallUpdate(t.Context(), after); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(disk, disk+".unplugged"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if UndoFailedUpdate(InstalledBinaryPath()) {
			t.Fatal("the one before is back")
		}
	}
	if err := os.Rename(disk+".unplugged", disk); err != nil {
		t.Fatal(err)
	}
	m.boot()
	m.is(after)
}

// Who installs it is killed before the end. The server waits for that, and then removes the old
// one: else it would come back months later, with the first start that fails.
func TestTheOldOneGoesWhenWhoUpdatesIsGone(t *testing.T) {
	m := updating(t)
	m.stop()
	killed := updates(t)
	writeExe(t, beside("old"), string(program(before, "well", "")), time.Now())
	writeExe(t, InstalledBinaryPath(), string(program(after, "well", "")), time.Now())
	m.boot()
	for end := time.Now().Add(5 * time.Second); fileExists(beside("tried")) && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
	}
	if !fileExists(beside("old")) {
		t.Error("the old one is gone while somebody may still want to go back")
	}
	killed()
	m.is(after)
}

// One that is stopped in good order did not fail, however soon.
func TestAnUpdateThatIsStoppedSoonAfterwards(t *testing.T) {
	m := updating(t)
	m.stop()
	restartTiming.settle = time.Hour
	writeExe(t, beside("old"), string(program(before, "well", "")), time.Now())
	writeExe(t, InstalledBinaryPath(), string(program(after, "well", "")), time.Now())
	m.boot()
	m.boot()
	m.stop()
	m.is(after)
}

// The computer goes off in the middle, and is switched on again. Whatever the moment was, a
// version serves afterwards, and the next update works.
func TestAPowerCutDuringAnUpdate(t *testing.T) {
	put := func(t *testing.T, ext, version, serves string) {
		writeExe(t, beside(ext), string(program(version, serves, "")), time.Now())
	}
	for name, tt := range map[string]struct {
		left func(t *testing.T)
		want string
	}{
		"while it is fetched":      {func(t *testing.T) { put(t, "new/cloudvault", after, "well") }, before},
		"when the old one is kept": {func(t *testing.T) { put(t, "old", before, "well") }, before},
		"when the old one is kept, and again at the next start": {func(t *testing.T) { // two names of one file
			if err := os.Link(InstalledBinaryPath(), beside("tried")); err != nil {
				t.Fatal(err)
			}
		}, before},
		"when the new one is in its place": {func(t *testing.T) {
			put(t, "old", before, "well")
			writeExe(t, InstalledBinaryPath(), string(program(after, "well", "")), time.Now())
		}, after},
		"when a bad one is in its place": {func(t *testing.T) {
			put(t, "old", before, "well")
			writeExe(t, InstalledBinaryPath(), string(program(after, "dies", "")), time.Now())
		}, before},
		"when a bad one has started": {func(t *testing.T) {
			put(t, "tried", before, "well")
			writeExe(t, InstalledBinaryPath(), string(program(after, "dies", "")), time.Now())
		}, before},
		"when it has served": {func(t *testing.T) {
			put(t, "old", before, "well")
			writeExe(t, InstalledBinaryPath(), string(program(after, "well", "")), time.Now())
		}, after},
		"when a good one was about to serve": {func(t *testing.T) { // nobody can tell that from a bad one
			put(t, "tried", before, "well")
			writeExe(t, InstalledBinaryPath(), string(program(after, "well", "")), time.Now())
		}, before},
	} {
		t.Run(name, func(t *testing.T) {
			m := updating(t)
			m.stop()
			tt.left(t)
			m.boot()
			if m.runs != tt.want || m.state != "well" {
				t.Errorf("%s runs %s", m.runs, m.state)
			}
			m.tidy()
			if failed := release.ReadFound().Failed; failed != "" && tt.want == before { // it can be installed again
				m.offer(after, program(after, "well", ""))
				if _, err := (Service{}).InstallUpdate(t.Context(), after); err != nil {
					t.Error(err)
				}
				m.is(after)
			}
			m.offer("2027.1.6.1", program("2027.1.6.1", "well", ""))
			if _, err := (Service{}).InstallUpdate(t.Context(), "2027.1.6.1"); err != nil {
				t.Error(err)
			}
			m.is("2027.1.6.1")
		})
	}
}

// A server of another program than the installed one, such as one that is being developed, leaves all of this alone.
func TestOnlyTheInstalledServerLooksAfterAnUpdate(t *testing.T) {
	updating(t).stop()
	for _, ext := range []string{"old", "tried"} {
		writeExe(t, beside(ext), "", time.Now())
		if UndoFailedUpdate(CurrentExecutable()) {
			t.Error("another program went back")
		}
		FinishUpdate(t.Context(), CurrentExecutable())
		if !fileExists(beside(ext)) {
			t.Errorf("another program has tidied up the .%s", ext)
		}
	}
}

// The web app of the version before stays until nobody can go back to that any more.
func TestTheWebAppOfAnUpdate(t *testing.T) {
	m := updating(t)
	m.tidy()
	m.stop()
	m.g.OfferWeb(t, "1.0.0", map[string]string{"index.html": "one"})
	if err := (Service{}).Prepare(t.Context()); err != nil || release.InstalledWeb() != "" {
		t.Errorf("nobody wants one, and there is %q: %v", release.InstalledWeb(), err)
	}
	if err := release.InstallWeb(t.Context(), io.Discard); err != nil {
		t.Fatal(err)
	}
	m.g.OfferWeb(t, "2.0.0", map[string]string{"index.html": "two"})
	if err := (Service{}).Prepare(t.Context()); err != nil || !fileExists(release.WebDir("1.0.0")) || !fileExists(release.WebDir("2.0.0")) {
		t.Errorf("both should be there: %v", err)
	}
	done := updates(t)
	ctx, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	FinishUpdate(ctx, InstalledBinaryPath())
	if !fileExists(release.WebDir("1.0.0")) {
		t.Error("the update is not over yet")
	}
	done()
	FinishUpdate(t.Context(), InstalledBinaryPath())
	if fileExists(release.WebDir("1.0.0")) || release.InstalledWeb() != "2.0.0" {
		t.Error("the one before is still there")
	}
}

// The new version says whether it could go on from here, for a cloud that runs.
func TestPrepareLooksAtTheSettings(t *testing.T) {
	m := updating(t)
	if err := config.Update(func(c *config.Config) { c.StorageDir = filepath.Join(t.TempDir(), "gone") }); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.LoadConfig().StorageDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (Service{}).Prepare(t.Context()); err == nil || !strings.Contains(err.Error(), "the folder for your files is no use") {
		t.Error(err)
	}
	m.pid = 0
	if err := (Service{}).Prepare(t.Context()); err != nil {
		t.Errorf("one that is off stays off, whatever the settings are: %v", err)
	}
}

func TestReadUpdate(t *testing.T) {
	m := updating(t)
	cfg := *config.LoadConfig()
	if u := ReadUpdate(cfg); u.New != "" || !u.Looked.IsZero() || !u.On || u.Now != before {
		t.Errorf("nobody has looked: %+v", u)
	}
	found := func(version string) {
		t.Helper()
		text := `{"looked":"2027-01-06T08:00:00Z","version":"` + version + `","news":["It is faster."],"files":{"` + release.Computer + `":{"size":40000000}}}`
		if err := config.WriteFileAtomic(release.FoundPath(), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		runs, own, found, want string
		byHand                 bool
	}{
		{before, before, after, after, false},
		{before, after, after, "", false}, // a dashboard that is newer than the cloud
		{after, before, after, "", false}, // a dashboard that was open during the update
		{"", before, after, after, false},
		{after, after, before, "", false},
		{before, before + "-dirty", after, after, true},
		{"", before + "-dirty", after, after, true},
		{"", after + "-dirty", after, "", false},
		{"", "0.0.0-dev", after, after, true}, // nobody can tell, so it is said
		{"", "0.0.0-dev", "", "", false},
	} {
		config.Version, m.runs = tt.own, tt.runs
		m.pid = len(tt.runs)
		found(tt.found)
		if u := ReadUpdate(cfg); u.New != tt.want || (u.ByHand != "") != tt.byHand || u.Looked.IsZero() || u.New != "" && (u.Size != "38.1 MB" || u.News[0] != "It is faster.") {
			t.Errorf("%+v: %+v", tt, u)
		}
	}
	config.Version = before
	found(after)
	release.NoteFailed(after)
	if u := ReadUpdate(cfg); !u.Failed || !strings.HasPrefix(u.Question()[0], "It was installed before, and did not come to run.") || u.helps() != "Install it again" {
		t.Errorf("it was installed before: %+v", u)
	}
	found("2027.1.6.1")
	release.NoteFailed(after)
	if u := ReadUpdate(cfg); u.Failed || u.helps() != "Install it" {
		t.Errorf("a newer one has done nothing wrong: %+v", u)
	}
	cfg.UpdateCheck = false
	found(after)
	if u := ReadUpdate(cfg); u.New != after || u.Told() != "" {
		t.Errorf("switched off, and it tells %q: %+v", u.Told(), u)
	}
}

// What is not CloudVault's to replace stays, and it is said what to do.
func TestUpdatesByHand(t *testing.T) {
	link := func(t *testing.T, from, to string) {
		t.Helper()
		if err := errors.Join(os.MkdirAll(filepath.Dir(from), 0o755), os.Symlink(to, from)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(from) })
	}
	for name, tt := range map[string]struct {
		is   func(t *testing.T)
		says string
	}{
		"a command that leads to a git workspace": {func(t *testing.T) {
			dir := t.TempDir()
			writeExe(t, filepath.Join(dir, "cloudvault"), "x", time.Now())
			writeExe(t, filepath.Join(dir, ".git", "HEAD"), "x", time.Now())
			link(t, userCommandLink(), filepath.Join(dir, "cloudvault"))
		}, "was built from its source"},
		"a build with changes":   {func(*testing.T) { config.Version = before + "-dirty" }, "was built from its source"},
		"a build of a developer": {func(*testing.T) { config.Version = "0.0.0-dev" }, "was built from its source"},
		"a package": {func(t *testing.T) {
			writeExe(t, packagedCommand, "x", time.Now())
			if err := os.Chmod(packagedCommand, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Remove(packagedCommand) })
		}, "came with a package"},
		"with sudo": {func(t *testing.T) {
			t.Setenv("SUDO_USER", "user")
			prev := geteuid
			t.Cleanup(func() { geteuid = prev })
			geteuid = func() int { return 0 }
		}, "without sudo"},
		"not installed": {func(*testing.T) { _ = os.RemoveAll(filepath.Dir(InstalledBinaryPath())) }, "is not installed for this account yet"},
		"that of another account": {func(t *testing.T) {
			_ = os.RemoveAll(filepath.Dir(InstalledBinaryPath()))
			writeExe(t, serviceUnitPath, "[Service]\nUser=somebody\n", time.Now())
		}, "the service on this computer is that of the account somebody"},
	} {
		t.Run(name, func(t *testing.T) {
			m := updating(t)
			tt.is(t)
			if os.Geteuid() == 0 && name == "a package" {
				t.Skip("root may write everywhere")
			}
			msg, err := (Service{}).InstallUpdate(t.Context(), after)
			if err == nil || !strings.Contains(err.Error(), tt.says) || len(m.signals) > 0 || len(m.g.Asked()) > 0 {
				t.Errorf("%q, %v, signals %v, asked for %q", msg, err, m.signals, m.g.Asked())
			}
		})
	}
	updating(t)
	link(t, userCommandLink(), InstalledBinaryPath())
	link(t, systemCommandLink, InstalledBinaryPath())
	if how := byHand(); how != "" {
		t.Errorf("one that is installed as always: %s", how)
	}
}

// The new program is in its place, and the cloud still runs with the one before, as when whoever
// installed it was killed. Then a restart is what helps, and not to install it again.
func TestANewVersionThatWaitsForTheRestart(t *testing.T) {
	updating(t)
	data, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	writeExe(t, InstalledBinaryPath(), string(data), time.Now())
	server := exec.CommandContext(t.Context(), InstalledBinaryPath(), "-test.run=^TestHelperHoldsTheLock$") // it runs until it is killed
	server.Env = append(os.Environ(), "CLOUDVAULT_TEST_LOCK="+t.TempDir())
	if _, err := server.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Process.Kill(); _ = server.Wait() })
	serviceStatus = func() ServiceStatus { return ServiceStatus{Active: true, PID: server.Process.Pid} }
	writeExe(t, serviceUnitPath, "[Service]\nExecStart="+viaEnv+InstalledBinaryPath()+" --server\n", time.Now())
	note := fmt.Sprintf(`{"looked":"2027-01-06T08:00:00Z","version":%q}`, after)
	if err := config.WriteFileAtomic(release.FoundPath(), []byte(note), 0o600); err != nil {
		t.Fatal(err)
	}
	says := func(restart bool, update, look string) {
		t.Helper()
		st := ReadServiceState(t.Context(), loadConfig())
		if st.Pending.Program != restart || st.Update.New != update {
			t.Errorf("a restart is needed: %v, and %q can be installed", st.Pending.Program, st.Update.New)
		}
		if msg, err := (Service{}).LookForUpdate(t.Context()); err != nil || !strings.Contains(msg, look) {
			t.Errorf("%q, %v", msg, err)
		}
	}
	says(false, after, "To install it: "+rows.Update)
	program := InstalledBinaryPath() + ".next"
	writeExe(t, program, "the new one", time.Now())
	if err := os.Rename(program, InstalledBinaryPath()); err != nil {
		t.Fatal(err)
	}
	says(true, "", "is in use after a restart: "+rows.Restart)
	writeExe(t, serviceUnitPath, "[Service]\nExecStart=/usr/bin/cloudvault --server\n", time.Now()) // that is another program anyway
	says(false, after, "To install it: "+rows.Update)
}

func TestUninstallRemovesWhatWasNoted(t *testing.T) {
	updating(t)
	commands(t)
	writeExe(t, release.FoundPath(), "{}", time.Now())
	writeExe(t, tray.ToldPath(), after, time.Now())
	writeExe(t, config.LoggedOutPath(), "{}", time.Now())
	Uninstall(loadConfig(), "", nil, io.Discard)
	if fileExists(release.FoundPath()) || fileExists(tray.ToldPath()) || fileExists(config.LoggedOutPath()) || fileExists(filepath.Dir(InstalledBinaryPath())) {
		t.Error("something is left")
	}
}

func TestLookForUpdate(t *testing.T) {
	m := updating(t)
	noted := look
	look = func(ctx context.Context) (release.List, error) {
		l, err := noted(ctx)
		return l, errors.Join(err, config.WriteFileAtomic(release.FoundPath(), fmt.Appendf(nil, `{"looked":"2027-01-06T08:00:00Z","version":%q}`, l.Version), 0o600))
	}
	says := func(want string) {
		t.Helper()
		if msg, err := (Service{}).LookForUpdate(t.Context()); err != nil || msg != want {
			t.Errorf("%q, %v", msg, err)
		}
	}
	says("There is a new version, " + after + ". To install it: " + rows.Update + ".")
	m.runs = after
	says("There is no newer version than yours, " + after + ".")
	m.pid, config.Version = 0, before+"-dirty"
	says("There is a new version, " + after + ". This CloudVault was built from its source on this computer. Get the source of the new version, and build it as you did before.")
	look = func(context.Context) (release.List, error) { return release.List{}, release.ErrNotSigned }
	if msg, err := (Service{}).LookForUpdate(t.Context()); msg != "" || !errors.Is(err, release.ErrNotSigned) {
		t.Errorf("%q, %v", msg, err)
	}
}

// The server looks some minutes after its start, and then once a day, unless it is switched
// off. When it could not it tries again in an hour, and says nothing.
func TestTheServerLooksOnceADay(t *testing.T) {
	updating(t)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var mu sync.Mutex
		var at []string
		var fails error
		look = func(context.Context) (release.List, error) {
			mu.Lock()
			defer mu.Unlock()
			at = append(at, time.Since(start).String())
			if fails != nil {
				return release.List{}, fails
			}
			return release.List{}, config.WriteFileAtomic(release.FoundPath(), fmt.Appendf(nil, `{"looked":%q}`, time.Now().Format(time.RFC3339)), 0o600)
		}
		ctx, stop := context.WithCancel(t.Context())
		go LookForUpdates(ctx)
		looks := func(during time.Duration, now error, want string) {
			t.Helper()
			mu.Lock()
			at, fails = nil, now
			mu.Unlock()
			time.Sleep(during)
			synctest.Wait()
			mu.Lock()
			defer mu.Unlock()
			if got := strings.Join(at, " "); got != want {
				t.Errorf("it has looked at %s, want %s", got, want)
			}
		}
		looks(4*time.Minute, nil, "")
		looks(44*time.Hour, nil, "5m0s 24h5m0s")
		looks(7*time.Hour, errors.New("no internet"), "48h5m0s 49h5m0s 50h5m0s")
		if err := config.Update(func(c *config.Config) { c.UpdateCheck = false }); err != nil {
			t.Fatal(err)
		}
		looks(48*time.Hour, nil, "")
		stop()
	})
}
