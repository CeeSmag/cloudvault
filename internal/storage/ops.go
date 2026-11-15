package storage

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cloudvault/internal/storage/junk"
)

// Mkdir creates a directory at relPath (and any necessary parent directories).
func (s *Storage) Mkdir(ctx context.Context, relPath string) error {
	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	destPath, err := s.resolveLocked(relPath) // an ID reference is resolved here, under the lock
	if err != nil {
		return err
	}
	if _, err := os.Stat(destPath); err == nil {
		return ErrDestinationExists
	}
	if err := s.mkdirAll(OriginFrom(ctx), destPath, 0755); err != nil {
		return err
	}
	SetFileCreatedAttr(destPath, time.Now().UnixMilli())
	s.noteResult(ctx, destPath)
	return nil
}

// CreateFile creates a new file at relPath with the given initial content.
// The file is created exclusively: an existing item is ErrDestinationExists
// even if it appeared a moment ago. The content is in memory and small, so the
// namespace lock is held while it is written. It is written to a hidden temp
// file, which gets the file's ID, and published with one no-replace rename, so
// the file is never visible without its content or its ID.
func (s *Storage) CreateFile(ctx context.Context, relPath string, content []byte) error {
	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	destPath, err := s.resolveLocked(relPath)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(destPath); err == nil {
		return ErrDestinationExists
	}
	parent := filepath.Dir(destPath)
	origin := OriginFrom(ctx)
	if err := s.mkdirAll(origin, parent, 0755); err != nil {
		return err
	}
	if len(content) > 0 {
		res, err := s.Reserve(int64(len(content)))
		if err != nil {
			return err
		}
		defer res.Release()
	}
	var id string
	tmpPath, err := writeTemp(parent, content, 0644, func(p string) {
		SetFileCreatedAttr(p, time.Now().UnixMilli())
		id = s.idxTagFresh(p)
	})
	if err != nil {
		s.noteChurn(destPath) // its temp file came and went in the folder
		return err
	}
	if err := s.renameNoReplace(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		s.noteChurn(destPath)
		return err
	}
	s.usageAdded(int64(len(content)))
	s.idxPlaceAs(destPath, id)
	s.record(origin, OpAdd, destPath)
	s.noteResult(ctx, destPath)
	return s.syncDirs(parent) // the file's data was flushed above
}

// Rename renames an item from srcRel to destRel, verifying If-Match if provided.
func (s *Storage) Rename(ctx context.Context, srcRel, destRel, ifMatch string) (newETag string, err error) {
	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	srcPath, err := s.resolveLocked(srcRel)
	if err != nil {
		return "", err
	}
	destPath, err := s.resolveLocked(destRel)
	if err != nil {
		return "", err
	}
	if ifMatch != "" {
		if _, ok := MatchETag(ifMatch, srcPath); !ok {
			return "", ErrETagMismatch
		}
	}
	if err := s.checkDirSeq(ctx, srcPath); err != nil {
		return "", err
	}
	id := s.idBefore(srcPath)
	// The kernel refuses to replace an existing destination, so a rename never
	// overwrites anything, also when the destination appears at the same moment.
	if err := s.renameNoReplace(srcPath, destPath); err != nil {
		return "", err
	}
	s.idxPlaceAs(destPath, id) // the ID is kept
	s.recordRename(OriginFrom(ctx), srcPath, destPath)
	s.noteResult(ctx, destPath)
	if info, err := os.Stat(destPath); err == nil && !info.IsDir() {
		newETag = FileETag(info)
	}
	if err := s.syncDirs(filepath.Dir(srcPath), filepath.Dir(destPath)); err != nil {
		return "", err
	}
	return newETag, nil
}

// deletingDirRel is where RemovePermanently parks an item while its files are
// deleted. It is below .cache, which is hidden and never journaled; whatever is
// left there after a crash is deleted at the next start (ReapDeleting).
var deletingDirRel = filepath.Join(".cache", "deleting")

