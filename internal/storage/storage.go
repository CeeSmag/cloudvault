package storage

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"cloudvault/internal/storage/itemindex"
	"cloudvault/internal/storage/junk"
)

type Storage struct {
	root           *os.Root
	rootDir        string
	trashDir       string
	storageLimitMB int64 // 0 = Max Storage (see quota.go)
	diskReserveMB  int64
	trashTTLDays   int
	trashMu        sync.Mutex
	// nsMu serialises every change to the folder tree that checks something
	// and then acts on it (create, rename, move, copy commit, trash, restore,
	// delete, upload commit). It is held for the check and the act only, never
	// while data is streamed or a tree is copied or deleted (see replace.go and
	// Storage.RemovePermanently); reads never take it. Lock order: nsMu, then trashMu.
	nsMu        sync.Mutex
	use         usage
	journalOpts JournalOptions
	journal     atomic.Pointer[Journal] // see journal_record.go
	lcache      listCache               // see listcache.go
	dirSeq      dirSeqs                 // see dirseq.go
	listReads   atomic.Int64
	snap        snapshots                       // see rescan.go
	idx         atomic.Pointer[itemindex.Index] // item IDs, see itemids.go; nil = off
	idxState    indexState
	idsync      idSyncer     // see itemids_sync.go
	catch       catchupState // see itemids_catchup.go
	activeOps   atomic.Int32
	hooks       atomic.Pointer[TestHooks] // set by tests only, see replace.go
	// rescanAfterRead, set by tests only, runs between a rescan's read of a
	// folder and its comparison with the snapshot.
	rescanAfterRead func()
}

type Options struct {
	RootDir        string
	TrashDir       string
	StorageLimitMB int64
	DiskReserveMB  int64
	TrashTTLDays   int
	IgnoreOSJunk   bool
	// Journal tunes the change journal (zero values: the defaults).
	Journal JournalOptions
}

// New creates and initializes a Storage instance.
func New(opts Options) (*Storage, error) {
	if opts.RootDir == "" {
		return nil, errors.New("storage root directory required")
	}
	cleanRoot := filepath.Clean(opts.RootDir)
	trashDir := opts.TrashDir
	if trashDir == "" {
		trashDir = filepath.Join(cleanRoot, ".trash")
	}
	ttl := opts.TrashTTLDays
	if ttl <= 0 {
		ttl = 30
	}
	if err := os.MkdirAll(cleanRoot, 0755); err != nil {
		return nil, fmt.Errorf("failed to create storage root: %w", err)
	}
	if err := os.MkdirAll(trashDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create trash dir: %w", err)
	}
	root, err := os.OpenRoot(cleanRoot)
	if err != nil {
		return nil, fmt.Errorf("failed to open storage root: %w", err)
	}
	junk.SetIgnoreOSJunk(opts.IgnoreOSJunk)

	st := &Storage{
		root:           root,
		rootDir:        cleanRoot,
		trashDir:       filepath.Clean(trashDir),
		storageLimitMB: opts.StorageLimitMB,
		diskReserveMB:  opts.DiskReserveMB,
		trashTTLDays:   ttl,
		journalOpts:    opts.Journal,
	}
	st.use.dirty = make(chan struct{}, 1)
	st.journal.Store(NewJournal(opts.Journal))
	return st, nil
}

// Root returns the kernel-confined *os.Root handle for the storage directory.
func (s *Storage) Root() *os.Root {
	return s.root
}

// Close closes the underlying *os.Root file descriptor if open.
func (s *Storage) Close() error {
	if s.root != nil {
		return s.root.Close()
	}
	return nil
}

func (s *Storage) RootDir() string {
	return s.rootDir
}

func (s *Storage) TrashDir() string {
	return s.trashDir
}

func (s *Storage) SafePath(relPath string) (string, error) {
	return safePathWithRoot(s.root, s.rootDir, relPath)
}

func (s *Storage) ItemExists(relPath string) bool {
	full, err := s.SafePath(relPath)
	if err != nil {
		return false
	}
	_, err = s.StatFull(full)
	return err == nil
}

func (s *Storage) ToRelPath(fullPath string) string {
	return ToRelPath(s.rootDir, fullPath)
}

func (s *Storage) SetIgnoreOSJunk(v bool) {
	junk.SetIgnoreOSJunk(v)
}

