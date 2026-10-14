package storage

import (
	"os"
	"path/filepath"
	"strings"

	"cloudvault/internal/storage/junk"
)

// StorageStats summarizes disk space, vault file counts, trash statistics, and upload limits.
type StorageStats struct {
	TotalBytes           int64  `json:"total_bytes"`
	VaultBytes           int64  `json:"vault_bytes"`
	DiskTotalBytes       uint64 `json:"disk_total_bytes"`
	DiskFreeBytes        uint64 `json:"disk_free_bytes"`
	DiskUsedBytes        uint64 `json:"disk_used_bytes"`
	DiskReserveBytes     int64  `json:"disk_reserve_bytes"`
	UploadAvailableBytes int64  `json:"upload_available_bytes"`
	MaxUploadBytes       int64  `json:"max_upload_bytes"`
	FileCount            int    `json:"file_count"`
	DirCount             int    `json:"dir_count"`
	TrashCount           int    `json:"trash_count"`
	TrashBytes           int64  `json:"trash_bytes"`
	MaxUploadMB          int64  `json:"max_upload_mb"`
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
		if !info.IsDir() && strings.HasPrefix(info.Name(), UploadTempPrefix) {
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

	effectiveLimit, available := s.UploadLimit()
	if available < 0 {
		available = 0
	}
	if effectiveLimit < 0 {
		effectiveLimit = 0
	}

	return StorageStats{
		TotalBytes:           totalBytes,
		VaultBytes:           totalBytes,
		DiskTotalBytes:       diskTotal,
		DiskFreeBytes:        diskFree,
		DiskUsedBytes:        diskUsed,
		DiskReserveBytes:     s.ReserveBytes(),
		UploadAvailableBytes: available,
		MaxUploadBytes:       effectiveLimit,
		FileCount:            fileCount,
		DirCount:             dirCount,
		TrashCount:           len(trashedItems),
		TrashBytes:           trashBytes,
		MaxUploadMB:          s.maxUploadMB,
	}, nil
}
