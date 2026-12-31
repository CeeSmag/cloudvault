package system

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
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

	// Within the cooldown window, Read returns the cached walk without re-walking.
	if err := os.WriteFile(filepath.Join(cfg.StorageDir, "b.bin"), make([]byte, 25), 0o644); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	prevAt := m.at
	m.mu.Unlock()
	if got := m.Read(cfg).VaultBytes; got != 10 {
		t.Fatalf("cached Read VaultBytes = %d, want 10", got)
	}
	m.mu.Lock()
	if !m.at.Equal(prevAt) {
		m.mu.Unlock()
		t.Fatal("Read started a new walk before vaultEvery elapsed")
	}
	m.mu.Unlock()

	// Invalidate forces the next Read to start a fresh walk and pick up b.bin.
	m.Invalidate()
	m.Read(cfg)
	deadline = time.Now().Add(5 * time.Second)
	for m.Read(cfg).VaultBytes != 35 {
		if time.Now().After(deadline) {
			t.Fatalf("invalidated walk did not observe 35 bytes (got %d)", m.Read(cfg).VaultBytes)
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Elapsed >= vaultEvery also starts a fresh walk without Invalidate.
	if err := os.WriteFile(filepath.Join(cfg.StorageDir, "c.bin"), make([]byte, 5), 0o644); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.at = time.Now().Add(-vaultEvery)
	m.mu.Unlock()
	m.Read(cfg)
	deadline = time.Now().Add(5 * time.Second)
	for m.Read(cfg).VaultBytes != 40 {
		if time.Now().After(deadline) {
			t.Fatalf("expired walk did not observe 40 bytes (got %d)", m.Read(cfg).VaultBytes)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// What the folder of before held is not what the new one holds, also not until it is measured
// and not when the walk of the old one ends late.
func TestAnotherFolderIsMeasuredAtOnce(t *testing.T) {
	old, now, m := vaultConfig(t, map[string]int{"a.bin": 10}), vaultConfig(t, map[string]int{"b.bin": 7}), &VaultMeter{}
	m.Read(old)
	m.walk(old)
	if v := m.Read(now); v.Ready {
		t.Errorf("%+v is said of a folder that nobody has measured", v)
	}
	m.walk(old)
	for end := time.Now().Add(5 * time.Second); ; runtime.Gosched() {
		if v := m.Read(now); v.Ready && v.VaultBytes == 7 {
			return
		} else if v.Ready || time.Now().After(end) {
			t.Fatalf("the new folder holds %+v", v)
		}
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
	const pb = 1024 * 1024 * 1024 * 1024 * 1024
	for n, want := range map[int64]string{
		-5:            "0 B",
		0:             "0 B",
		999:           "999 B",
		1023:          "1023 B",
		1024:          "1.0 KB",
		1_300_000_000: "1.2 GB",
		pb:            "1.0 PB",
		2048 * pb:     "2048.0 PB",
	} {
		if got := formatBytes(n); got != want {
			t.Errorf("formatBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

// Measuring is looking: it makes neither the folder nor its trash.
func TestMeasuringMakesNothing(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "vault")
	cfg := config.Config{StorageDir: folder, TrashDir: filepath.Join(folder, ".trash")}
	for range 2 { // without the folder, and then without its trash
		if v, err := measureVault(cfg); err == nil || v.Ready || fileExists(cfg.TrashDir) {
			t.Errorf("%+v %v, made the trash: %v", v, err, fileExists(cfg.TrashDir))
		}
		_ = os.Mkdir(folder, 0o755)
	}
	if err := os.Mkdir(cfg.TrashDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if v, err := measureVault(cfg); err != nil || !v.Ready {
		t.Errorf("both are there: %+v %v", v, err)
	}
}

// A server that refuses the saved password still uses the one before.
func TestAnOldPasswordWaitsForARestart(t *testing.T) {
	cfg := savedConfig(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer srv.Close()
	cfg.ListenAddr = strings.TrimPrefix(srv.URL, "http://")
	prev := serviceStatus
	t.Cleanup(func() { serviceStatus = prev })
	serviceStatus = func() ServiceStatus { return ServiceStatus{Active: true} }
	if st := ReadServiceState(t.Context(), cfg); !st.Online || st.Pending != (Pending{Password: true}) {
		t.Errorf("online %v, waiting %+v", st.Online, st.Pending)
	}
}
