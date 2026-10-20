package storage

import (
	"os"
	"path/filepath"

	"cloudvault/internal/storage/junk"
)

// StorageStats summarizes disk space, vault file counts, trash statistics, and the space uploads may still use.
type StorageStats struct {
	TotalBytes           int64  `json:"total_bytes"`
	VaultBytes           int64  `json:"vault_bytes"`
	DiskTotalBytes       uint64 `json:"disk_total_bytes"`
	DiskFreeBytes        uint64 `json:"disk_free_bytes"`
	DiskUsedBytes        uint64 `json:"disk_used_bytes"`
	DiskReserveBytes     int64  `json:"disk_reserve_bytes"`
	UploadAvailableBytes int64  `json:"upload_available_bytes"` // room left: see Room
	StorageMode          string `json:"storage_mode"`           // "max" or "limit"
	StorageLimitBytes    int64  `json:"storage_limit_bytes"`    // 0 in "max" mode
	StorageUsedBytes     int64  `json:"storage_used_bytes"`     // files + trash (+ uploads arriving)
	FileCount            int    `json:"file_count"`
	DirCount             int    `json:"dir_count"`
	TrashCount           int    `json:"trash_count"`
	TrashBytes           int64  `json:"trash_bytes"`
}

// VaultTotals walks the active storage folder (excluding .trash, .cache, OS junk, and temporary uploads)
// and computes the total bytes, file count, and directory count.
func (s *Storage) VaultTotals() (totalBytes int64, fileCount, dirCount int) {
	cleanRoot := filepath.Clean(s.rootDir)
	_ = filepath.Walk(s.rootDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if filepath.Clean(path) == cleanRoot {
			return nil
		}
		if info.IsDir() && (info.Name() == ".trash" || info.Name() == ".cache") {
			return filepath.SkipDir
		}
		if junk.IsOSJunk(info.Name()) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.IsDir() && isTempName(info.Name()) {
			return nil
		}

		if info.IsDir() {
			dirCount++
		} else {
			fileCount++
			totalBytes += info.Size()
		}
		return nil
	})
	return totalBytes, fileCount, dirCount
}

// Stats returns comprehensive storage capacity and usage numbers.
func (s *Storage) Stats() (StorageStats, error) {
	totalBytes, fileCount, dirCount := s.VaultTotals()

	trashedItems, _ := s.ListTrash()
	var trashBytes int64
	for _, item := range trashedItems {
		trashBytes += item.SizeBytes
	}

	var diskTotal, diskFree, diskUsed uint64
	if total, avail, err := DiskUsage(s.rootDir); err == nil {
		diskTotal = total
		diskFree = avail
		if diskTotal > diskFree {
			diskUsed = diskTotal - diskFree
		}
	}

	available, _ := s.Room()
	used, ok := s.UsedBytes()
	if !ok {
		// The running total is not ready yet; this walk is the best figure,
		// and the room shown must not promise more than the limit allows.
		used = totalBytes + trashBytes
		if limit := s.limitBytes(); limit > 0 {
			available = min(available, max(limit-used, 0))
		}
	}
	mode := "max"
	if s.limitBytes() > 0 {
		mode = "limit"
	}

	return StorageStats{
		TotalBytes:           totalBytes,
		VaultBytes:           totalBytes,
		DiskTotalBytes:       diskTotal,
		DiskFreeBytes:        diskFree,
		DiskUsedBytes:        diskUsed,
		DiskReserveBytes:     s.ReserveBytes(),
		UploadAvailableBytes: available,
		StorageMode:          mode,
		StorageLimitBytes:    s.limitBytes(),
		StorageUsedBytes:     used,
		FileCount:            fileCount,
		DirCount:             dirCount,
		TrashCount:           len(trashedItems),
		TrashBytes:           trashBytes,
	}, nil
}
