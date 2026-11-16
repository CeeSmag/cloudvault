package system

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/config"
)

// vaultConfig is a config whose storage folder is a fresh temp dir, with
// files of the given sizes; the ones named in trashed are moved to the trash.
func vaultConfig(t *testing.T, files map[string]int, trashed ...string) config.Config {
	t.Helper()
	root := t.TempDir()
	cfg := *config.DefaultConfig()
	cfg.StorageDir, cfg.TrashDir = root, filepath.Join(root, ".trash")
	cfg.ListenAddr = "127.0.0.1:1" // nothing listens: the trash is emptied directly
	st, err := openStorage(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for name, size := range files {
		if err := os.WriteFile(filepath.Join(root, name), make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range trashed {
		if _, err := st.MoveToTrash(t.Context(), name, ""); err != nil {
			t.Fatal(err)
		}
	}
	return cfg
}

func TestMeasureVaultCountsFilesAndTrashSeparately(t *testing.T) {
	cfg := vaultConfig(t, map[string]int{"keep.bin": 1000, "gone.bin": 300, "also.bin": 200}, "gone.bin", "also.bin")
	v, err := measureVault(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Ready || v.VaultBytes != 1000 || v.TrashBytes != 500 || v.TrashCount != 2 || v.UsedBytes() != 1500 {
		t.Fatalf("measured %+v, want 1000 B of files and 2 items (500 B) in the trash", v)
	}
	if (Vault{}).UsedBytes() != -1 {
		t.Fatal("an unmeasured vault has no size yet")
	}
}

func TestVaultMeterWalksInTheBackground(t *testing.T) {
	cfg := vaultConfig(t, map[string]int{"a.bin": 10})
	var m VaultMeter
	if first := m.Read(cfg); first.Ready {
		t.Fatal("the first read starts a walk and has no result yet")
	}
	deadline := time.Now().Add(5 * time.Second)
	for !m.Read(cfg).Ready {
		if time.Now().After(deadline) {
			t.Fatal("the walk never finished")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := m.Read(cfg).VaultBytes; got != 10 {
		t.Fatalf("VaultBytes = %d, want 10", got)
	}
}

func TestEmptyTrashWithoutAServiceDeletesOnlyTheTrash(t *testing.T) {
	cfg := vaultConfig(t, map[string]int{"keep.bin": 4, "gone.bin": 4}, "gone.bin")
	if err := config.SaveConfig(&cfg); err != nil {
		t.Fatal(err)
	}
	s := Settings{Vault: &VaultMeter{}}
	msg, err := s.EmptyTrash(t.Context())
	if err != nil || !strings.Contains(msg, "1 items") {
		t.Fatalf("EmptyTrash: %q %v", msg, err)
	}
	if v, _ := measureVault(cfg); v.TrashCount != 0 {
		t.Errorf("%d items are still in the trash", v.TrashCount)
	}
	if _, err := os.Stat(filepath.Join(cfg.StorageDir, "keep.bin")); err != nil {
		t.Errorf("a file outside the trash was removed: %v", err)
	}
	if msg, err := s.EmptyTrash(t.Context()); err != nil || !strings.Contains(msg, "already empty") {
		t.Errorf("a second run: %q %v", msg, err)
	}
}

func TestOpenStorageTrashFolder(t *testing.T) {
	root := t.TempDir()
	cfg := *config.DefaultConfig()
	cfg.StorageDir = root
	for trash, want := range map[string]string{"": filepath.Join(root, ".trash"), filepath.Join(root, "custom"): filepath.Join(root, "custom")} {
		cfg.TrashDir = trash
		st, err := openStorage(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if st.TrashDir() != want {
			t.Errorf("TrashDir %q: got %q, want %q", trash, st.TrashDir(), want)
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFormatBytes(t *testing.T) {
	t.Parallel()
	for n, want := range map[int64]string{-5: "0 B", 0: "0 B", 999: "999 B", 1024: "1.0 KB", 1_300_000_000: "1.2 GB"} {
		if got := formatBytes(n); got != want {
			t.Errorf("formatBytes(%d) = %q, want %q", n, got, want)
		}
	}
}
