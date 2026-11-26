package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestXDGConfigDirAndStateDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")

	if got, want := ConfigDir(), filepath.Join(home, ".config"); got != want {
		t.Fatalf("ConfigDir default = %q, want %q", got, want)
	}
	if got, want := StateDir(), filepath.Join(home, ".local", "state", "cloudvault"); got != want {
		t.Fatalf("StateDir default = %q, want %q", got, want)
	}
	if got, want := ConfigFilePath(), filepath.Join(home, ".config", "couldvault-config.json"); got != want {
		t.Fatalf("ConfigFilePath default = %q, want %q", got, want)
	}

	// Relative XDG_* values must be ignored per XDG Base Directory Specification.
	t.Setenv("XDG_CONFIG_HOME", "relative/config")
	t.Setenv("XDG_STATE_HOME", "relative/state")
	if got, want := ConfigDir(), filepath.Join(home, ".config"); got != want {
		t.Fatalf("ConfigDir relative = %q, want %q", got, want)
	}
	if got, want := StateDir(), filepath.Join(home, ".local", "state", "cloudvault"); got != want {
		t.Fatalf("StateDir relative = %q, want %q", got, want)
	}

	// Absolute XDG_* values must be honored.
	customCfg := filepath.Join(home, "custom-cfg")
	customState := filepath.Join(home, "custom-state")
	t.Setenv("XDG_CONFIG_HOME", customCfg)
	t.Setenv("XDG_STATE_HOME", customState)
	if got := ConfigDir(); got != customCfg {
		t.Fatalf("ConfigDir custom = %q, want %q", got, customCfg)
	}
	if got, want := StateDir(), filepath.Join(customState, "cloudvault"); got != want {
		t.Fatalf("StateDir custom = %q, want %q", got, want)
	}
	if got, want := ConfigFilePath(), filepath.Join(customCfg, "couldvault-config.json"); got != want {
		t.Fatalf("ConfigFilePath custom = %q, want %q", got, want)
	}
}

func TestWriteFileAtomicCreatesPermissionsAndReplaces(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "nested", "secret.dat")

	if err := WriteFileAtomic(target, []byte("first"), 0o600); err != nil {
		t.Fatalf("first write: %v", err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 0600", info.Mode().Perm())
	}
	if err := WriteFileAtomic(target, []byte("second"), 0o600); err != nil {
		t.Fatalf("second write: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "second" {
		t.Fatalf("content = %q, want second", string(got))
	}
	// Ensure no leftover temp files remain in the directory.
	entries, err := os.ReadDir(filepath.Dir(target))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 file in dir, got %d", len(entries))
	}

	// Rename failure (target is an existing directory) returns error and cleans up temp file.
	dirTarget := filepath.Join(dir, "existing-dir")
	if err := os.MkdirAll(dirTarget, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(dirTarget, []byte("fail"), 0o600); err == nil {
		t.Fatal("expected WriteFileAtomic to fail when target is a directory")
	}
	leftovers, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range leftovers {
		if filepath.Ext(e.Name()) == ".tmp" || len(e.Name()) > 0 && e.Name()[0] == '.' {
			t.Fatalf("leftover temp file after failed rename: %s", e.Name())
		}
	}
}
