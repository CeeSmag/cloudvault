package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// TrashItem represents an item moved to the CloudVault trash folder with its restoration metadata.
type TrashItem struct {
	ID string `json:"id"`
	// ItemID is the permanent ID of the trashed file or folder: it keeps it in
	// the trash and when it is restored (empty without item IDs).
	ItemID       string `json:"item_id,omitempty"`
	Name         string `json:"name"`
	OriginalPath string `json:"original_path"`
	IsDir        bool   `json:"is_dir"`
	SizeBytes    int64  `json:"size_bytes"`
	DeletedAt    int64  `json:"deleted_at"` // Unix timestamp in seconds
	ExpiresAt    int64  `json:"expires_at"` // Unix timestamp in seconds
}

const (
	maxTrashBaseLen = 180 // leaves room for "<ts>_<8hex>_" + ".meta.json" within NAME_MAX (255)
	maxFilenameLen  = 255
)

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && (s[n]&0xC0) == 0x80 {
		n--
	}
	return s[:n]
}

func generateTrashID(name string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	randSuffix := hex.EncodeToString(b)
	cleanName := filepath.Base(name)
	cleanName = strings.ReplaceAll(cleanName, " ", "_")
	cleanName = truncateUTF8Bytes(cleanName, maxTrashBaseLen)
	return fmt.Sprintf("%d_%s_%s", time.Now().Unix(), randSuffix, cleanName)
}

func (s *Storage) getTrashManifestPath(id string) string {
	return filepath.Join(s.trashDir, id+".meta.json")
}

// MoveToTrash moves an item at relPath into the trash directory and writes its metadata manifest.
func (s *Storage) MoveToTrash(ctx context.Context, relPath string, ifMatch string) (*TrashItem, error) {
	// The size of a big folder is measured before the namespace lock is taken.
	// For an item named by its ID the path is only a guess for that measurement
	// (the real one is found under the lock, and the size measured again if the
	// guess was wrong).
	var size int64 = -1
	guess := relPath
	if IsItemRef(relPath) {
		guess, _ = s.ResolveItemRef(relPath)
	}
	var measured string
	if guessPath, err := s.SafePath(guess); err == nil && guess != "" {
		if info, err := os.Stat(guessPath); err == nil {
			size, measured = treeBytes(guessPath, info), guessPath
		}
	}

	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	srcPath, err := s.resolveLocked(relPath)
	if err != nil {
		return nil, err
	}
	if IsItemRef(relPath) {
		relPath = s.ToRelPath(srcPath) // the path it has now, for the manifest
	}
	if filepath.Clean(srcPath) == filepath.Clean(s.rootDir) {
		return nil, ErrDeleteRoot
	}
	if measured != srcPath {
		size = -1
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
	if err := s.checkDirSeq(ctx, srcPath); err != nil {
		return nil, err
	}
	if size < 0 {
		size = treeBytes(srcPath, info)
	}

	id := s.idBefore(srcPath)
	ref := s.refOf(id, srcPath, true)
	item, err := s.putInTrash(srcPath, relPath, info, size, false, id)
	if err != nil {
		return nil, err
	}
	s.idxTrashed(id, item.ID, info.Name(), info.IsDir()) // the ID is kept
	s.recordRemovedRef(OriginFrom(ctx), srcPath, info, ref)
	if err := s.syncDirs(filepath.Dir(srcPath), s.trashDir); err != nil {
		return nil, err
	}
	return item, nil
}

// treeBytes is the size the trash manifest records: the item's own size plus
// the files below it when it is a folder.
func treeBytes(path string, info os.FileInfo) int64 {
	size := info.Size()
	if info.IsDir() {
		_ = filepath.Walk(path, func(_ string, fi os.FileInfo, err error) error {
			if err == nil && !fi.IsDir() {
				size += fi.Size()
			}
			return nil
		})
	}
	return size
}

// putInTrash puts the item at srcPath (info is what Stat said about it,
// sizeBytes its size as treeBytes measures it) into the trash under a new id
// and returns its manifest. relPath is the path the item had, kept in the
// manifest for restoring; itemID is its permanent ID, kept there too. The
// callers hold the namespace lock and record the item in the index.
//
// The manifest is written first (temp file, rename, fsync): an item is never in
// the trash without one, and if it cannot be written nothing moves. Then the
// item is moved (or, with keepSrc, hard-linked, so it stays where it is) and,
// when that fails, the manifest is removed again.
//
// putInTrash records no journal event; callers record the removal.
func (s *Storage) putInTrash(srcPath, relPath string, info os.FileInfo, sizeBytes int64, keepSrc bool, itemID string) (*TrashItem, error) {
	s.trashMu.Lock()
	defer s.trashMu.Unlock()

	ttlDays := s.trashTTLDays
	if ttlDays <= 0 {
		ttlDays = 30
	}
	deletedAt := time.Now().Unix()
	item := TrashItem{
		ID:           generateTrashID(info.Name()),
		ItemID:       itemID,
		Name:         info.Name(),
		OriginalPath: relPath,
		IsDir:        info.IsDir(),
		SizeBytes:    sizeBytes,
		DeletedAt:    deletedAt,
		ExpiresAt:    deletedAt + int64(ttlDays*24*3600),
	}
	manifestBytes, err := json.MarshalIndent(item, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("failed to encode trash manifest: %w", err)
	}
	manifestPath := s.getTrashManifestPath(item.ID)
	if err := WriteFileAtomic(manifestPath, manifestBytes, 0644); err != nil {
		return nil, fmt.Errorf("failed to write trash manifest: %w", err)
	}

	destPath := filepath.Join(s.trashDir, item.ID)
	if keepSrc {
		err = os.Link(srcPath, destPath)
	} else if err = s.rename(srcPath, destPath); errors.Is(err, syscall.EXDEV) {
		err = s.copyThenRemove(srcPath, destPath)
	}
	if err != nil {
		_ = os.Remove(manifestPath)
		return nil, fmt.Errorf("failed to move to trash: %w", err)
	}
	if keepSrc {
		s.UsageChanged()
	} else {
		// Moving between storage root and trash keeps total stored bytes unchanged;
		// only the manifest file was added.
		s.usageAdded(int64(len(manifestBytes)))
	}
	return &item, nil
}

// discardTrashItem undoes putInTrash for an item that is still where it was
// (hard-linked, not moved): the link and the manifest go, the data stays.
func (s *Storage) discardTrashItem(item *TrashItem) {
	s.trashMu.Lock()
	defer s.trashMu.Unlock()
	_ = os.Remove(filepath.Join(s.trashDir, item.ID))
	_ = os.Remove(s.getTrashManifestPath(item.ID))
	s.UsageChanged()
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
				if _, err := os.Lstat(filepath.Join(s.trashDir, strings.TrimSuffix(entry.Name(), ".meta.json"))); err != nil {
					continue // the item is gone (a leftover manifest): it cannot be restored, so it is not listed
				}
				items = append(items, item)
			}
		}
	}
	if items == nil {
		items = []TrashItem{}
	}
	return items, nil
}

