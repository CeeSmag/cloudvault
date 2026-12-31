package main

import (
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/config"
)

var testHome string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "cloudvault-test-home-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "TestMain: cannot create a temporary home:", err)
		os.Exit(1)
	}
	testHome = dir
	_ = os.MkdirAll(filepath.Join(dir, "tmp"), 0700)
	_ = os.MkdirAll(filepath.Join(dir, "run"), 0700)
	for k, v := range map[string]string{
		"HOME":            dir,
		"XDG_CONFIG_HOME": filepath.Join(dir, ".config"),
		"XDG_DATA_HOME":   filepath.Join(dir, ".local", "share"),
		"XDG_CACHE_HOME":  filepath.Join(dir, ".cache"),
		"XDG_STATE_HOME":  filepath.Join(dir, ".local", "state"),
		"XDG_RUNTIME_DIR": filepath.Join(dir, "run"),
		"SUDO_USER":       "",
		"TMPDIR":          filepath.Join(dir, "tmp"),
		"DISPLAY":         "",
		"WAYLAND_DISPLAY": "",
	} {
		if err := os.Setenv(k, v); err != nil {
			fmt.Fprintln(os.Stderr, "TestMain:", err)
			os.Exit(1)
		}
	}

	listenServer = listenElsewhere
	if err := checkIsolated(); err != nil {
		fmt.Fprintln(os.Stderr, "TestMain: refusing to run tests:", err)
		os.Exit(1)
	}

	code := m.Run()

	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// listenElsewhere is listenServer in tests: the default port belongs to the
// service that may run on this computer.
func listenElsewhere(addr string, keepAlive time.Duration) (net.Listener, error) {
	_, port, _ := net.SplitHostPort(addr) // a wrong address fails below
	if _, live, _ := net.SplitHostPort(config.DefaultListenAddr); port == live {
		panic("a test would open the port of the real service: " + addr)
	}
	return listenTCPWithKeepAlive(addr, keepAlive)
}

func TestNoTestOpensTheDefaultPort(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("a test can start a server on the default port")
		}
	}()
	cfg := config.DefaultConfig()
	cfg.StorageDir, cfg.TrashDir = t.TempDir(), t.TempDir()
	runServer(cfg)
}

func checkIsolated() error {
	real := ""
	if u, err := user.Current(); err == nil {
		real = u.HomeDir
	}
	for _, p := range []string{config.ConfigFilePath(), config.StateDir(), config.ControlSocketPath()} {
		if !strings.HasPrefix(p, testHome+string(os.PathSeparator)) && p != testHome {
			return fmt.Errorf("%s is outside the test home %s", p, testHome)
		}
		if real != "" && (p == real || strings.HasPrefix(p, real+string(os.PathSeparator))) && !strings.HasPrefix(testHome, real) {
			return fmt.Errorf("%s is inside the real home %s", p, real)
		}
	}
	return nil
}

func TestHomeIsIsolated(t *testing.T) {
	if err := checkIsolated(); err != nil {
		t.Fatal(err)
	}
}
