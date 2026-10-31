package tui

// How much room the vault's files and the trash take. Both need a walk of the
// storage folder, which is too slow for the one-second probe, so they have a
// collector of their own that runs every half minute and right after the
// trash is emptied.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"cloudvault/internal/storage"
)

// vaultUsage is what the last walk of the storage folder found.
type vaultUsage struct {
	Ready      bool  // a walk has finished at least once
	VaultBytes int64 // stored files, without the trash and the cache
	FileCount  int   // stored files count, without the trash and the cache
	DirCount   int   // stored folders count, without the trash and the cache
	TrashBytes int64
	TrashCount int
}

// storageFor opens the storage folder the way the server does.
func storageFor(cfg *Config) (*storage.Storage, error) {
	trashDir := strings.TrimSpace(cfg.TrashDir)
	if trashDir != "" {
		trashDir = resolveStorageDir(trashDir)
	}
	st, err := storage.New(storage.Options{
		RootDir:      resolveStorageDir(cfg.StorageDir),
		TrashDir:     trashDir,
		TrashTTLDays: cfg.TrashTTLDays,
		IgnoreOSJunk: cfg.IgnoreOSJunk,
	})
	if err != nil {
		return nil, fmt.Errorf("opening the storage folder: %w", err)
	}
	return st, nil
}

// measureVault walks the storage folder and the trash.
func measureVault(cfg *Config) (vaultUsage, error) {
	st, err := storageFor(cfg)
	if err != nil {
		return vaultUsage{}, err
	}
	vault, files, dirs := st.VaultTotals()
	items, err := st.ListTrash()
	if err != nil {
		return vaultUsage{}, fmt.Errorf("listing the trash: %w", err)
	}
	u := vaultUsage{
		Ready:      true,
		VaultBytes: vault,
		FileCount:  files,
		DirCount:   dirs,
		TrashCount: len(items),
	}
	for _, it := range items {
		u.TrashBytes += it.SizeBytes
	}
	return u, nil
}

// emptyTrashFiles removes everything in the trash straight from disk, for
// when the service is not running to do it.
func emptyTrashFiles(cfg *Config) error {
	st, err := storageFor(cfg)
	if err != nil {
		return err
	}
	if err := st.EmptyTrash(); err != nil {
		return fmt.Errorf("emptying the trash: %w", err)
	}
	return nil
}

// btBytes formats a size for a status row: "412.3 GB", "0 B". It counts in
// 1024s, like the GB figures of the Disk row above it.
func btBytes(n int64) string {
	if n < 0 {
		n = 0
	}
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

// appliedSettings are the settings the running server uses: it reads them
// when it starts, so they lag behind a save until the next restart.
type appliedSettings struct {
	Known             bool // the server answered
	StorageLimitMB    int64
	DiskReserveMB     int64
	IgnoreOSJunk      bool
	WebappEnabled     bool
	HardwareAccel     string
	UploadWorkers     int
	UploadWorkersMode string
}

// fetchApplied asks the running server (a local-only endpoint). A server that
// is down, too old to know the endpoint or that refuses the password (it was
// just changed) leaves Known false, and nothing is claimed.
func fetchApplied(cfg *Config) appliedSettings {
	data, status, err := callService(cfg, http.MethodGet, "/api/system/settings", nil, 5*time.Second)
	if err != nil || status != http.StatusOK {
		return appliedSettings{}
	}
	var out struct {
		StorageLimitMB    int64  `json:"storage_limit_mb"`
		DiskReserveMB     int64  `json:"disk_reserve_mb"`
		IgnoreOSJunk      bool   `json:"ignore_os_junk"`
		WebappEnabled     bool   `json:"webapp_enabled"`
		HardwareAccel     string `json:"hardware_accel"`
		UploadWorkers     int    `json:"upload_workers"`
		UploadWorkersMode string `json:"upload_workers_mode"`
	}
	if json.Unmarshal(data, &out) != nil {
		return appliedSettings{}
	}
	return appliedSettings{Known: true, StorageLimitMB: out.StorageLimitMB, DiskReserveMB: out.DiskReserveMB,
		IgnoreOSJunk: out.IgnoreOSJunk, WebappEnabled: out.WebappEnabled, HardwareAccel: out.HardwareAccel,
		UploadWorkers: out.UploadWorkers, UploadWorkersMode: out.UploadWorkersMode}
}

// storageUsed is what the storage folder holds (files and trash), -1 while
// the first walk is still running.
func (m *btModel) storageUsed() int64 {
	if !m.snap.Vault.Ready {
		return -1
	}
	return m.snap.Vault.VaultBytes + m.snap.Vault.TrashBytes
}

// storageRoom is how much more CloudVault may store: the free disk space
// above the reserve, or less when the storage limit is closer.
func (m *btModel) storageRoom() int64 {
	room := m.snap.Storage.FreeBytes - m.cfg.DiskReserveMB<<20
	if m.cfg.StorageLimitMB > 0 {
		if used := m.storageUsed(); used >= 0 {
			room = min(room, m.cfg.StorageLimitMB<<20-used)
		}
	}
	return max(room, 0)
}
