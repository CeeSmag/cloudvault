package tui

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// testHome is the temporary home every test runs in.
var testHome string

// TestMain points HOME and the XDG folders at a temporary directory before
// any test runs, so no test can read or change the real ~/.config (the
// CloudVault config or the Tailscale login).
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "cloudvault-tui-test-home-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "TestMain: cannot create a temporary home:", err)
		os.Exit(1)
	}
	testHome = dir
	_ = os.MkdirAll(filepath.Join(dir, "tmp"), 0700)
	for k, v := range map[string]string{
		"HOME":            dir,
		"XDG_CONFIG_HOME": filepath.Join(dir, ".config"),
		"XDG_DATA_HOME":   filepath.Join(dir, ".local", "share"),
		"XDG_CACHE_HOME":  filepath.Join(dir, ".cache"),
		"XDG_STATE_HOME":  filepath.Join(dir, ".local", "state"),
		"SUDO_USER":       "",
		"TMPDIR":          filepath.Join(dir, "tmp"),
		"DISPLAY":         "", // never start a tray (or browser) from a test
		"WAYLAND_DISPLAY": "",
	} {
		if err := os.Setenv(k, v); err != nil {
			fmt.Fprintln(os.Stderr, "TestMain:", err)
			os.Exit(1)
		}
	}
	// Nothing in the test run may touch the real system: no sudo, no
	// systemctl, no killing the real tray, no writing /etc.
	runPrivileged = func(args ...string) error {
		return fmt.Errorf("privileged command blocked in tests: %v", args)
	}
	systemctlQuery = func(string) bool { return false }
	stopTray = func() {}
	// The real service is never read, signalled or restarted.
	sudoReady = func() bool { return false }
	serviceStatus = func() SystemdStatus { return SystemdStatus{UptimeStr: "Inactive"} }
	signalProcess = func(pid int, sig syscall.Signal) error {
		return fmt.Errorf("signal %v to %d blocked in tests", sig, pid)
	}
	serviceOnline = func(*Config) bool { return false }
	runPrivilegedOutput = func(args ...string) (string, error) {
		return "", fmt.Errorf("privileged command blocked in tests: %v", args)
	}
	serviceUnitPath = filepath.Join(dir, "etc", "cloudvault.service")
	systemCommandLink = filepath.Join(dir, "usr-local-bin", "cloudvault")
	detectAvailableDevices = func() []TranscodeDevice {
		return []TranscodeDevice{
			{
				ID:         "amd-igpu",
				Name:       "AMD iGPU",
				Vendor:     "AMD",
				Kind:       "iGPU",
				Encoder:    "vaapi",
				RenderNode: "/dev/dri/renderD128",
				Detail:     "AMD integrated GPU hardware encoding (VAAPI)",
				IsDiscrete: false,
			},
			{
				ID:         "cpu",
				Name:       "CPU",
				Vendor:     "CPU",
				Kind:       "CPU",
				Encoder:    "cpu",
				Detail:     "Universal software encoding (libx264)",
				IsDiscrete: false,
			},
		}
	}

	if err := checkIsolated(); err != nil {
		fmt.Fprintln(os.Stderr, "TestMain: refusing to run tests:", err)
		os.Exit(1)
	}

	code := m.Run()

	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// checkIsolated verifies that the paths CloudVault writes to are inside the
// temporary home and not the real one.
func checkIsolated() error {
	real := ""
	if u, err := user.Current(); err == nil {
		real = u.HomeDir
	}
	for _, p := range []string{getUserHome(), configFilePath(), getTailscaleStateDir()} {
		if !strings.HasPrefix(p, testHome+string(os.PathSeparator)) && p != testHome {
			return fmt.Errorf("%s is outside the test home %s", p, testHome)
		}
		if real != "" && (p == real || strings.HasPrefix(p, real+string(os.PathSeparator))) && !strings.HasPrefix(testHome, real) {
			return fmt.Errorf("%s is inside the real home %s", p, real)
		}
	}
	return nil
}

// TestHomeIsIsolated fails loudly if a test changed HOME back to the real one.
func TestHomeIsIsolated(t *testing.T) {
	if err := checkIsolated(); err != nil {
		t.Fatal(err)
	}
}