// RestoreResult says where RestoreTrash put the item back.
type RestoreResult struct {
	// Path is the item's path in the API's spelling.
	Path string
	// Renamed says the original name was taken, so another one was picked.
	Renamed bool
	// ItemID is the permanent ID of the restored item: the one it had before it
	// was trashed (empty without item IDs).
	ItemID string
}

// validTrashID reports whether id can be a trash item id: one plain name, so
// it cannot point outside the trash folder.
func validTrashID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, "/\\\x00") && !strings.HasSuffix(id, ".meta.json")
}

// RestoreTrash restores an item from the trash back to its original location.
// An unknown id is ErrNotFound. When the original name is taken the item comes
// back under another name (name_restored_<time>.ext) and Renamed says so.
func (s *Storage) RestoreTrash(ctx context.Context, id string) (RestoreResult, error) {
	if !validTrashID(id) {
		return RestoreResult{}, ErrNotFound
	}
	s.nsMu.Lock() // before trashMu, the order everywhere
	defer s.nsMu.Unlock()
	s.trashMu.Lock()
	defer s.trashMu.Unlock()

	manifestPath := s.getTrashManifestPath(id)
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		if os.IsNotExist(err) {
			return RestoreResult{}, ErrNotFound
		}
		return RestoreResult{}, fmt.Errorf("trash item manifest not readable: %w", err)
	}

	var item TrashItem
	if err := json.Unmarshal(data, &item); err != nil {
		return RestoreResult{}, fmt.Errorf("corrupt trash item manifest: %w", err)
	}

	srcPath := filepath.Join(s.trashDir, id)
	if _, err := os.Lstat(srcPath); err != nil {
		if os.IsNotExist(err) {
			_ = os.Remove(manifestPath) // a manifest without its item lists nothing real
			return RestoreResult{}, ErrNotFound
		}
		return RestoreResult{}, err
	}
	destPath, err := s.SafePath(item.OriginalPath)
	if err != nil {
		return RestoreResult{}, err
	}
	if filepath.Clean(destPath) == filepath.Clean(s.rootDir) {
		return RestoreResult{}, fmt.Errorf("%w: cannot restore onto storage root", ErrInvalidPath)
	}

	parentDir := filepath.Dir(destPath)
	origin := OriginFrom(ctx)
	if err := s.mkdirAll(origin, parentDir, 0755); err != nil {
		return RestoreResult{}, fmt.Errorf("failed to create destination directory: %w", err)
	}

	// If the destination already exists, pick an alternate name that is free
	// while keeping the filename within NAME_MAX (255 bytes).
	renamed := false
	if _, err := os.Lstat(destPath); err == nil {
		origBase := filepath.Base(destPath)
		ext := filepath.Ext(origBase)
		if len(ext) > 64 {
			ext = ""
		}
		stem := strings.TrimSuffix(origBase, ext)
		stamp := time.Now().Unix()
		found := false
		for n := 0; n < 10000; n++ {
			suffix := fmt.Sprintf("_restored_%d%s", stamp, ext)
			if n > 0 {
				suffix = fmt.Sprintf("_restored_%d_%d%s", stamp, n, ext)
			}
			maxStem := maxFilenameLen - len(suffix)
			if maxStem < 1 {
				maxStem = 1
			}
			candName := truncateUTF8Bytes(stem, maxStem) + suffix
			candidate := filepath.Join(parentDir, candName)
			_, statErr := os.Lstat(candidate)
			if os.IsNotExist(statErr) {
				destPath = candidate
				found = true
				break
			}
			if statErr != nil && errors.Is(statErr, syscall.ENAMETOOLONG) {
				return RestoreResult{}, fmt.Errorf("restored filename exceeds filesystem limit: %w", statErr)
			}
		}
		if !found {
			return RestoreResult{}, errors.New("could not find an unused restore filename")
		}
		renamed = true
	}

	itemID := s.trashEntryID(id, srcPath, item.ItemID)
	if err := s.rename(srcPath, destPath); err != nil {
		if !errors.Is(err, syscall.EXDEV) {
			return RestoreResult{}, fmt.Errorf("failed to restore file: %w", err)
		}
		if copyErr := s.copyThenRemove(srcPath, destPath); copyErr != nil {
			s.noteChurn(destPath)
			return RestoreResult{}, fmt.Errorf("failed to restore file: %w", copyErr)
		}
	}
	s.idxPlaceAs(destPath, itemID) // the ID is kept, also under another name
	s.record(origin, OpAdd, destPath)
	res := RestoreResult{Path: s.ToRelPath(destPath), Renamed: renamed, ItemID: itemID}

	if err := os.Remove(manifestPath); err != nil {
		s.emitWarn("restored %s but could not remove its trash manifest: %v", id, err)
	}
	// Restoring from trash keeps total stored bytes unchanged; only the manifest was removed.
	s.usageRemoved(int64(len(data)))
	return res, s.syncDirs(filepath.Dir(destPath), s.trashDir)
}