func (s *Storage) GetIgnoreOSJunk() bool {
	return junk.GetIgnoreOSJunk()
}

// ResolveMimeType determines the MIME type from a file name or extension.
func ResolveMimeType(filename string) string {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mkv":
		return "video/x-matroska"
	case ".mov":
		return "video/quicktime"
	case ".ogv", ".ogg":
		return "video/ogg"
	case ".oga":
		return "audio/ogg"
	case ".avi":
		return "video/x-msvideo"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".flac":
		return "audio/flac"
	case ".aac":
		return "audio/aac"
	case ".m4a":
		return "audio/mp4"
	case ".pdf":
		return "application/pdf"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	case ".txt":
		return "text/plain; charset=utf-8"
	case ".md":
		return "text/markdown; charset=utf-8"
	case ".json":
		return "application/json"
	case ".csv":
		return "text/csv; charset=utf-8"
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js":
		return "application/javascript; charset=utf-8"
	}
	if t := mime.TypeByExtension(ext); t != "" {
		return t
	}
	return "application/octet-stream"
}

// GetFileInfo fetches metadata for an item given its relative path.
func (s *Storage) GetFileInfo(relPath string, includeItemCount ...bool) (FileInfo, error) {
	fullPath, err := s.SafePath(relPath)
	if err != nil {
		return FileInfo{}, err
	}
	withCount := false
	if len(includeItemCount) > 0 {
		withCount = includeItemCount[0]
	}
	fi, err := s.GetFileInfoFromFull(fullPath, relPath, withCount)
	if err != nil {
		return fi, err
	}
	if x := s.ix(); x != nil {
		ref := s.refAt(x, fullPath)
		fi.ID, fi.ParentID = ref.ID, ref.ParentID
	}
	return fi, nil
}

// GetFileInfoFromFull fetches metadata for an item given both its absolute and relative paths.
func (s *Storage) GetFileInfoFromFull(fullPath, relPath string, includeItemCount bool) (FileInfo, error) {
	fi, _, err := s.fileInfoFull(fullPath, relPath, includeItemCount)
	return fi, err
}

// fileInfoFull is GetFileInfoFromFull that also returns the os.FileInfo it
// read, for the callers that need the inode as well. The result has no IDs.
func (s *Storage) fileInfoFull(fullPath, relPath string, includeItemCount bool) (FileInfo, os.FileInfo, error) {
	info, err := os.Stat(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return FileInfo{}, nil, ErrNotFound
		}
		if os.IsPermission(err) {
			return FileInfo{}, nil, ErrPermission
		}
		return FileInfo{}, nil, err
	}

	createdAt := GetFileBirthtime(fullPath, info)
	modifiedAt := info.ModTime().UnixMilli()
	permStr := fmt.Sprintf("%s (%04o)", info.Mode().String(), info.Mode().Perm())

	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		modifiedAt = time.Unix(stat.Mtim.Sec, stat.Mtim.Nsec).UnixMilli()
	}

	var mimeType string
	if info.IsDir() {
		mimeType = "inode/directory"
	} else {
		mimeType = ResolveMimeType(info.Name())
	}

	itemCount := 0
	dirETag := ""
	if info.IsDir() {
		dirETag = fmt.Sprintf("\"dir-%x-%d\"", info.ModTime().UnixNano(), info.Size())
		if includeItemCount {
			if entries, err := os.ReadDir(fullPath); err == nil {
				for _, e := range entries {
					if e.Name() != ".trash" && e.Name() != ".cache" && !junk.IsOSJunk(e.Name()) {
						itemCount++
					}
				}
			}
		}
	}

	etag := ""
	if !info.IsDir() {
		etag = FileETag(info)
	}

	name := info.Name()
	if relPath == "/" {
		name = "Home"
	}

	return FileInfo{
		Name:        name,
		Path:        relPath,
		IsDir:       info.IsDir(),
		IsDirCamel:  info.IsDir(),
		SizeBytes:   info.Size(),
		Size:        info.Size(),
		MimeType:    mimeType,
		MimeTypeAlt: mimeType,
		CreatedAt:   createdAt,
		CreateTime:  createdAt,
		ModifiedAt:  modifiedAt,
		ModTime:     modifiedAt,
		Permissions: permStr,
		ItemCount:   itemCount,
		ETag:        etag,
		DirETag:     dirETag,
	}, info, nil
}

