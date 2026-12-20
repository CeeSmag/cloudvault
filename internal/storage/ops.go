package storage

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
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
				s.emitWarn("could not finish deleting %s (it is gone from the folder; the rest is removed at the next start): %v", relPath, err)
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
	s.nsMu.Lock()
	defer s.nsMu.Unlock()

	fullPath, err := s.resolveLocked(relPath)
	if err != nil {
		return 0, "", err
	}
	before, beforeErr := s.StatFull(fullPath)
	if beforeErr != nil {
		if os.IsNotExist(beforeErr) {
			return 0, "", ErrNotFound
		}
		return 0, "", beforeErr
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
	// Open through os.Root (RESOLVE_BENEATH) and update times on the open FD
	// via /proc/self/fd/<fd> to prevent symlink TOCTOU swaps.
	f, openErr := s.OpenFull(fullPath)
	if openErr != nil {
		return 0, "", openErr
	}
	chErr := os.Chtimes(fmt.Sprintf("/proc/self/fd/%d", f.Fd()), atime, mtime)
	info, statErr := f.Stat()
	_ = f.Close()
	if chErr != nil {
		return 0, "", chErr
	}
	if statErr == nil {
		modTimeMs = info.ModTime().UnixMilli()
		if !info.IsDir() {
			newETag = FileETag(info)
			// The content is the same, so what is recorded about it still holds.
			CarryChecksum(fullPath, before, info)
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
	if maxBytes > 0 {
		data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > maxBytes {
			return nil, fmt.Errorf("file size exceeds limit %d", maxBytes)
		}
		return data, nil
	}
	return io.ReadAll(f)
}

// WriteFile atomically writes content to relPath using a temporary file and rename.
// The new inode carries the ID of the file it replaces.
func (s *Storage) WriteFile(relPath string, content []byte, ifMatch string) (newETag string, err error) {
	fullPath, before, existed, err := s.prepareWriteFile(relPath, ifMatch)
	if err != nil {
		return "", err
	}
	if grow := int64(len(content)) - before; grow > 0 {
		res, err := s.Reserve(grow)
		if err != nil {
			return "", err
		}
		defer res.Release()
	}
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
		s.noteChurn(fullPath)
		return "", err
	}

	checks := s.buildWriteChecks(relPath, fullPath, ifMatch)
	op := OpAdd
	if existed {
		op = OpChange
	}
	publishedInfo, err := s.publishSaved(tmpPath, fullPath, &id, func(info os.FileInfo) {
		s.recordInfo("", op, fullPath, info)
	}, checks...)
	if err != nil {
		_ = os.Remove(tmpPath)
		s.noteChurn(fullPath)
		return "", err
	}
	s.usageAdded(int64(len(content)))
	s.usageRemoved(before)
	if publishedInfo != nil {
		newETag = FileETag(publishedInfo)
	}
	return newETag, nil
}

func (s *Storage) prepareWriteFile(relPath, ifMatch string) (fullPath string, before int64, existed bool, err error) {
	fullPath, err = s.resolveOutsideLock(relPath)
	if err != nil {
		return "", 0, false, err
	}
	if ifMatch != "" {
		if _, ok := MatchETag(ifMatch, fullPath); !ok {
			return "", 0, false, ErrETagMismatch
		}
	}
	if info, serr := os.Lstat(fullPath); serr == nil {
		if info.IsDir() {
			return "", 0, false, ErrNotAFile
		}
		existed = true
		if info.Mode().IsRegular() {
			before = info.Size()
		}
	}
	return fullPath, before, existed, nil
}

func (s *Storage) buildWriteChecks(relPath, fullPath, ifMatch string) []func() error {
	var checks []func() error
	if IsItemRef(relPath) {
		checks = append(checks, func() error {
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
	if ifMatch != "" {
		checks = append(checks, func() error {
			if _, ok := MatchETag(ifMatch, fullPath); !ok {
				return ErrETagMismatch
			}
			return nil
		})
	}
	return checks
}

// publishSaved renames the flushed temp file over fullPath under the namespace
// lock, records the ID and invokes onPublished atomically under nsMu, and syncs
// the parent directory.
func (s *Storage) publishSaved(tmpPath, fullPath string, id *string, onPublished func(os.FileInfo), verify ...func() error) (os.FileInfo, error) {
	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	for _, check := range verify {
		if err := check(); err != nil {
			return nil, err
		}
	}
	now, err := s.recheckUploadID(tmpPath, fullPath, *id)
	if err != nil {
		return nil, err
	}
	*id = now
	if err := s.rename(tmpPath, fullPath); err != nil {
		return nil, fmt.Errorf("failed to move file into place: %w", err)
	}
	s.idxPlaceAs(fullPath, *id)
	info, _ := s.StatFull(fullPath)
	if info != nil && onPublished != nil {
		onPublished(info)
	}
	return info, SyncDir(filepath.Dir(fullPath))
}

// Search searches for files or directories matching query inside startPath.
func (s *Storage) Search(startPath, query, mode string) ([]FileInfo, error) {
	fullStart, err := s.SafePath(startPath)
	if err != nil {
		return nil, err
	}

	sw := searchWalker{
		s:         s,
		cleanRoot: filepath.Clean(s.rootDir),
		query:     strings.ToLower(query),
		mode:      mode,
		hasIndex:  s.ix() != nil,
	}
	_ = filepath.WalkDir(fullStart, sw.visit)
	if sw.matches == nil {
		return []FileInfo{}, nil
	}
	return sw.matches, nil
}

type searchWalker struct {
	s            *Storage
	cleanRoot    string
	query        string
	mode         string
	hasIndex     bool
	cachedDir    string
	cachedDirIDs *dirIDs
	matches      []FileInfo
}

func (sw *searchWalker) visit(path string, d os.DirEntry, err error) error {
	if err != nil || path == sw.cleanRoot {
		return nil
	}
	name := d.Name()
	isDir := d.IsDir()
	if (isDir && (name == ".trash" || name == ".cache")) || sw.s.IsOSJunk(name) {
		if isDir {
			return filepath.SkipDir
		}
		return nil
	}
	if !isDir && isTempName(name) {
		return nil
	}
	if sw.query != "" && !strings.Contains(strings.ToLower(name), sw.query) {
		return nil
	}
	isSymlink := d.Type()&os.ModeSymlink != 0
	if !isSymlink && !matchesSearchMode(sw.mode, isDir) {
		return nil
	}
	info, ok := sw.statMatch(path, d, isSymlink)
	if !ok {
		return nil
	}
	fi := sw.s.buildFileInfo(path, sw.s.ToRelPath(path), info, false)
	sw.attachIDs(&fi, path, name, info, isSymlink)
	sw.matches = append(sw.matches, fi)
	return nil
}

func matchesSearchMode(mode string, isDir bool) bool {
	if mode == "file" && isDir {
		return false
	}
	if mode == "dir" && !isDir {
		return false
	}
	return true
}

func (sw *searchWalker) statMatch(path string, d os.DirEntry, isSymlink bool) (os.FileInfo, bool) {
	if !isSymlink {
		info, err := d.Info()
		return info, err == nil
	}
	info, err := sw.s.StatFull(path)
	if err != nil || !matchesSearchMode(sw.mode, info.IsDir()) {
		return nil, false
	}
	return info, true
}

func (sw *searchWalker) attachIDs(fi *FileInfo, path, name string, info os.FileInfo, isSymlink bool) {
	if !sw.hasIndex {
		return
	}
	parentDir := filepath.Dir(path)
	if parentDir != sw.cachedDir {
		sw.cachedDir = parentDir
		sw.cachedDirIDs = sw.s.newDirIDs(parentDir)
	}
	if sw.cachedDirIDs != nil {
		fi.ID, fi.ParentID = sw.cachedDirIDs.of(name, info, isSymlink)
	}
}

var zipCopyBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 128<<10)
		return &b
	},
}

func zipMethodForExt(name string) uint16 {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".m4v", ".mkv", ".webm", ".mov", ".avi", ".mp3", ".aac", ".m4a", ".ogg", ".flac",
		".jpg", ".jpeg", ".png", ".gif", ".webp", ".avif", ".heic", ".pdf",
		".zip", ".gz", ".tgz", ".bz2", ".xz", ".zst", ".7z", ".rar", ".br":
		return zip.Store
	default:
		return zip.Deflate
	}
}

