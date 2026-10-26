package storage

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// TrashItem represents an item moved to the CloudVault trash folder with its restoration metadata.
type TrashItem struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	OriginalPath string `json:"original_path"`
	IsDir        bool   `json:"is_dir"`
	SizeBytes    int64  `json:"size_bytes"`
	DeletedAt    int64  `json:"deleted_at"` // Unix timestamp in seconds
	ExpiresAt    int64  `json:"expires_at"` // Unix timestamp in seconds
}

func generateTrashID(name string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	randSuffix := hex.EncodeToString(b)
	cleanName := filepath.Base(name)
	cleanName = strings.ReplaceAll(cleanName, " ", "_")
	return fmt.Sprintf("%d_%s_%s", time.Now().Unix(), randSuffix, cleanName)
}

func (s *Storage) getTrashManifestPath(id string) string {
	return filepath.Join(s.trashDir, id+".meta.json")
}

// MoveToTrash moves an item at relPath into the trash directory and writes its metadata manifest.
func (s *Storage) MoveToTrash(relPath string, ifMatch string) (*TrashItem, error) {
	srcPath, err := s.SafePath(relPath)
	if err != nil {
		return nil, err
	}

	if filepath.Clean(srcPath) == filepath.Clean(s.rootDir) {
		return nil, ErrDeleteRoot
	}

	if ifMatch != "" {
		if _, ok := MatchETag(ifMatch, srcPath); !ok {
			return nil, ErrETagMismatch
		}
	}

	info, err := os.Stat(srcPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		if os.IsPermission(err) {
			return nil, ErrPermission
		}
		return nil, err
	}

	var sizeBytes int64 = info.Size()
	if info.IsDir() {
		_ = filepath.Walk(srcPath, func(_ string, fi os.FileInfo, err error) error {
			if err == nil && !fi.IsDir() {
				sizeBytes += fi.Size()
			}
			return nil
		})
	}

	s.trashMu.Lock()
	defer s.trashMu.Unlock()

	id := generateTrashID(info.Name())
	destPath := filepath.Join(s.trashDir, id)

	if err := os.Rename(srcPath, destPath); err != nil {
		if copyErr := s.CopyInternal(srcPath, destPath); copyErr != nil {
			return nil, fmt.Errorf("failed to move to trash: %w", copyErr)
		}
		_ = os.RemoveAll(srcPath)
	}
	s.recordRemoved(srcPath, info)

	ttlDays := s.trashTTLDays
	if ttlDays <= 0 {
		ttlDays = 30
	}
	deletedAt := time.Now().Unix()
	expiresAt := deletedAt + int64(ttlDays*24*3600)

	item := TrashItem{
		ID:           id,
		Name:         info.Name(),
		OriginalPath: relPath,
		IsDir:        info.IsDir(),
		SizeBytes:    sizeBytes,
		DeletedAt:    deletedAt,
		ExpiresAt:    expiresAt,
	}

	manifestBytes, err := json.MarshalIndent(item, "", "  ")
	if err != nil {
		return nil, err
	}

	manifestPath := s.getTrashManifestPath(id)
	if err := os.WriteFile(manifestPath, manifestBytes, 0644); err != nil {
		log.Printf("Warning: failed to write trash manifest: %v", err)
	}

	return &item, nil
}

// ListTrash returns all items currently in the trash directory.
func (s *Storage) ListTrash() ([]TrashItem, error) {
	s.trashMu.Lock()
	defer s.trashMu.Unlock()

	entries, err := os.ReadDir(s.trashDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []TrashItem{}, nil
		}
		return nil, err
	}

	var items []TrashItem
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".meta.json") {
			manifestPath := filepath.Join(s.trashDir, entry.Name())
			data, err := os.ReadFile(manifestPath)
			if err != nil {
				continue
			}
			var item TrashItem
			if err := json.Unmarshal(data, &item); err == nil {
				items = append(items, item)
			}
		}
	}
	if items == nil {
		items = []TrashItem{}
	}
	return items, nil
}

