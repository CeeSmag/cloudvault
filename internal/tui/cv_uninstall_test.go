package tui

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsSafeToDeleteStorage(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "/home/user"
	}

	// Unsafe paths
	unsafeCases := []struct {
		name string
		path string
	}{
		{"empty string", ""},
		{"whitespace only", "   "},
		{"root filesystem", "/"},
		{"current directory dot", "."},
		{"user home literal", home},
		{"tilde as user home", "~"},
	}

	for _, tc := range unsafeCases {
		t.Run(tc.name, func(t *testing.T) {
			_, safe := isSafeToDeleteStorage(tc.path, home)
			if safe {
				t.Errorf("path %q was marked safe to delete, expected false", tc.path)
			}
		})
	}

	// Safe paths inside temp directory
	tmp := t.TempDir()
	safeStorage := filepath.Join(tmp, "cloudvault_storage_pool")
	if err := os.MkdirAll(safeStorage, 0755); err != nil {
		t.Fatalf("failed to create safe test dir: %v", err)
	}

	resolved, safe := isSafeToDeleteStorage(safeStorage, home)
	if !safe {
		t.Errorf("temp path %q was marked unsafe to delete", safeStorage)
	}
	if resolved != safeStorage {
		t.Errorf("resolved path = %q, want %q", resolved, safeStorage)
	}
}