// DeletePermanentlyFromTrash deletes a single item and its manifest permanently from the trash.
func (s *Storage) DeletePermanentlyFromTrash(id string) error {
	if !validTrashID(id) {
		return ErrNotFound
	}
	s.trashMu.Lock()
	defer s.trashMu.Unlock()

	srcPath := filepath.Join(s.trashDir, id)
	manifestPath := s.getTrashManifestPath(id)

	_ = os.RemoveAll(srcPath)
	_ = os.Remove(manifestPath)
	s.idxRetireTrash(id) // for good: the IDs inside are never handed out again
	s.UsageChanged()
	return s.syncDirs(s.trashDir)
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
	s.idxRetireAllTrash()
	s.UsageChanged()
	return s.syncDirs(s.trashDir)
}

// PurgeExpiredTrash deletes items older than the configured TTL (default 30 days).
func (s *Storage) PurgeExpiredTrash() int {
	started := time.Now()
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
				trashID := strings.TrimSuffix(entry.Name(), ".meta.json")
				if item.ID != "" && validTrashID(item.ID) {
					trashID = item.ID
				}
				if !validTrashID(trashID) {
					s.emitWarn("skipping invalid trash manifest %q during expiry purge", entry.Name())
					continue
				}
				itemPath := filepath.Join(s.trashDir, trashID)
				_ = os.RemoveAll(itemPath)
				_ = os.Remove(manifestPath)
				s.idxRetireTrash(trashID)
				purgedCount++
			}
		}
	}
	if purgedCount > 0 {
		s.UsageChanged()
		_ = s.syncDirs(s.trashDir)
	}
	dur := time.Since(started).Round(time.Millisecond)
	if purgedCount > 0 {
		s.emitInfo("[Trash Cleaner] Purged %d expired trash item(s) in %s", purgedCount, dur)
	} else {
		s.emitDebug("Trash expiry sweep finished: 0 expired items (%s)", dur)
	}
	return purgedCount
}

// TrashCount returns the number of items currently in the trash bin.
func (s *Storage) TrashCount() (int, error) {
	items, err := s.ListTrash()
	if err != nil {
		return 0, err
	}
	return len(items), nil
}

// StartTrashCleanerWorker runs initial purge and schedules hourly background cleanup.
func (s *Storage) StartTrashCleanerWorker(stopCh <-chan struct{}) {
	s.ReapDeleting()
	s.PurgeExpiredTrash()

	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				s.PurgeExpiredTrash()
				s.purgeRetiredIDs()
			case <-stopCh:
				return
			}
		}
	}()
}