// RestoreTrash restores an item from the trash back to its original location.
func (s *Storage) RestoreTrash(id string) error {
	s.trashMu.Lock()
	defer s.trashMu.Unlock()

	manifestPath := s.getTrashManifestPath(id)
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		if os.IsNotExist(err) {
			return ErrNotFound
		}
		return fmt.Errorf("trash item manifest not found: %w", err)
	}

	var item TrashItem
	if err := json.Unmarshal(data, &item); err != nil {
		return fmt.Errorf("corrupt trash item manifest: %w", err)
	}

	srcPath := filepath.Join(s.trashDir, id)
	destPath, err := s.SafePath(item.OriginalPath)
	if err != nil {
		return err
	}

	parentDir := filepath.Dir(destPath)
	if err := s.mkdirAll(parentDir, 0755); err != nil {
		return fmt.Errorf("failed to create destination directory: %w", err)
	}

	// If destination already exists, generate an alternate name
	if _, err := os.Stat(destPath); err == nil {
		ext := filepath.Ext(destPath)
		base := strings.TrimSuffix(destPath, ext)
		destPath = fmt.Sprintf("%s_restored_%d%s", base, time.Now().Unix(), ext)
	}

	if err := os.Rename(srcPath, destPath); err != nil {
		if copyErr := s.CopyInternal(srcPath, destPath); copyErr != nil {
			s.noteChurn(destPath)
			return fmt.Errorf("failed to restore file: %w", copyErr)
		}
		_ = os.RemoveAll(srcPath)
	}
	s.record(OpAdd, destPath)

	_ = os.Remove(manifestPath)
	return nil
}

// DeletePermanentlyFromTrash deletes a single item and its manifest permanently from the trash.
func (s *Storage) DeletePermanentlyFromTrash(id string) error {
	s.trashMu.Lock()
	defer s.trashMu.Unlock()

	srcPath := filepath.Join(s.trashDir, id)
	manifestPath := s.getTrashManifestPath(id)

	_ = os.RemoveAll(srcPath)
	_ = os.Remove(manifestPath)
	s.UsageChanged()
	return nil
}

// EmptyTrash permanently deletes everything in the trash directory.
func (s *Storage) EmptyTrash() error {
	s.trashMu.Lock()
	defer s.trashMu.Unlock()

	entries, err := os.ReadDir(s.trashDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	for _, entry := range entries {
		p := filepath.Join(s.trashDir, entry.Name())
		_ = os.RemoveAll(p)
	}
	s.UsageChanged()
	return nil
}

// PurgeExpiredTrash deletes items older than the configured TTL (default 30 days).
func (s *Storage) PurgeExpiredTrash() int {
	s.trashMu.Lock()
	defer s.trashMu.Unlock()

	entries, err := os.ReadDir(s.trashDir)
	if err != nil {
		return 0
	}

	now := time.Now().Unix()
	purgedCount := 0

	ttlDays := s.trashTTLDays
	if ttlDays <= 0 {
		ttlDays = 30
	}
	ttlSeconds := int64(ttlDays * 24 * 3600)

	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".meta.json") {
			manifestPath := filepath.Join(s.trashDir, entry.Name())
			data, err := os.ReadFile(manifestPath)
			if err != nil {
				continue
			}

			var item TrashItem
			if err := json.Unmarshal(data, &item); err != nil {
				continue
			}

			if (item.ExpiresAt > 0 && now >= item.ExpiresAt) || (now-item.DeletedAt) > ttlSeconds {
				itemID := item.ID
				if itemID == "" {
					itemID = strings.TrimSuffix(entry.Name(), ".meta.json")
				}
				itemPath := filepath.Join(s.trashDir, itemID)
				_ = os.RemoveAll(itemPath)
				_ = os.Remove(manifestPath)
				purgedCount++
				s.UsageChanged()
				log.Printf("[Trash Cleaner] Purged expired trash item: %s (original: %s, deleted: %s)", item.Name, item.OriginalPath, time.Unix(item.DeletedAt, 0).Format(time.RFC3339))
			}
		}
	}
	return purgedCount
}

// StartTrashCleanerWorker runs initial purge and schedules hourly background cleanup.
func (s *Storage) StartTrashCleanerWorker(stopCh <-chan struct{}) {
	purged := s.PurgeExpiredTrash()
	if purged > 0 {
		log.Printf("[Trash Cleaner] Initial startup check purged %d expired item(s)", purged)
	}

	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				s.PurgeExpiredTrash()
			case <-stopCh:
				return
			}
		}
	}()
}