// RemovePermanently deletes an item outright without sending it to .trash.
//
// Under the namespace lock the item is renamed into .cache/deleting (one fast
// step, after which it is gone from the folder tree and the event is
// recorded); its files are deleted after the lock is released, so deleting a
// huge folder does not block other changes. If the rename is not possible the
// item is deleted in place under the lock.
func (s *Storage) RemovePermanently(ctx context.Context, relPath string) error {
	defer s.UsageChanged()
	origin := OriginFrom(ctx)

	s.nsMu.Lock()
	fullPath, err := s.resolveLocked(relPath) // an ID reference is resolved under the lock
	if err != nil {
		s.nsMu.Unlock()
		return err
	}
	if filepath.Clean(fullPath) == filepath.Clean(s.rootDir) {
		s.nsMu.Unlock()
		return ErrDeleteRoot
	}
	if IsItemRef(relPath) {
		relPath = s.ToRelPath(fullPath)
	}
	if err := s.checkDirSeq(ctx, fullPath); err != nil {
		s.nsMu.Unlock()
		return err
	}
	before, statErr := os.Lstat(fullPath)
	id := ""
	var ref ItemRef
	if statErr == nil {
		id = s.idLookup(fullPath)
		ref = s.refOf(id, fullPath, false)
	}
	if statErr == nil {
		parked := filepath.Join(s.rootDir, deletingDirRel, randomHex(8))
		if os.MkdirAll(filepath.Dir(parked), 0700) == nil && s.rename(fullPath, parked) == nil {
			s.idxRetire(id) // for good: this ID is never handed out again
			s.recordRemovedRef(origin, fullPath, before, ref)
			noteRef(ctx, ref)
			syncErr := s.syncDirs(filepath.Dir(fullPath), filepath.Dir(parked))
			s.nsMu.Unlock()
			if err := os.RemoveAll(parked); err != nil {
				log.Printf("Warning: could not finish deleting %s (it is gone from the folder; the rest is removed at the next start): %v", relPath, err)
			}
			return syncErr
		}
	}
	defer s.nsMu.Unlock()
	if err := os.RemoveAll(fullPath); err != nil {
		s.noteChurn(fullPath) // some of it may be gone
		return err
	}
	if statErr == nil {
		s.idxRetire(id)
		s.recordRemovedRef(origin, fullPath, before, ref)
		noteRef(ctx, ref)
		return s.syncDirs(filepath.Dir(fullPath))
	}
	return nil
}

// ReapDeleting finishes the deletions that RemovePermanently left behind when
// the process stopped in the middle of them.
func (s *Storage) ReapDeleting() {
	dir := filepath.Join(s.rootDir, deletingDirRel)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		_ = os.RemoveAll(filepath.Join(dir, e.Name()))
	}
	s.UsageChanged()
}

// SetTimes sets the access and modification times of an item.
func (s *Storage) SetTimes(relPath string, atimeMs, mtimeMs int64, ifMatch string) (modTimeMs int64, newETag string, err error) {
	if IsItemRef(relPath) {
		// the item is found and touched in one critical section
		s.nsMu.Lock()
		defer s.nsMu.Unlock()
	}
	fullPath, err := s.resolveLocked(relPath)
	if err != nil {
		return 0, "", err
	}
	if ifMatch != "" {
		if _, ok := MatchETag(ifMatch, fullPath); !ok {
			return 0, "", ErrETagMismatch
		}
	}
	var atime, mtime time.Time
	if atimeMs > 0 {
		atime = time.UnixMilli(atimeMs)
	}
	if mtimeMs > 0 {
		mtime = time.UnixMilli(mtimeMs)
	}
	before, beforeErr := os.Stat(fullPath)
	if err := os.Chtimes(fullPath, atime, mtime); err != nil {
		return 0, "", err
	}
	if info, err := os.Stat(fullPath); err == nil {
		modTimeMs = info.ModTime().UnixMilli()
		if !info.IsDir() {
			newETag = FileETag(info)
			// The content is the same, so what is recorded about it still holds.
			if beforeErr == nil {
				CarryChecksum(fullPath, before, info)
			}
		}
		s.recordInfo("", OpChange, fullPath, info)
	}
	return modTimeMs, newETag, nil
}

