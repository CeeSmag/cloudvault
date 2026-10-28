package tui

import (
	"os"
	"path/filepath"
	"testing"
)

// freshConfigDir gives a test an empty ~/.config inside the test home.
func freshConfigDir(t *testing.T) {
	t.Helper()
	if err := checkIsolated(); err != nil {
		t.Fatal(err)
	}
	cfgDir := filepath.Join(testHome, ".config")
	_ = os.RemoveAll(cfgDir)
	if err := os.MkdirAll(cfgDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(cfgDir) })
}
