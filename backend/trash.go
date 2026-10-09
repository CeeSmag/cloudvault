package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type TrashItem struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	OriginalPath string `json:"original_path"`
	IsDir        bool   `json:"is_dir"`
	SizeBytes    int64  `json:"size_bytes"`
	DeletedAt    int64  `json:"deleted_at"` // Unix timestamp in seconds
	ExpiresAt    int64  `json:"expires_at"` // Unix timestamp in seconds (DeletedAt + 30 days)
}

var trashMutex sync.Mutex

func generateTrashID(name string) string {
	b := make([]byte, 4)
	rand.Read(b)
	randSuffix := hex.EncodeToString(b)
	cleanName := filepath.Base(name)
	// Replace problematic characters
	cleanName = strings.ReplaceAll(cleanName, " ", "_")
	return fmt.Sprintf("%d_%s_%s", time.Now().Unix(), randSuffix, cleanName)
}

func getTrashManifestPath(trashPath, id string) string {
	return filepath.Join(trashPath, id+".meta.json")
}

func moveToTrash(relPath string) (*TrashItem, error) {
	srcPath, err := safePath(relPath)
	if err != nil {
		return nil, err
	}

	info, err := os.Stat(srcPath)
	if err != nil {
		return nil, fmt.Errorf("item does not exist: %w", err)
	}

	var sizeBytes int64 = info.Size()
	if info.IsDir() {
		// Calculate directory size before taking the global lock
		_ = filepath.Walk(srcPath, func(_ string, fi os.FileInfo, err error) error {
			if err == nil && !fi.IsDir() {
				sizeBytes += fi.Size()
			}
			return nil
		})
	}

	trashMutex.Lock()
	defer trashMutex.Unlock()

	id := generateTrashID(info.Name())
	destPath := filepath.Join(trashDirPath, id)

	// Move item to trash directory (try atomic rename, fallback to copy + delete for cross-device links)
	if err := os.Rename(srcPath, destPath); err != nil {
		if copyErr := handleCopyInternal(srcPath, destPath); copyErr != nil {
			return nil, fmt.Errorf("failed to move to trash: %w", copyErr)
		}
		_ = os.RemoveAll(srcPath)
	}

	cfg := loadConfig()
	ttlDays := cfg.TrashTTLDays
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

	manifestPath := getTrashManifestPath(trashDirPath, id)
	if err := os.WriteFile(manifestPath, manifestBytes, 0644); err != nil {
		log.Printf("Warning: failed to write trash manifest: %v", err)
	}

	return &item, nil
}

func listTrashItems() ([]TrashItem, error) {
	trashMutex.Lock()
	defer trashMutex.Unlock()

	entries, err := os.ReadDir(trashDirPath)
	if err != nil {
		return nil, err
	}

	var items []TrashItem
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".meta.json") {
			manifestPath := filepath.Join(trashDirPath, entry.Name())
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
	return items, nil
}

func restoreTrashItem(id string) error {
	trashMutex.Lock()
	defer trashMutex.Unlock()

	manifestPath := getTrashManifestPath(trashDirPath, id)
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("trash item manifest not found: %w", err)
	}

	var item TrashItem
	if err := json.Unmarshal(data, &item); err != nil {
		return fmt.Errorf("corrupt trash item manifest: %w", err)
	}

	srcPath := filepath.Join(trashDirPath, id)
	destPath, err := safePath(item.OriginalPath)
	if err != nil {
		return err
	}

	// Ensure destination directory exists
	parentDir := filepath.Dir(destPath)
	if err := os.MkdirAll(parentDir, 0755); err != nil {
		return fmt.Errorf("failed to create destination directory: %w", err)
	}

	// If destination already exists, generate an alternate name
	if _, err := os.Stat(destPath); err == nil {
		ext := filepath.Ext(destPath)
		base := strings.TrimSuffix(destPath, ext)
		destPath = fmt.Sprintf("%s_restored_%d%s", base, time.Now().Unix(), ext)
	}

	// Move item back (try atomic rename, fallback to copy + delete for cross-device links)
	if err := os.Rename(srcPath, destPath); err != nil {
		if copyErr := handleCopyInternal(srcPath, destPath); copyErr != nil {
			return fmt.Errorf("failed to restore file: %w", copyErr)
		}
		_ = os.RemoveAll(srcPath)
	}

	_ = os.Remove(manifestPath)
	return nil
}

func deletePermanentlyFromTrash(id string) error {
	trashMutex.Lock()
	defer trashMutex.Unlock()

	srcPath := filepath.Join(trashDirPath, id)
	manifestPath := getTrashManifestPath(trashDirPath, id)

	os.RemoveAll(srcPath)
	os.Remove(manifestPath)
	return nil
}

