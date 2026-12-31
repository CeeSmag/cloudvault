package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/config"
)

// TestMain isolates dashboard/store tests from the user's real HOME/XDG dirs.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "cloudvault-store-test-home-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "TestMain:", err)
		os.Exit(1)
	}
	_ = os.MkdirAll(filepath.Join(dir, "tmp"), 0o700)
	for k, v := range map[string]string{
		"HOME":            dir,
		"XDG_CONFIG_HOME": filepath.Join(dir, ".config"),
		"XDG_STATE_HOME":  filepath.Join(dir, ".local", "state"),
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
	if p := config.ConfigFilePath(); !strings.HasPrefix(p, dir+string(os.PathSeparator)) {
		fmt.Fprintf(os.Stderr, "TestMain: %s is outside temp home %s\n", p, dir)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir) // best-effort cleanup of temp test home
	os.Exit(code)
}
