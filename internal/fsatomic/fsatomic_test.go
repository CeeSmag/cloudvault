package fsatomic_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/fsatomic"
)

func TestWriteFileAtomicAndMkdir(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "state.json")

	if err := fsatomic.WriteFileAtomic(target, []byte("v1"), 0o600); err != nil {
		t.Fatalf("WriteFileAtomic v1: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "v1" {
		t.Fatalf("read v1 = %q, %v", got, err)
	}
	fi, err := os.Stat(target)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, %v; want 0600", fi.Mode().Perm(), err)
	}

	// Replace atomically and verify no leftover temp files.
	if err := fsatomic.WriteFileAtomic(target, []byte("v2"), 0o644); err != nil {
		t.Fatalf("WriteFileAtomic v2: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), fsatomic.TempPrefix) {
			t.Fatalf("leftover temp file %q", e.Name())
		}
	}

	// Missing directory fails WriteFileAtomic, succeeds with WriteFileAtomicMkdir.
	nested := filepath.Join(dir, "sub", "deep", "cfg.json")
	if err := fsatomic.WriteFileAtomic(nested, []byte("nope"), 0o600); err == nil {
		t.Fatal("expected error for missing parent dir")
	}
	if err := fsatomic.WriteFileAtomicMkdir(nested, []byte("ok"), 0o600, 0o700); err != nil {
		t.Fatalf("WriteFileAtomicMkdir: %v", err)
	}
	if err := fsatomic.SyncFile(nested); err != nil {
		t.Fatalf("SyncFile: %v", err)
	}
}