// ListDir lists items inside relPath, with optional item counts, cursor pagination, and strong ETag calculation.
func (s *Storage) ListDir(relPath string, includeItemCount bool, cursor string, limit int) (result []FileInfo, nextCursor string, etag string, err error) {
	fullPath, err := s.SafePath(relPath)
	if err != nil {
		return nil, "", "", err
	}

	// What the cache may store has to be at least as old as this point: an
	// invalidation after it means the folder changed while it was read.
	cacheGen := s.lcache.generation()
	snapGen := s.snap.generation()
	_, seq := s.Journal().State()

	dirInfo, err := os.Stat(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, "", "", ErrNotFound
		}
		if os.IsPermission(err) {
			return nil, "", "", ErrPermission
		}
		return nil, "", "", err
	}
	if !dirInfo.IsDir() {
		return nil, "", "", fmt.Errorf("%w: path is not a directory", ErrInvalidPath)
	}

	s.listReads.Add(1)
	entries, err := os.ReadDir(fullPath)
	if err != nil {
		return nil, "", "", err
	}

	ids := s.newDirIDs(fullPath) // one query for the whole folder, nil while IDs are off
	cleanRoot := filepath.Clean(s.rootDir)
	for _, entry := range entries {
		if fullPath == cleanRoot && (entry.Name() == ".trash" || entry.Name() == ".cache") {
			continue
		}
		if isTempName(entry.Name()) {
			continue
		}
		if junk.IsOSJunk(entry.Name()) {
			continue
		}

		childFullPath := filepath.Join(fullPath, entry.Name())
		childRelPath := filepath.ToSlash(filepath.Join(relPath, entry.Name()))
		if !strings.HasPrefix(childRelPath, "/") {
			childRelPath = "/" + childRelPath
		}

		fi, st, err := s.fileInfoFull(childFullPath, childRelPath, includeItemCount)
		if err == nil {
			fi.ID, fi.ParentID = ids.of(entry.Name(), st, isSymlink(entry))
			result = append(result, fi)
		}
	}

	if result == nil {
		result = []FileInfo{}
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].Name < result[j].Name
	})
	// the whole folder is what the clients now know, whatever page they asked for
	s.observeListing(cleanListPath(relPath), result, snapGen)

	if cursor != "" {
		filtered := make([]FileInfo, 0, len(result))
		for _, item := range result {
			if item.Name > cursor {
				filtered = append(filtered, item)
			}
		}
		result = filtered
	}

	if limit > 0 && len(result) > limit {
		nextCursor = result[limit-1].Name
		result = result[:limit]
	}

	h := sha256.New()
	fmt.Fprintf(h, "dir:%d:%d\n", dirInfo.Size(), dirInfo.ModTime().UnixNano())
	for _, item := range result {
		fmt.Fprintf(h, "%s:%t:%d:%d\n", item.Name, item.IsDir, item.SizeBytes, item.ModifiedAt)
		if item.ID != "" {
			// an item's ID and folder are part of what the listing says, so a
			// listing that differs only in them must not be answered 304
			fmt.Fprintf(h, "id:%s:%s\n", item.ID, item.ParentID)
		}
	}
	etag = fmt.Sprintf("\"%x\"", h.Sum(nil)[:16])

	if now := s.lcache.clock(); now.Sub(dirInfo.ModTime()) >= listRacyWindow {
		s.lcache.put(cleanListPath(relPath), listVariant{includeItemCount, cursor, limit}, listEntry{
			etag: etag, nextCursor: nextCursor, seq: seq, at: now,
			dirSize: dirInfo.Size(), dirMtimeNs: dirInfo.ModTime().UnixNano(),
		}, cacheGen)
	}
	return result, nextCursor, etag, nil
}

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

