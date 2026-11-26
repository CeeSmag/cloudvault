package auth

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain isolates auth tests from the user's real HOME/XDG directories.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "cloudvault-auth-test-home-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "TestMain:", err)
		os.Exit(1)
	}
	_ = os.MkdirAll(filepath.Join(dir, "tmp"), 0o700)
	for k, v := range map[string]string{
		"HOME":            dir,
		"XDG_CONFIG_HOME": filepath.Join(dir, ".config"),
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
	if p := SessionKeyPath(); !strings.HasPrefix(p, dir+string(os.PathSeparator)) {
		fmt.Fprintf(os.Stderr, "TestMain: %s is outside temp home %s\n", p, dir)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir) // best-effort cleanup of temp test home
	os.Exit(code)
}

func TestRotateSecretUsesInitKeyPath(t *testing.T) {
	custom := filepath.Join(t.TempDir(), "custom-session.key")
	m := NewManager()
	if err := m.Init(custom); err != nil {
		t.Fatalf("Init: %v", err)
	}
	orig, err := os.ReadFile(custom)
	if err != nil {
		t.Fatal(err)
	}
	// RotateSecret with no args must rotate `custom`, not default SessionKeyPath().
	if err := m.RotateSecret(); err != nil {
		t.Fatalf("RotateSecret: %v", err)
	}
	rotated, err := os.ReadFile(custom)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(orig, rotated) {
		t.Fatal("RotateSecret did not rotate the key path passed to Init")
	}
	if _, err := os.Stat(SessionKeyPath()); !os.IsNotExist(err) {
		t.Fatalf("RotateSecret unexpectedly wrote default SessionKeyPath %s", SessionKeyPath())
	}
}
