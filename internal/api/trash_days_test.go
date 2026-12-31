package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/storage"
)

// The days deleted files are kept reach the storage when the config is
// reloaded, without a restart: nothing goes that should stay now.
func TestReloadConfigTellsTheStorageTheTrashDays(t *testing.T) {
	dir := t.TempDir()
	trash := filepath.Join(dir, "trash")
	st, err := storage.New(storage.Options{RootDir: filepath.Join(dir, "vault"), TrashDir: trash, TrashTTLDays: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := config.DefaultConfig()
	cfg.StorageDir, cfg.TrashTTLDays = filepath.Join(dir, "vault"), 1
	srv, err := NewServer(ServerOptions{Storage: st, AuthManager: auth.NewManager(), Config: cfg})
	if err != nil {
		t.Fatal(err)
	}

	deleted := time.Now().Add(-48 * time.Hour).Unix()
	item := storage.TrashItem{ID: "1700000000_525761f3_old.txt", Name: "old.txt", OriginalPath: "/old.txt", DeletedAt: deleted, ExpiresAt: deleted + 24*3600}
	meta, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{item.ID: []byte("data"), item.ID + ".meta.json": meta} {
		if err := os.WriteFile(filepath.Join(trash, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	fresh := *cfg
	fresh.TrashTTLDays = 365
	if needRestart := srv.ReloadConfig(&fresh); len(needRestart) != 0 {
		t.Fatalf("restart needed for %v", needRestart)
	}
	if n := st.PurgeExpiredTrash(); n != 0 {
		t.Fatal("a file deleted two days ago is gone for good, with 365 days set")
	}
}
