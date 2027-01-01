package system

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/media"
	"cloudvault/internal/release"
)

// testHome is the temporary home every test runs in.
var testHome string

// TestMain points HOME, the XDG folders and TMPDIR at a temporary directory
// and stubs every command that would touch the real system: no sudo, no
// systemctl, no ufw, no signals to the real service, no tray, no browser and
// no system paths. checkIsolated aborts the run if the config would be read
// from outside the temporary home.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "cloudvault-system-test-home-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "TestMain:", err)
		os.Exit(1)
	}
	testHome = dir
	if err := os.MkdirAll(filepath.Join(dir, "tmp"), 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "TestMain:", err)
		os.Exit(1)
	}
	for k, v := range map[string]string{
		"HOME":            dir,
		"XDG_CONFIG_HOME": filepath.Join(dir, ".config"),
		"XDG_DATA_HOME":   filepath.Join(dir, ".local", "share"),
		"XDG_CACHE_HOME":  filepath.Join(dir, ".cache"),
		"XDG_STATE_HOME":  filepath.Join(dir, ".local", "state"),
		"XDG_RUNTIME_DIR": filepath.Join(dir, "tmp"), // the real service listens on a control socket in the real one
		"TMPDIR":          filepath.Join(dir, "tmp"),
		"SUDO_USER":       "",
		"DISPLAY":         "",
		"WAYLAND_DISPLAY": "",
	} {
		if err := os.Setenv(k, v); err != nil {
			fmt.Fprintln(os.Stderr, "TestMain:", err)
			os.Exit(1)
		}
	}
	stubSystem(dir)
	if err := checkIsolated(dir); err != nil {
		fmt.Fprintln(os.Stderr, "TestMain:", err)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir) // best effort: a leftover temp dir is harmless
	os.Exit(code)
}

// errBlocked is what every stubbed privileged command returns.
func errBlocked(what string, args ...any) error {
	return fmt.Errorf("%s blocked in tests: %v", what, args)
}

// stubSystem replaces every hook that reaches the real machine.
func stubSystem(dir string) {
	runPrivileged = func(args ...string) error { return errBlocked("sudo", args) }
	runPrivilegedQuiet = func(args ...string) error { return errBlocked("sudo -n", args) }
	runPrivilegedOutput = func(args ...string) (string, error) { return "", errBlocked("sudo -n", args) }
	runPrivilegedTo = func(_ io.Writer, args ...string) (string, error) { return "", errBlocked("sudo -n", args) }
	sudoReady = func() bool { return false }
	systemctlQuery = func(string) bool { return false }
	runUserSystemctl = func(args ...string) error { return errBlocked("systemctl --user", args) }
	queryUserSystemctl = func(string) bool { return false }
	enableUserLinger = func() error { return errBlocked("loginctl enable-linger") }
	serviceStatus = func() ServiceStatus { return ServiceStatus{UptimeStr: "Inactive"} }
	serviceOnline = func(string) bool { return false }
	serviceVersion = func(string) string { return "" }
	look = func(context.Context) (release.List, error) {
		return release.List{}, errBlocked("looking for a new version")
	}
	signalProcess = func(pid int, sig syscall.Signal) error { return errBlocked("signal", sig, pid) }
	serverPIDs = func() []int { return nil }
	listenProbe = func(network, addr string) (net.Listener, error) {
		if strings.HasSuffix(addr, ":8080") {
			panic("a test would open the port of the real service: " + addr)
		}
		return net.Listen(network, addr)
	}
	otherFirewall = func() string { return "" }
	firewallAllow = func(port string) ([]string, error) { return nil, errBlocked("ufw allow", port) }
	firewallBlock = func(port string, _ func(...string) error) ([]string, error) {
		return nil, errBlocked("ufw delete", port)
	}
	openURL = func(url string) error { return errBlocked("browser", url) }
	hasGraphicalSession = func() bool { return false }
	startTrayNow = func(string) {}
	stopTray = func() {}
	installTrayAutostart = func(string, string, int, int) error { return nil }
	removeTrayAutostart = func(string) {}
	detectDevices = func() []media.Device { return nil }
	launchPause = func(time.Duration) {}
	stopSettle = 0
	startTiming.poll, startTiming.tries = time.Millisecond, 2
	restartTiming.poll, restartTiming.stopWithin, restartTiming.upWithin, restartTiming.settle = time.Millisecond, 20*time.Millisecond, 20*time.Millisecond, 0
	serviceUnitPath = filepath.Join(dir, "etc", "cloudvault.service")
	packagedUnitPath = filepath.Join(dir, "etc", "packaged.service")
	packagedCommand = filepath.Join(dir, "usr-bin", "cloudvault")
	systemCommandLink = filepath.Join(dir, "usr-local-bin", "cloudvault")
	awakePath = filepath.Join(dir, "etc", "sleep.conf.d", "60-cloudvault.conf")
	mountsPath = filepath.Join(dir, "etc", "mounts")
	lookPath = func(string) (string, error) { return "", errors.New("not found") }
	UFWConfPath = filepath.Join(dir, "etc", "ufw", "ufw.conf")
	UFWRulesPaths = []string{filepath.Join(dir, "etc", "ufw", "user.rules")}
}

// checkIsolated fails when the config or the system files would be outside
// the temporary home.
func checkIsolated(dir string) error {
	for _, p := range []string{config.ConfigFilePath(), serviceUnitPath, UserServiceUnitPath(), systemCommandLink, InstalledBinaryPath(), resumeMarkerPath()} {
		if rel, err := filepath.Rel(dir, p); err != nil || rel == ".." || filepath.IsAbs(rel) || len(rel) >= 2 && rel[:2] == ".." {
			return fmt.Errorf("%s is outside the temporary home %s", p, dir)
		}
	}
	return nil
}

func TestHomeIsIsolated(t *testing.T) {
	if err := checkIsolated(testHome); err != nil {
		t.Fatal(err)
	}
}
