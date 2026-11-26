package storage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestPurgeExpiredTrashLogsSingleSummaryNotPerItem(t *testing.T) {
	root := t.TempDir()
	trash := filepath.Join(root, ".trash")
	var infoCalls, debugCalls atomic.Int32

	st, err := New(Options{
		RootDir:      root,
		TrashDir:     trash,
		TrashTTLDays: 1,
		LogInfo:      func(string, ...any) { infoCalls.Add(1) },
		LogDebug:     func(string, ...any) { debugCalls.Add(1) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	// Empty sweep emits 1 debug summary and 0 info logs.
	if purged := st.PurgeExpiredTrash(); purged != 0 {
		t.Fatalf("purged = %d, want 0", purged)
	}
	if infoCalls.Load() != 0 || debugCalls.Load() != 1 {
		t.Fatalf("empty sweep logs: info=%d debug=%d, want 0, 1", infoCalls.Load(), debugCalls.Load())
	}

	// Create 5 expired trash items and ensure PurgeExpiredTrash logs ONE summary line, not 5.
	expired := time.Now().Add(-48 * time.Hour).Unix()
	for i := range 5 {
		id := generateTrashID("old.txt")
		if err := os.WriteFile(filepath.Join(trash, id), []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
		meta, _ := json.Marshal(TrashItem{
			ID:           id,
			Name:         "old.txt",
			OriginalPath: "/old.txt",
			DeletedAt:    expired,
			ExpiresAt:    expired + int64(i),
		})
		if err := os.WriteFile(filepath.Join(trash, id+".meta.json"), meta, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if purged := st.PurgeExpiredTrash(); purged != 5 {
		t.Fatalf("purged = %d, want 5", purged)
	}
	if infoCalls.Load() != 1 {
		t.Fatalf("PurgeExpiredTrash logged %d info calls for 5 items, want 1 summary call", infoCalls.Load())
	}
}
