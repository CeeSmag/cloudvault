package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain isolates config tests from the user's real HOME/XDG directories.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "cloudvault-config-test-home-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "TestMain:", err)
		os.Exit(1)
	}
	_ = os.MkdirAll(filepath.Join(dir, "tmp"), 0o700)
	for k, v := range map[string]string{
		"HOME":            dir,
		"XDG_CONFIG_HOME": "",
		"XDG_STATE_HOME":  "",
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
	if p := ConfigFilePath(); !strings.HasPrefix(p, dir+string(os.PathSeparator)) {
		fmt.Fprintf(os.Stderr, "TestMain: %s is outside temp home %s\n", p, dir)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir) // best-effort cleanup of temp test home
	os.Exit(code)
}
