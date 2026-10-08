package main

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

// testHome is the temporary home every test runs in.
var testHome string

// TestMain points HOME and the XDG folders at a temporary directory before
// any test runs, so no test can read or change the real ~/.config (the
// CloudVault config, app passwords or the Tailscale login).
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "cloudvault-test-home-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "TestMain: cannot create a temporary home:", err)
		os.Exit(1)
	}
	testHome = dir
	for k, v := range map[string]string{
		"HOME":            dir,
		"XDG_CONFIG_HOME": filepath.Join(dir, ".config"),
		"XDG_DATA_HOME":   filepath.Join(dir, ".local", "share"),
		"XDG_CACHE_HOME":  filepath.Join(dir, ".cache"),
		"XDG_STATE_HOME":  filepath.Join(dir, ".local", "state"),
		"SUDO_USER":       "",
	} {
		if err := os.Setenv(k, v); err != nil {
			fmt.Fprintln(os.Stderr, "TestMain:", err)
			os.Exit(1)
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