// Copy copies a single file or directory from srcRel to destRel.
//
// If the destination (destRel, or the item of that name inside it when destRel
// is a folder) is a file and the source is a file, the copy replaces it: the
// copy is written next to it first and renamed over it, and the old file goes
// to the trash (replacedTrashID). Any other existing destination, such as a
// folder, answers ErrDestinationExists and nothing changes: merging a folder
// into another would overwrite the files inside without a trash item each.
func (s *Storage) Copy(ctx context.Context, srcRel, destRel, ifMatch string) (newETag, replacedTrashID string, err error) {
	plan := func() (srcPath, finalDest string, err error) {
		if srcPath, err = s.resolveLocked(srcRel); err != nil {
			return "", "", err
		}
		if ifMatch != "" {
			if _, ok := MatchETag(ifMatch, srcPath); !ok {
				return "", "", ErrETagMismatch
			}
		}
		destPath, err := s.resolveLocked(destRel)
		if err != nil {
			return "", "", err
		}
		finalDest = destPath
		if fi, err := os.Stat(destPath); err == nil && fi.IsDir() {
			finalDest = filepath.Join(destPath, filepath.Base(srcPath))
		}
		return srcPath, finalDest, nil
	}
	replaced, finalDest, err := s.copyOnto(OriginFrom(ctx), plan) // records the copy
	if err != nil {
		return "", "", err
	}
	s.noteResult(ctx, finalDest)
	if info, err := os.Stat(finalDest); err == nil && !info.IsDir() {
		newETag = FileETag(info)
	}
	if replaced != nil {
		replacedTrashID = replaced.ID
	}
	return newETag, replacedTrashID, nil
}

// copyPlan works out, under the namespace lock, what a copy copies and where it
// goes: the source path and the final path of the copy. The paths are found in
// the same critical section as the checks that follow, so an item addressed by
// its ID cannot have moved in between.
type copyPlan func() (srcPath, finalDest string, err error)

// copyOnto copies the source of plan to its destination (see Copy for what an
// existing destination does) and returns the trash item of the file it replaced
// and the final path of the copy.
//
// The data is copied to a hidden temp name next to the destination without
// holding the namespace lock (a big copy must not block every other change),
// and then published with one rename under the lock, so the copy appears whole
// or not at all. The destination is checked before the copy starts, so that a
// refused copy does not first spend minutes copying, and again at the commit.
// The paths are fixed when the copy starts: a folder renamed while a big copy
// runs makes it fail at the commit rather than land somewhere else.
func (s *Storage) copyOnto(origin string, plan copyPlan) (replaced *TrashItem, finalDest string, err error) {
	srcPath, finalDest, srcInfo, err := s.prepareCopy(origin, plan)
	if err != nil {
		return nil, "", err
	}

	tmpPath := filepath.Join(filepath.Dir(finalDest), writeTempPrefix+"copy-"+randomHex(8))
	if err := s.copyCounted(srcPath, tmpPath); err != nil {
		_ = os.RemoveAll(tmpPath) // what the failed copy made
		s.UsageChanged()
		s.noteChurn(tmpPath)
		return nil, "", err
	}

	if srcInfo.IsDir() {
		// File data was flushed as it was written; flush the folders of the tree
		// before it becomes visible.
		if err := s.syncTree(tmpPath); err != nil {
			_ = os.RemoveAll(tmpPath)
			s.UsageChanged()
			return nil, "", err
		}
	}
	// The copy has IDs of its own all the way down (copyTree gave them to every
	// file and folder as it made them); their rows are written once it is in place.
	rootID, below := s.idxReadTree(tmpPath)

	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	var old os.FileInfo
	replaced, old, err = s.commitCopy(tmpPath, finalDest, srcInfo, rootID)
	if err != nil {
		_ = os.RemoveAll(tmpPath)
		s.UsageChanged()
		s.noteChurn(tmpPath)
		return nil, "", err
	}
	s.idxPutTree(below)
	if replaced != nil {
		// the file it replaced is in the trash with its own ID: the feed says
		// so before it says the new file is there
		s.recordRemovedRef(origin, finalDest, old, s.refOf(replaced.ItemID, finalDest, false))
	}
	s.record(origin, OpAdd, finalDest)
	dirs := []string{filepath.Dir(finalDest)}
	if replaced != nil {
		dirs = append(dirs, s.trashDir)
	}
	if err := s.syncDirs(dirs...); err != nil {
		return nil, "", err
	}
	return replaced, finalDest, nil
}

