package tray

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// until waits for ok, and complains when it does not come.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

// The icon has a yellow dot as long as a new version waits, and shows on and off as before.
func TestTheIconShowsANewVersion(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	icons := [][]byte{trayIconOn, trayIconOff, trayIconOnNew, trayIconOffNew}
	for i, icon := range icons {
		if len(SystrayIcon(icon)) == len(icon) || slices.ContainsFunc(icons[:i], func(other []byte) bool { return bytes.Equal(icon, other) }) {
			t.Errorf("icon %d is none, or one that there is already", i)
		}
	}
	var mu sync.Mutex
	online, version := false, ""
	set := func(on bool, v string) { mu.Lock(); defer mu.Unlock(); online, version = on, v }
	var told []string
	r := newTrayRunner(t.Context(), Callbacks{
		CheckStatus: func() (bool, error) { mu.Lock(); defer mu.Unlock(); return online, nil },
		NewVersion:  func() string { mu.Lock(); defer mu.Unlock(); return version },
	})
	r.pollInterval = time.Millisecond
	r.notify = func(version string) error { mu.Lock(); defer mu.Unlock(); told = append(told, version); return nil }
	ui := &fakeTrayUI{}
	r.wg.Go(func() { r.pollStatusLoop(ui) })
	defer r.onExit()
	shows := func(icon []byte, says string) {
		t.Helper()
		want := SystrayIcon(icon)
		until(t, "there is another icon", func() bool {
			ui.mu.Lock()
			defer ui.mu.Unlock()
			return bytes.Equal(ui.icon, want) && ui.tooltip == "CloudVault: server is "+says && ui.status == "● Server is "+says
		})
	}
	shows(trayIconOff, "stopped")
	set(false, "2027.1.5.2")
	shows(trayIconOffNew, "stopped. There is a new version: 2027.1.5.2")
	set(true, "2027.1.5.2")
	shows(trayIconOnNew, "running. There is a new version: 2027.1.5.2")
	set(true, "2027.1.6.1")
	shows(trayIconOnNew, "running. There is a new version: 2027.1.6.1")
	set(true, "")
	shows(trayIconOn, "running")
	set(true, "2027.1.6.1") // the same one again
	shows(trayIconOnNew, "running. There is a new version: 2027.1.6.1")
	mu.Lock()
	defer mu.Unlock()
	if fmt.Sprint(told) != "[2027.1.5.2 2027.1.6.1]" {
		t.Errorf("notifications of %q", told)
	}
}

func TestANotificationComesOnce(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	var told, logged []string
	var fails error
	login := func(versions ...string) { // the icon comes again, as after a restart
		r := newTrayRunner(t.Context(), Callbacks{LogDebug: func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }})
		r.notify = func(version string) error { told = append(told, version); return fails }
		for _, v := range versions {
			r.tell(v)
			r.tell(v)
		}
	}
	says := func(want string) {
		t.Helper()
		if got := strings.Join(told, " "); got != want {
			t.Errorf("notifications of %q, want %q", got, want)
		}
		told = nil
	}
	login("", "2027.1.5.2", "2027.1.5.2")
	says("2027.1.5.2")
	login("2027.1.5.2", "2027.1.6.1")
	says("2027.1.6.1")
	fails = errors.New("nobody shows notifications")
	login("2027.1.7.1", "2027.1.7.1", "2027.1.7.1")
	says("2027.1.7.1")
	if len(logged) != 1 {
		t.Errorf("it is logged %d times: %q", len(logged), logged)
	}
	fails = nil
	login("2027.1.7.1") // at the next login somebody does
	says("2027.1.7.1")
	login("2027.1.7.1")
	says("")
}

// desktop shows notifications, as that of a real one does, on a D-Bus of its own.
type desktop chan string

func (d desktop) Notify(app string, _ uint32, icon, summary, body string, _ []string, _ map[string]dbus.Variant, _ int32) (uint32, *dbus.Error) {
	d <- fmt.Sprintf("%s (%s): %s: %s", app, icon, summary, body)
	return 1, nil
}

func TestTheNotificationReachesTheDesktop(t *testing.T) {
	dir, err := os.MkdirTemp("", "bus") // t.TempDir is too long for a socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	// Not the bus of a session as the system has it: that would start the notifications of a real desktop.
	conf := `<busconfig><type>session</type><listen>unix:dir=` + dir + `</listen><policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`
	if err := os.WriteFile(filepath.Join(dir, "conf"), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	daemon := exec.CommandContext(t.Context(), "dbus-daemon", "--config-file="+filepath.Join(dir, "conf"), "--nofork", "--nopidfile", "--print-address=1")
	out, err := daemon.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := daemon.Start(); err != nil {
		t.Skipf("no D-Bus for a test: %v", err)
	}
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	connect := func() *dbus.Conn {
		conn, err := dbus.Connect(strings.TrimSpace(address))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	icon := connect()
	if err := notify(t.Context(), icon, "2027.1.5.2"); err == nil {
		t.Error("nobody shows notifications, and it says that one was shown")
	}
	screen, shown := connect(), make(desktop, 1)
	if err := screen.Export(shown, "/org/freedesktop/Notifications", "org.freedesktop.Notifications"); err != nil {
		t.Fatal(err)
	}
	if _, err := screen.RequestName("org.freedesktop.Notifications", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	if err := notify(t.Context(), icon, "2027.1.5.2"); err != nil {
		t.Fatal(err)
	}
	if got := <-shown; got != "CloudVault (cloudvault): CloudVault 2027.1.5.2: There is a new version. The dashboard says what is new." {
		t.Error(got)
	}
}