func uniqueZipName(seen map[string]int, name string) string {
	n := seen[name]
	seen[name] = n + 1
	if n == 0 {
		return name
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	return fmt.Sprintf("%s (%d)%s", stem, n, ext)
}

// WriteZipArchive creates a zip archive of the requested paths and writes it to w.
// Internal vault directories (.trash, .cache), temp files, OS junk, and escaping symlinks are excluded.
func (s *Storage) WriteZipArchive(w io.Writer, paths []string) (retErr error) {
	zw := zip.NewWriter(w)
	defer func() {
		if err := zw.Close(); err != nil && retErr == nil {
			retErr = err
		}
	}()

	bufPtr := zipCopyBufPool.Get().(*[]byte)
	defer zipCopyBufPool.Put(bufPtr)

	za := zipArchiver{
		s:         s,
		zw:        zw,
		copyBuf:   *bufPtr,
		cleanRoot: filepath.Clean(s.rootDir),
		seenTop:   make(map[string]int, len(paths)),
	}
	for _, relP := range paths {
		if err := za.addRootPath(relP); err != nil {
			return err
		}
	}
	return nil
}

type zipArchiver struct {
	s         *Storage
	zw        *zip.Writer
	copyBuf   []byte
	cleanRoot string
	seenTop   map[string]int
}

func (za *zipArchiver) addRootPath(relP string) error {
	fullP, err := za.s.SafePath(relP)
	if err != nil {
		return nil
	}
	info, err := za.s.StatFull(fullP)
	if err != nil {
		return nil
	}
	if !info.IsDir() {
		return za.writeFileEntry(uniqueZipName(za.seenTop, info.Name()), fullP)
	}

	baseDirName := filepath.Base(fullP)
	if filepath.Clean(fullP) == za.cleanRoot {
		baseDirName = "archive"
	}
	baseDirName = uniqueZipName(za.seenTop, baseDirName)
	return za.walkDir(fullP, baseDirName)
}

func (za *zipArchiver) walkDir(fullP, baseDirName string) error {
	return filepath.WalkDir(fullP, func(curPath string, d os.DirEntry, wErr error) error {
		if wErr != nil {
			return nil
		}
		rel, err := filepath.Rel(fullP, curPath)
		if err != nil || rel == "." {
			return nil
		}
		if za.shouldSkipZipEntry(curPath, d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		fi, err := za.s.StatFull(curPath)
		if err != nil {
			return nil // vanished or symlink outside root
		}
		zipEntryName := filepath.ToSlash(filepath.Join(baseDirName, rel))
		if fi.IsDir() {
			return za.writeDirEntry(zipEntryName, fi)
		}
		return za.writeFileEntry(zipEntryName, curPath)
	})
}

func (za *zipArchiver) shouldSkipZipEntry(curPath, name string) bool {
	if filepath.Dir(curPath) == za.cleanRoot && (name == ".trash" || name == ".cache") {
		return true
	}
	return isTempName(name) || za.s.IsOSJunk(name)
}

func (za *zipArchiver) writeDirEntry(zipEntryName string, fi os.FileInfo) error {
	header, err := zip.FileInfoHeader(fi)
	if err != nil {
		return err
	}
	header.Name = zipEntryName + "/"
	header.Method = zip.Store
	_, err = za.zw.CreateHeader(header)
	return err
}

func (za *zipArchiver) writeFileEntry(entryName, fullPath string) error {
	file, err := za.s.OpenFull(fullPath)
	if err != nil {
		return nil // vanished or symlink escape
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		return nil
	}
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name = entryName
	header.Method = zipMethodForExt(entryName)
	writer, err := za.zw.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.CopyBuffer(writer, file, za.copyBuf)
	return err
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