// prepareCopy runs the plan and refuses a copy that cannot succeed before any
// data is copied, and makes the missing folders above a copied folder
// (journaled).
func (s *Storage) prepareCopy(origin string, plan copyPlan) (srcPath, finalDest string, srcInfo os.FileInfo, err error) {
	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	if srcPath, finalDest, err = plan(); err != nil {
		return "", "", nil, err
	}
	if srcInfo, err = os.Stat(srcPath); err != nil {
		return "", "", nil, err
	}
	if old, err := os.Lstat(finalDest); err == nil {
		if filepath.Clean(srcPath) == filepath.Clean(finalDest) {
			return "", "", nil, ErrCopyIntoSelf
		}
		if !old.Mode().IsRegular() || !srcInfo.Mode().IsRegular() {
			return "", "", nil, ErrDestinationExists
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", "", nil, err
	}
	if srcInfo.IsDir() {
		if err := s.mkdirAll(origin, filepath.Dir(finalDest), 0755); err != nil {
			return "", "", nil, err
		}
	}
	return srcPath, finalDest, srcInfo, nil // a file copy into a missing folder fails when the temp file is made
}

// commitCopy publishes the finished copy at tmpPath as finalDest. The caller
// holds nsMu. A file over a file replaces it (the old one goes to the trash);
// anything else already at finalDest is ErrDestinationExists.
func (s *Storage) commitCopy(tmpPath, finalDest string, srcInfo os.FileInfo, rootID string) (*TrashItem, os.FileInfo, error) {
	old, err := os.Lstat(finalDest)
	switch {
	case err == nil:
		if !old.Mode().IsRegular() || !srcInfo.Mode().IsRegular() {
			return nil, nil, ErrDestinationExists
		}
		return s.moveReplacing(tmpPath, finalDest, true, rootID)
	case errors.Is(err, fs.ErrNotExist):
		if err := s.renameNoReplace(tmpPath, finalDest); err != nil {
			return nil, nil, err
		}
		s.idxPlaceAs(finalDest, rootID)
		return nil, nil, nil
	}
	return nil, nil, err
}

// CopyMultiple copies multiple relative paths into destRel. Items that
// cannot be copied are skipped and named in failed (code destination_exists
// when the destination is a folder or the item is a folder over a file; a file
// over a file replaces it like Copy does, with the old file in the trash, and
// is named in replaced by its path), except when there is no room: then it
// stops and says so (ErrStorageFull or ErrReserveExhausted).
func (s *Storage) CopyMultiple(ctx context.Context, srcPaths []string, destRel string) (failed []FailedCutItem, replaced map[string]string, err error) {
	if !IsItemRef(destRel) {
		if _, err := s.SafePath(destRel); err != nil {
			return nil, nil, err
		}
	}
	failed = []FailedCutItem{}
	replaced = map[string]string{}
	for _, p := range srcPaths {
		if !IsItemRef(p) {
			if _, err := s.SafePath(p); err != nil {
				failed = append(failed, failedItem(p, "Invalid source path", "invalid_path"))
				continue
			}
		}
		plan := func() (string, string, error) {
			srcPath, err := s.resolveLocked(p)
			if err != nil {
				return "", "", err
			}
			destPath, err := s.resolveLocked(destRel)
			if err != nil {
				return "", "", err
			}
			return srcPath, filepath.Join(destPath, filepath.Base(srcPath)), nil
		}
		item, finalDest, err := s.copyOnto(OriginFrom(ctx), plan) // records the copy
		if err == nil {
			s.noteResult(ctx, finalDest)
			noteResultFor(ctx, p)
			if item != nil {
				replaced[p] = item.ID
			}
			continue
		}
		if errors.Is(err, ErrStorageFull) || errors.Is(err, ErrReserveExhausted) {
			return failed, replaced, err
		}
		code := "copy_failed"
		switch {
		case errors.Is(err, ErrDestinationExists):
			code = "destination_exists"
		case errors.Is(err, ErrNotFound) && IsItemRef(p):
			code = "not_found"
		default:
			if c, _, ok := IDErrorCode(err); ok {
				code = c
			}
		}
		failed = append(failed, failedItem(p, "Item could not be copied", code))
	}
	return failed, replaced, nil
}

// copyCounted copies like CopyInternal, after making sure the copy fits:
// it adds bytes to the storage folder, unlike a move.
func (s *Storage) copyCounted(srcPath, destPath string) error {
	res, err := s.Reserve(treeSize(srcPath))
	if err != nil {
		return err
	}
	defer res.Release()
	return s.copyTree(srcPath, destPath, res, idsFresh)
}

// treeSize adds up the regular files under path (or path itself).
func treeSize(path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

// CopyInternal copies a file or directory tree from srcPath to destPath
// preserving modes and timestamps. It is how a move between file systems
// works, so it does not count against the storage limit (see copyCounted).
func (s *Storage) CopyInternal(srcPath, destPath string) error {
	return s.copyTree(srcPath, destPath, nil, idsCarry)
}

// idMode says what a copy does about item IDs.
type idMode int

const (
	// idsFresh: the copy is a new item: every file and folder gets a NEW ID,
	// set as it is made (before its data is flushed).
	idsFresh idMode = iota
	// idsCarry: the copy is a move across file systems: every file and folder
	// keeps the ID it had.
	idsCarry
)

// copyTree copies srcPath to destPath, counting what it writes on res (nil:
// not counted). A file it could not finish is removed. ids says what the
// copies do about item IDs.
func (s *Storage) copyTree(srcPath, destPath string, res *Reservation, ids idMode) error {
	cleanSrc := filepath.Clean(srcPath)
	cleanDest := filepath.Clean(destPath)

	if cleanDest == cleanSrc || strings.HasPrefix(cleanDest, cleanSrc+string(filepath.Separator)) {
		return ErrCopyIntoSelf
	}

	tagDst := func(src, dst string) {
		if ids == idsCarry {
			s.carryID(src, dst)
		} else {
			s.idxTagFresh(dst)
		}
	}
	copySingleFile := func(src, dst string, mode os.FileMode, mtime time.Time) error {
		var (
			srcF *os.File
			err  error
		)
		if IsWithin(filepath.Clean(src), s.rootDir) {
			srcF, err = s.OpenFull(src)
		} else {
			srcF, err = os.Open(src)
		}
		if err != nil {
			return err
		}
		defer srcF.Close()

		var replaced int64
		if old, err := os.Lstat(dst); err == nil && old.Mode().IsRegular() {
			replaced = old.Size()
		}
		dstF, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return err
		}
		defer dstF.Close()
		tagDst(src, dst)
		if res != nil {
			s.usageRemoved(replaced)
		}

		if _, err := io.Copy(GuardedWriter{W: dstF, G: res}, srcF); err != nil {
			_ = os.Remove(dst)
			if res != nil {
				// What was written is gone again.
				s.UsageChanged()
			}
			return err
		}
		if err := dstF.Sync(); err != nil {
			return fmt.Errorf("failed to sync copied file: %w", err)
		}
		_ = os.Chmod(dst, mode)
		_ = os.Chtimes(dst, mtime, mtime)
		SetFileCreatedAttr(dst, time.Now().UnixMilli())
		return nil
	}

	srcInfo, err := os.Stat(srcPath)
	if err != nil {
		return err
	}

	if !srcInfo.IsDir() {
		targetDst := destPath
		if dstInfo, err := os.Stat(destPath); err == nil && dstInfo.IsDir() {
			targetDst = filepath.Join(destPath, filepath.Base(srcPath))
		}
		return copySingleFile(srcPath, targetDst, srcInfo.Mode(), srcInfo.ModTime())
	}

	return filepath.Walk(srcPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcPath, path)
		if err != nil {
			return err
		}
		d := filepath.Join(destPath, rel)

		if info.IsDir() {
			if err := os.MkdirAll(d, info.Mode()); err != nil {
				return err
			}
			tagDst(path, d)
			return nil
		}
		return copySingleFile(path, d, info.Mode(), info.ModTime())
	})
}