// ReadFile reads the full content of a file up to maxBytes.
func (s *Storage) ReadFile(relPath string, maxBytes int64) ([]byte, error) {
	f, _, err := s.Open(relPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%w: path is a directory", ErrInvalidPath)
	}
	if maxBytes > 0 && info.Size() > maxBytes {
		return nil, fmt.Errorf("file size %d exceeds limit %d", info.Size(), maxBytes)
	}
	return io.ReadAll(f)
}

// WriteFile atomically writes content to relPath using a temporary file and rename.
// The new inode carries the ID of the file it replaces.
func (s *Storage) WriteFile(relPath string, content []byte, ifMatch string) (newETag string, err error) {
	fullPath, err := s.resolveOutsideLock(relPath)
	if err != nil {
		return "", err
	}
	if ifMatch != "" {
		if _, ok := MatchETag(ifMatch, fullPath); !ok {
			return "", ErrETagMismatch
		}
	}
	var before int64
	existed := false
	if info, err := os.Lstat(fullPath); err == nil {
		existed = true
		if info.IsDir() {
			return "", ErrNotAFile
		}
		if info.Mode().IsRegular() {
			before = info.Size()
		}
	}
	// Only growth needs room: a save that keeps or shrinks a file always
	// works, also when the storage is full.
	if grow := int64(len(content)) - before; grow > 0 {
		res, err := s.Reserve(grow)
		if err != nil {
			return "", err
		}
		defer res.Release()
	}
	// The ID of the file being replaced goes onto the temp file before it is
	// flushed; it is checked again under the namespace lock, because the file
	// may have been renamed meanwhile.
	id := ""
	if existed {
		id = s.idBefore(fullPath)
	}
	tmpPath, err := writeTemp(filepath.Dir(fullPath), content, 0644, func(p string) {
		if id == "" {
			id = s.idxTagFresh(p)
		} else {
			s.idxTagAs(p, id)
		}
	})
	if err != nil {
		s.noteChurn(fullPath) // its temp file came and went in the folder
		return "", err
	}
	var stillThere []func() error
	if IsItemRef(relPath) {
		// The data was written without the lock. If the item was renamed or moved
		// meanwhile its temp file is in the wrong folder: say so instead of
		// publishing it at the old path.
		stillThere = append(stillThere, func() error {
			now, err := s.resolveLocked(relPath)
			if err != nil {
				return err
			}
			if now != fullPath {
				return ErrIDStale
			}
			return nil
		})
	}
	if err := s.publishSaved(tmpPath, fullPath, &id, stillThere...); err != nil {
		_ = os.Remove(tmpPath)
		s.noteChurn(fullPath)
		return "", err
	}
	s.usageAdded(int64(len(content)))
	s.usageRemoved(before)
	op := OpAdd
	if existed {
		op = OpChange
	}
	if info, err := os.Stat(fullPath); err == nil {
		newETag = FileETag(info)
		s.recordInfo("", op, fullPath, info)
	}
	return newETag, nil
}

// publishSaved renames the flushed temp file over fullPath under the namespace
// lock and records the ID it carries. id is the ID put on the temp file; it is
// checked again (recheckUploadID) because the file at fullPath may have been
// renamed, replaced, trashed or deleted since it was read, and the temp file is
// re-tagged if the ID has to change.
func (s *Storage) publishSaved(tmpPath, fullPath string, id *string, verify ...func() error) error {
	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	for _, check := range verify {
		if err := check(); err != nil {
			return err
		}
	}
	now, err := s.recheckUploadID(tmpPath, fullPath, *id)
	if err != nil {
		return err
	}
	*id = now
	if err := s.rename(tmpPath, fullPath); err != nil {
		return fmt.Errorf("failed to move file into place: %w", err)
	}
	s.idxPlaceAs(fullPath, *id)
	return SyncDir(filepath.Dir(fullPath))
}

