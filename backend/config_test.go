package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultStorageDir(t *testing.T) {
	home := t.TempDir()
	if got, want := defaultStorageDir(home), filepath.Join(home, "VaultStorage"); got != want {
		t.Fatalf("new install: got %q, want %q", got, want)
	}

	// A plain ~/cloudvault folder (e.g. a git clone) is not mistaken for storage.
	legacy := filepath.Join(home, "cloudvault")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, want := defaultStorageDir(home), filepath.Join(home, "VaultStorage"); got != want {
		t.Fatalf("plain cloudvault folder: got %q, want %q", got, want)
	}

	// Storage left by an older version (it has .trash) keeps being used.
	if err := os.MkdirAll(filepath.Join(legacy, ".trash"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := defaultStorageDir(home); got != legacy {
		t.Fatalf("legacy storage: got %q, want %q", got, legacy)
	}
}