// Cut moves a single item from srcRel to destRel. An existing destination is
// ErrDestinationExists unless overwrite is set; then it is moved to the trash
// first (see moveReplacing) and replacedTrashID names that trash item.
func (s *Storage) Cut(ctx context.Context, srcRel, destRel string, overwrite bool, ifMatch string) (newETag, replacedTrashID string, err error) {
	return s.moveOne(ctx, srcRel, destRel, false, overwrite, ifMatch)
}

// moveOne is one Cut under the namespace lock: the checks (source exists,
// If-Match, what the destination is) and the move happen with no other change
// to the folder tree in between. With intoFolder the destination is always a
// folder the item is moved into, otherwise only when it is an existing folder.
func (s *Storage) moveOne(ctx context.Context, srcRel, destRel string, intoFolder, overwrite bool, ifMatch string) (newETag, replacedTrashID string, err error) {
	origin := OriginFrom(ctx)
	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	srcPath, err := s.resolveLocked(srcRel)
	if err != nil {
		return "", "", err
	}
	destPath, err := s.resolveLocked(destRel)
	if err != nil {
		return "", "", err
	}
	if _, err := os.Stat(srcPath); err != nil {
		if os.IsNotExist(err) {
			return "", "", ErrNotFound
		}
		if os.IsPermission(err) {
			return "", "", ErrPermission
		}
		return "", "", err
	}
	if ifMatch != "" {
		if _, ok := MatchETag(ifMatch, srcPath); !ok {
			return "", "", ErrETagMismatch
		}
	}

	if err := s.checkDirSeq(ctx, srcPath); err != nil {
		return "", "", err
	}

	finalDest := destPath
	if intoFolder {
		finalDest = filepath.Join(destPath, filepath.Base(srcPath))
	} else if fi, err := os.Stat(destPath); err == nil && fi.IsDir() {
		finalDest = filepath.Join(destPath, filepath.Base(srcPath))
	}
	replaced, old, err := s.moveReplacing(srcPath, finalDest, overwrite, s.idBefore(srcPath))
	if err != nil {
		return "", "", err
	}
	if replaced != nil {
		// the replaced item is in the trash with its own ID
		s.recordRemovedRef(origin, finalDest, old, s.refOf(replaced.ItemID, finalDest, false))
		replacedTrashID = replaced.ID
	}
	s.recordRename(origin, srcPath, finalDest)
	s.noteResult(ctx, finalDest)

	dirs := []string{filepath.Dir(srcPath), filepath.Dir(finalDest)}
	if replaced != nil {
		dirs = append(dirs, s.trashDir)
	}
	if err := s.syncDirs(dirs...); err != nil {
		return "", "", err
	}
	if info, err := os.Stat(finalDest); err == nil && !info.IsDir() {
		newETag = FileETag(info)
	}
	return newETag, replacedTrashID, nil
}

