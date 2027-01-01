package system

// How much room the vault's files and the trash take. Both need a walk of the
// storage folder, which is too slow for every refresh, so a VaultMeter walks in
// the background at most every half minute (or right after the trash was
// emptied) and hands out the last result in between.

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/storage"
)

// Vault is what the last walk of the storage folder found.
type Vault struct {
	Ready      bool  // a walk has finished at least once
	VaultBytes int64 // stored files, without the trash and the cache
	FileCount  int
	DirCount   int
	TrashBytes int64
	TrashCount int
}

// UsedBytes is what the storage folder holds (files and trash), or -1 before
// the first walk finished.
func (v Vault) UsedBytes() int64 {
	if !v.Ready {
		return -1
	}
	return v.VaultBytes + v.TrashBytes
}

// vaultEvery is how often the vault is walked again.
const vaultEvery = 30 * time.Second

// VaultMeter measures the vault in the background. Its zero value is ready to
// use, and it is safe for concurrent use.
type VaultMeter struct {
	mu      sync.Mutex
	dir     string // the storage folder that is measured
	last    Vault
	at      time.Time // when the last walk started
	walking bool
	stale   bool // invalidated: walk again at the next Read
}

// Read returns the last measurement, and starts a walk in the background when
// none ran in the last half minute (or Invalidate was called). The walk is
// owned by the meter and ends by itself.
func (m *VaultMeter) Read(cfg config.Config) Vault {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dir != cfg.StorageDir { // of another folder nothing is known
		m.dir, m.last, m.stale = cfg.StorageDir, Vault{}, true
	}
	if !m.walking && (m.stale || m.at.IsZero() || time.Since(m.at) >= vaultEvery) {
		m.walking, m.stale, m.at = true, false, time.Now()
		go m.walk(cfg)
	}
	return m.last
}

// Invalidate makes the next Read walk the vault again.
func (m *VaultMeter) Invalidate() {
	m.mu.Lock()
	m.stale = true
	m.mu.Unlock()
}

func (m *VaultMeter) walk(cfg config.Config) {
	v, err := measureVault(cfg)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.walking = false
	if err == nil && m.dir == cfg.StorageDir {
		m.last = v
	}
}

// ServedFolders is the note of the folders the server has served. Of the folders in
// the saved settings only the standard one is made by the server itself.
func ServedFolders(saved config.Config) storage.Served {
	served := storage.Served{Path: config.ServedFoldersPath()}
	if dir := config.ResolveStorageDir(saved.StorageDir); dir != config.DefaultStorageDir(config.GetUserHome()) {
		served.Chosen = dir
	}
	return served
}

// CheckStorageFolder returns what to tell the user when the folder with the files is
// gone, and nil when it is not. The dashboard, the server and the command line all say it.
func CheckStorageFolder(cfg config.Config) error {
	return ServedFolders(cfg).Check(config.ResolveStorageDir(cfg.StorageDir), config.ResolveStorageDir(cfg.TrashDir))
}

// CheckFolder refuses a folder for the files or the trash among CloudVault's own, or around
// them: who logs in would get at the settings, and an uninstall works there.
func CheckFolder(value string) error {
	if value == "" { // none was chosen
		return nil
	}
	dir := strings.TrimSuffix(resolveCanonicalPath(config.ResolveStorageDir(value)), "/") + "/"
	for _, own := range []string{config.ConfigDir(), config.DataDir(), config.StateDir(), filepath.Dir(InstalledBinaryPath())} {
		if real := resolveCanonicalPath(own) + "/"; strings.HasPrefix(dir, real) || strings.HasPrefix(real, dir) {
			return fmt.Errorf("%s is reserved for the configuration and data of CloudVault, so neither it nor a parent directory can store files. Select another directory", own)
		}
	}
	return nil
}

// UseStorageFolder makes a chosen folder and its trash, and saves both with update.
func UseStorageFolder(value string, update func(func(*config.Config)) error) (dir string, err error) {
	if err := CheckFolder(value); err != nil {
		return "", err
	}
	dir = config.ResolveStorageDir(value)
	trash := filepath.Join(dir, ".trash")
	if err := os.MkdirAll(trash, 0o755); err != nil {
		return "", fmt.Errorf("cannot use %s as the storage directory (%w). Select another directory", dir, err)
	}
	if err := update(func(c *config.Config) { c.StorageDir, c.TrashDir = dir, trash }); err != nil {
		return "", fmt.Errorf("could not save the settings: %w", err)
	}
	// The user has seen this folder: it is the right one from now on, whatever is in it.
	if err := (storage.Served{Path: config.ServedFoldersPath()}).Remember(dir); err != nil {
		return "", fmt.Errorf("the storage directory is saved, but the server may reject it: %w", err)
	}
	return dir, nil
}

// LeftInTrash says which deleted files CloudVault no longer looks after when it uses
// another trash folder: it neither shows nor removes them.
func LeftInTrash(old, trash string) string {
	old = config.ResolveStorageDir(old)
	items, _ := filepath.Glob(filepath.Join(old, "*.meta.json")) // unreadable: nothing is known of it
	if len(items) == 0 || old == config.ResolveStorageDir(trash) {
		return ""
	}
	return fmt.Sprintf(" %d deleted file(s) remain in the previous trash directory and are no longer listed or purged: %s.", len(items), old)
}

// openStorage opens the storage folder the way the server does.
func openStorage(cfg config.Config) (*storage.Storage, error) {
	trashDir := strings.TrimSpace(cfg.TrashDir)
	if trashDir != "" {
		trashDir = config.ResolveStorageDir(trashDir)
	}
	return storage.New(storage.Options{
		RootDir:      config.ResolveStorageDir(cfg.StorageDir),
		TrashDir:     trashDir,
		TrashTTLDays: cfg.TrashTTLDays,
		IgnoreOSJunk: cfg.IgnoreOSJunk,
		Served:       ServedFolders(cfg),
	})
}

// measureVault walks the storage folder and the trash.
func measureVault(cfg config.Config) (Vault, error) {
	for _, dir := range []string{cfg.StorageDir, cmp.Or(cfg.TrashDir, cfg.StorageDir)} {
		if _, err := os.Stat(config.ResolveStorageDir(dir)); err != nil {
			return Vault{}, fmt.Errorf("measuring makes no folder: %w", err) // and opening it would
		}
	}
	st, err := openStorage(cfg)
	if err != nil {
		return Vault{}, err
	}
	defer st.Close()
	bytes, files, dirs := st.VaultTotals()
	items, err := st.ListTrash()
	if err != nil {
		return Vault{}, fmt.Errorf("listing the trash: %w", err)
	}
	v := Vault{Ready: true, VaultBytes: bytes, FileCount: files, DirCount: dirs, TrashCount: len(items)}
	for _, it := range items {
		v.TrashBytes += it.SizeBytes
	}
	return v, nil
}

// emptyTrashFiles removes everything in the trash straight from disk, for
// when the service is not running to do it.
func emptyTrashFiles(cfg config.Config) error {
	st, err := openStorage(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.EmptyTrash(); err != nil {
		return fmt.Errorf("emptying the trash: %w", err)
	}
	return nil
}

// formatBytes writes a size the way the dashboard does: "412.3 GB", "0 B",
// counting in 1024s.
func formatBytes(n int64) string {
	n = max(n, 0)
	v := float64(n)
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}
