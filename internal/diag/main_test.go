package diag

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// errJournalBlocked is what the stubbed journal reader returns.
var errJournalBlocked = errors.New("journal blocked in tests")

// TestMain points HOME, the XDG folders and TMPDIR at a temporary directory
// and clears the display variables, so no test can read or change the real
// config, session key or desktop.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "cloudvault-diag-test-home-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "TestMain:", err)
		os.Exit(1)
	}
	for k, v := range map[string]string{
		"HOME":            dir,
		"XDG_CONFIG_HOME": filepath.Join(dir, ".config"),
		"XDG_DATA_HOME":   filepath.Join(dir, ".local", "share"),
		"XDG_CACHE_HOME":  filepath.Join(dir, ".cache"),
		"XDG_STATE_HOME":  filepath.Join(dir, ".local", "state"),
		"TMPDIR":          dir,
		"SUDO_USER":       "",
		"DISPLAY":         "",
		"WAYLAND_DISPLAY": "",
	} {
		if err := os.Setenv(k, v); err != nil {
			fmt.Fprintln(os.Stderr, "TestMain:", err)
			os.Exit(1)
		}
	}
	// The real journal is never read.
	readJournal = func(_ context.Context, _ int) ([]byte, error) { return nil, errJournalBlocked }
	code := m.Run()
	_ = os.RemoveAll(dir) // best effort: a leftover temp dir is harmless
	os.Exit(code)
}