func emptyAllTrash() error {
	trashMutex.Lock()
	defer trashMutex.Unlock()

	entries, err := os.ReadDir(trashDirPath)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		p := filepath.Join(trashDirPath, entry.Name())
		os.RemoveAll(p)
	}
	return nil
}

// Cleanup routine: deletes items older than 30 days
func purgeExpiredTrashItems() int {
	trashMutex.Lock()
	defer trashMutex.Unlock()

	entries, err := os.ReadDir(trashDirPath)
	if err != nil {
		return 0
	}

	now := time.Now().Unix()
	purgedCount := 0

	cfg := loadConfig()
	ttlDays := cfg.TrashTTLDays
	if ttlDays <= 0 {
		ttlDays = 30
	}
	ttlSeconds := int64(ttlDays * 24 * 3600)

	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".meta.json") {
			manifestPath := filepath.Join(trashDirPath, entry.Name())
			data, err := os.ReadFile(manifestPath)
			if err != nil {
				continue
			}

			var item TrashItem
			if err := json.Unmarshal(data, &item); err != nil {
				continue
			}

			// Check expiration based on configured TTL
			if (item.ExpiresAt > 0 && now >= item.ExpiresAt) || (now-item.DeletedAt) > ttlSeconds {
				itemID := item.ID
				if itemID == "" {
					itemID = strings.TrimSuffix(entry.Name(), ".meta.json")
				}
				itemPath := filepath.Join(trashDirPath, itemID)
				os.RemoveAll(itemPath)
				os.Remove(manifestPath)
				purgedCount++
				log.Printf("[Trash Cleaner] Purged expired trash item: %s (original: %s, deleted: %s)", item.Name, item.OriginalPath, time.Unix(item.DeletedAt, 0).Format(time.RFC3339))
			}
		}
	}
	return purgedCount
}

func startTrashCleanerBackgroundWorker() {
	// Run once on startup
	purged := purgeExpiredTrashItems()
	if purged > 0 {
		log.Printf("[Trash Cleaner] Initial startup check purged %d expired item(s)", purged)
	}

	// Schedule hourly checks
	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			purgeExpiredTrashItems()
		}
	}()
}

// HTTP handler for trash operations
func handleTrashAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	switch r.Method {
	case http.MethodGet:
		items, err := listTrashItems()
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "Failed to list trash items")
			return
		}
		if items == nil {
			items = []TrashItem{}
		}
		json.NewEncoder(w).Encode(items)

	case http.MethodPost:
		// Check sub-actions: restore or move to trash
		path := r.URL.Path
		if strings.HasSuffix(path, "/restore") {
			var req struct {
				ID string `json:"id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
				writeError(w, r, http.StatusBadRequest, "Invalid request, id required")
				return
			}
			if err := restoreTrashItem(req.ID); err != nil {
				writeError(w, r, http.StatusInternalServerError, "Failed to restore item from trash")
				return
			}
			json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "message": "Restored successfully"})
			return
		}

		// Standard move to trash, or an outright delete with permanent: true
		var req struct {
			Path      string `json:"path"`
			Permanent bool   `json:"permanent"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Path == "" {
			writeError(w, r, http.StatusBadRequest, "Invalid request, path required")
			return
		}

		// The tag is checked before the item moves, so a delete cannot drop a
		// change made meanwhile.
		fullPath, pathErr := safePath(req.Path)
		if pathErr != nil {
			writeError(w, r, http.StatusBadRequest, "Invalid path")
			return
		}
		if _, ok := ifMatchTarget(r, fullPath); !ok {
			writeETagMismatch(w, r)
			return
		}

		// permanent: true skips .trash, so the space is free right away
		// instead of after the 30-day purge.
		if req.Permanent {
			if err := removePermanently(req.Path); err != nil {
				switch {
				case errors.Is(err, errBadDeletePath):
					writeError(w, r, http.StatusBadRequest, "Invalid path")
				case errors.Is(err, errDeleteRoot):
					writeError(w, r, http.StatusForbidden, "Cannot delete root storage directory")
				default:
					writeError(w, r, http.StatusInternalServerError, "Failed to delete item")
				}
				return
			}
			json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "permanent": true})
			return
		}

		item, err := moveToTrash(req.Path)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "Failed to move item to trash")
			return
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "item": item})

	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		all := r.URL.Query().Get("all")
		if all == "true" {
			if err := emptyAllTrash(); err != nil {
				writeError(w, r, http.StatusInternalServerError, "Failed to empty trash")
				return
			}
			json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "message": "Trash emptied"})
			return
		}
		if id != "" {
			if err := deletePermanentlyFromTrash(id); err != nil {
				writeError(w, r, http.StatusInternalServerError, "Failed to delete item from trash")
				return
			}
			json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "message": "Item deleted permanently"})
			return
		}
		writeError(w, r, http.StatusBadRequest, "Provide id or all=true")

	default:
		writeError(w, r, http.StatusMethodNotAllowed, "Method not allowed")
	}
}