// Search searches for files or directories matching query inside startPath.
func (s *Storage) Search(startPath, query, mode string) ([]FileInfo, error) {
	fullStart, err := s.SafePath(startPath)
	if err != nil {
		return nil, err
	}

	var matches []FileInfo
	cleanRoot := filepath.Clean(s.rootDir)
	query = strings.ToLower(query)

	_ = filepath.Walk(fullStart, func(path string, info os.FileInfo, err error) error {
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
		name := strings.ToLower(info.Name())
		if query != "" && !strings.Contains(name, query) {
			return nil
		}
		if mode == "file" && info.IsDir() {
			return nil
		}
		if mode == "dir" && !info.IsDir() {
			return nil
		}

		relPath := s.ToRelPath(path)
		fi, err := s.GetFileInfo(relPath)
		if err == nil {
			matches = append(matches, fi)
		}
		return nil
	})

	if matches == nil {
		matches = []FileInfo{}
	}
	return matches, nil
}

// WriteZipArchive creates a zip archive of the requested paths and writes it to w.
func (s *Storage) WriteZipArchive(w io.Writer, paths []string) error {
	zipWriter := zip.NewWriter(w)
	defer zipWriter.Close()

	for _, relP := range paths {
		fullP, err := s.SafePath(relP)
		if err != nil {
			continue
		}
		info, err := s.StatFull(fullP)
		if err != nil {
			continue
		}

		if !info.IsDir() {
			header, err := zip.FileInfoHeader(info)
			if err != nil {
				continue
			}
			header.Name = info.Name()
			header.Method = zip.Deflate
			writer, err := zipWriter.CreateHeader(header)
			if err != nil {
				continue
			}
			file, err := s.OpenFull(fullP)
			if err == nil {
				_, _ = io.Copy(writer, file)
				_ = file.Close()
			}
			continue
		}

		baseDirName := filepath.Base(fullP)
		_ = filepath.Walk(fullP, func(path string, fi os.FileInfo, err error) error {
			if err != nil {
				return nil
			}
			rel, err := filepath.Rel(fullP, path)
			if err != nil || rel == "." {
				return nil
			}

			header, err := zip.FileInfoHeader(fi)
			if err != nil {
				return nil
			}

			zipEntryName := filepath.ToSlash(filepath.Join(baseDirName, rel))
			if fi.IsDir() {
				zipEntryName += "/"
			}
			header.Name = zipEntryName
			header.Method = zip.Deflate

			writer, err := zipWriter.CreateHeader(header)
			if err != nil {
				return nil
			}

			if !fi.IsDir() {
				file, err := s.OpenFull(path)
				if err == nil {
					_, _ = io.Copy(writer, file)
					_ = file.Close()
				}
			}
			return nil
		})
	}
	return nil
}

// ResolveConflictFilename resolves duplicate filename collisions based on mode ("overwrite", "rename", "skip").
func ResolveConflictFilename(dir, filename, mode string) (string, string, bool) {
	target := filepath.Join(dir, filename)
	if _, err := os.Stat(target); os.IsNotExist(err) {
		return target, filename, true
	}

	switch mode {
	case "skip":
		return "", "", false
	case "rename":
		ext := filepath.Ext(filename)
		base := strings.TrimSuffix(filename, ext)
		for i := 1; i <= 9999; i++ {
			candidate := fmt.Sprintf("%s (%d)%s", base, i, ext)
			candPath := filepath.Join(dir, candidate)
			if _, err := os.Stat(candPath); os.IsNotExist(err) {
				return candPath, candidate, true
			}
		}
		fallback := fmt.Sprintf("%s (%d)%s", base, time.Now().Unix(), ext)
		return filepath.Join(dir, fallback), fallback, true
	default: // "overwrite"
		return target, filename, true
	}
}