type FailedCutItem struct {
	Path string `json:"path,omitempty"`
	// ID names the item when the request named it by its ID (`ops-by-id`).
	ID    string `json:"id,omitempty"`
	Error string `json:"error"`
	Code  string `json:"code"`
}

// failedItem is a FailedCutItem for the item the request called p: a path, or
// an ID reference (reported by its ID, never as the internal reference).
func failedItem(p, msg, code string) FailedCutItem {
	if kind, id, _, ok := parseItemRef(p); ok && kind == refItem {
		return FailedCutItem{ID: id, Error: msg, Code: code}
	}
	return FailedCutItem{Path: p, Error: msg, Code: code}
}

// CutMultiple moves multiple items into the folder destRel. replaced maps the
// path of each moved item to the trash id of the destination it replaced
// (overwrite). Each item is moved under the namespace lock on its own.
func (s *Storage) CutMultiple(ctx context.Context, srcPaths []string, destRel string, overwrite bool) (moved []string, failed []FailedCutItem, replaced map[string]string) {
	if !IsItemRef(destRel) {
		if _, err := s.SafePath(destRel); err != nil {
			for _, p := range srcPaths {
				failed = append(failed, failedItem(p, err.Error(), "invalid_path"))
			}
			return nil, failed, nil
		}
	}

	moved = []string{}
	failed = []FailedCutItem{}
	replaced = map[string]string{}

	for _, p := range srcPaths {
		if !IsItemRef(p) {
			if _, err := s.SafePath(p); err != nil {
				failed = append(failed, failedItem(p, "Invalid source path", "invalid_path"))
				continue
			}
		}
		_, replacedID, err := s.moveOne(ctx, p, destRel, true, overwrite, "")
		switch {
		case err == nil:
			noteResultFor(ctx, p)
			if replacedID != "" {
				replaced[p] = replacedID
			}
			moved = append(moved, p)
		case errors.Is(err, ErrNotFound):
			failed = append(failed, failedItem(p, "Source item not found", "not_found"))
		case errors.Is(err, ErrPermission):
			failed = append(failed, failedItem(p, "Permission denied", "permission_denied"))
		case errors.Is(err, ErrDestinationExists):
			failed = append(failed, failedItem(p, "Destination item already exists", "destination_exists"))
		default:
			if code, msg, ok := IDErrorCode(err); ok {
				failed = append(failed, failedItem(p, msg, code))
				continue
			}
			failed = append(failed, failedItem(p, "Item could not be moved", "move_failed"))
		}
	}
	return moved, failed, replaced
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
