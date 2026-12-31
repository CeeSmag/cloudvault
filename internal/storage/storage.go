package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"cloudvault/internal/storage/itemindex"
	"cloudvault/internal/storage/junk"
	"golang.org/x/sys/unix"
)

type Storage struct {
	root           *os.Root
	rootDir        string
	realRoot       string
	trashDir       string
	storageLimitMB atomic.Int64 // 0 = Max Storage (see quota.go)
	diskReserveMB  atomic.Int64
	trashDays      atomic.Int64 // see SetTrashDays
	junkFilter     junk.Filter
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
	uploads     uploadRegistry
	hooks       atomic.Pointer[TestHooks] // set by tests only, see replace.go
	// rescanAfterRead, set by tests only, runs between a rescan's read of a
	// folder and its comparison with the snapshot.
	rescanAfterRead func()

	logInfo  func(format string, args ...any)
	logWarn  func(format string, args ...any)
	logDebug func(format string, args ...any)
}

type Options struct {
	RootDir        string
	TrashDir       string
	StorageLimitMB int64
	DiskReserveMB  int64
	TrashTTLDays   int
	IgnoreOSJunk   bool
	// Served is asked before anything is made: New returns ErrFolderGone for a
	// folder that it knows and that is gone.
	Served Served
	// Journal tunes the change journal (zero values: the defaults).
	Journal JournalOptions
	// Optional injected loggers (inner domain never imports internal/diag).
	LogInfo  func(format string, args ...any)
	LogWarn  func(format string, args ...any)
	LogDebug func(format string, args ...any)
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
	if err := opts.Served.Check(cleanRoot); err != nil {
		return nil, err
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

	realRoot, rErr := filepath.EvalSymlinks(cleanRoot)
	if rErr != nil {
		realRoot = cleanRoot
	}
	st := &Storage{
		root:        root,
		rootDir:     cleanRoot,
		realRoot:    filepath.Clean(realRoot),
		trashDir:    filepath.Clean(trashDir),
		journalOpts: opts.Journal,
		logInfo:     opts.LogInfo,
		logWarn:     opts.LogWarn,
		logDebug:    opts.LogDebug,
	}
	st.storageLimitMB.Store(opts.StorageLimitMB)
	st.diskReserveMB.Store(opts.DiskReserveMB)
	st.SetTrashDays(opts.TrashTTLDays)
	st.junkFilter.SetEnabled(opts.IgnoreOSJunk)
	st.use.dirty = make(chan struct{}, 1)
	st.uploads.init()
	st.journal.Store(NewJournal(opts.Journal))
	return st, nil
}

func (s *Storage) emitInfo(format string, args ...any) {
	if s.logInfo != nil {
		s.logInfo(format, args...)
		return
	}
	log.Printf(format, args...)
}

func (s *Storage) emitWarn(format string, args ...any) {
	if s.logWarn != nil {
		s.logWarn(format, args...)
		return
	}
	log.Printf("Warning: "+format, args...)
}

func (s *Storage) emitDebug(format string, args ...any) {
	if s.logDebug != nil {
		s.logDebug(format, args...)
	}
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
	return safePathWithRoot(s.root, s.rootDir, s.realRoot, relPath)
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
	s.junkFilter.SetEnabled(v)
}

func (s *Storage) GetIgnoreOSJunk() bool {
	return s.junkFilter.Enabled()
}

// IsOSJunk reports whether name is filtered as OS metadata junk for this vault.
func (s *Storage) IsOSJunk(name string) bool {
	return s.junkFilter.IsOSJunk(name)
}

var mimeByExt = map[string]string{
	".mp4":  "video/mp4",
	".m4v":  "video/mp4",
	".webm": "video/webm",
	".mkv":  "video/x-matroska",
	".mov":  "video/quicktime",
	".ogv":  "video/ogg",
	".ogg":  "video/ogg",
	".oga":  "audio/ogg",
	".avi":  "video/x-msvideo",
	".mp3":  "audio/mpeg",
	".wav":  "audio/wav",
	".flac": "audio/flac",
	".aac":  "audio/aac",
	".m4a":  "audio/mp4",
	".pdf":  "application/pdf",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".gif":  "image/gif",
	".webp": "image/webp",
	".svg":  "image/svg+xml",
	".txt":  "text/plain; charset=utf-8",
	".md":   "text/markdown; charset=utf-8",
	".json": "application/json",
	".csv":  "text/csv; charset=utf-8",
	".html": "text/html; charset=utf-8",
	".htm":  "text/html; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".js":   "application/javascript; charset=utf-8",
}

// ResolveMimeType determines the MIME type from a file name or extension.
func ResolveMimeType(filename string) string {
	ext := strings.ToLower(filepath.Ext(filename))
	if t, ok := mimeByExt[ext]; ok {
		return t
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
	info, err := s.StatFull(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return FileInfo{}, nil, ErrNotFound
		}
		if os.IsPermission(err) {
			return FileInfo{}, nil, ErrPermission
		}
		return FileInfo{}, nil, err
	}
	return s.buildFileInfo(fullPath, relPath, info, includeItemCount), info, nil
}

func (s *Storage) buildFileInfo(fullPath, relPath string, info os.FileInfo, includeItemCount bool) FileInfo {
	createdAt := GetFileBirthtime(fullPath, info)
	modifiedAt := info.ModTime().UnixMilli()
	permStr := formatFilePerm(info.Mode())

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
		dirETag = formatDirETag(info.ModTime().UnixNano(), info.Size())
		if includeItemCount {
			if entries, err := os.ReadDir(fullPath); err == nil {
				for _, e := range entries {
					if e.Name() != ".trash" && e.Name() != ".cache" && !s.IsOSJunk(e.Name()) {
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
	}
}

// ListDir lists items inside relPath, with optional item counts, cursor pagination, and strong ETag calculation.
func (s *Storage) ListDir(relPath string, includeItemCount bool, cursor string, limit int) (result []FileInfo, nextCursor string, etag string, err error) {
	fullPath, dirInfo, err := s.openDirForList(relPath)
	if err != nil {
		return nil, "", "", err
	}

	cacheGen := s.lcache.generation()
	snapGen := s.snap.generation()
	_, seq := s.Journal().State()

	s.listReads.Add(1)
	result, err = s.readSortedDirItems(fullPath, relPath, includeItemCount)
	if err != nil {
		return nil, "", "", err
	}

	// the whole folder is what the clients now know, whatever page they asked for
	s.observeListing(cleanListPath(relPath), result, snapGen)

	result, nextCursor = paginateFileInfos(result, cursor, limit)
	etag = computeListingETag(dirInfo, result)

	if now := s.lcache.clock(); now.Sub(dirInfo.ModTime()) >= listRacyWindow {
		s.lcache.put(cleanListPath(relPath), listVariant{includeItemCount, cursor, limit}, listEntry{
			etag: etag, nextCursor: nextCursor, seq: seq, at: now,
			dirSize: dirInfo.Size(), dirMtimeNs: dirInfo.ModTime().UnixNano(),
		}, cacheGen)
	}
	return result, nextCursor, etag, nil
}

func (s *Storage) openDirForList(relPath string) (string, os.FileInfo, error) {
	fullPath, err := s.SafePath(relPath)
	if err != nil {
		return "", nil, err
	}
	dirInfo, err := s.StatFull(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil, ErrNotFound
		}
		if os.IsPermission(err) {
			return "", nil, ErrPermission
		}
		return "", nil, err
	}
	if !dirInfo.IsDir() {
		return "", nil, fmt.Errorf("%w: path is not a directory", ErrInvalidPath)
	}
	return fullPath, dirInfo, nil
}

func (s *Storage) readSortedDirItems(fullPath, relPath string, includeItemCount bool) ([]FileInfo, error) {
	dirFile, err := s.OpenFull(fullPath)
	if err != nil {
		return nil, err
	}
	entries, readErr := dirFile.ReadDir(-1)
	if readErr != nil {
		_ = dirFile.Close()
		return nil, readErr
	}
	dirfd := int(dirFile.Fd())
	defer dirFile.Close()

	slices.SortFunc(entries, func(a, b fs.DirEntry) int {
		return strings.Compare(a.Name(), b.Name())
	})

	ids := s.newDirIDs(fullPath)
	isRootDir := fullPath == s.rootDir
	relPrefix := normalizeRelPrefix(relPath)
	result := make([]FileInfo, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if s.shouldSkipEntry(isRootDir, name) {
			continue
		}
		fi, ok := s.readDirEntryInfo(dirfd, fullPath, relPrefix, name, isSymlink(entry), includeItemCount, ids)
		if ok {
			result = append(result, fi)
		}
	}
	return result, nil
}

func normalizeRelPrefix(relPath string) string {
	if !strings.HasPrefix(relPath, "/") {
		relPath = "/" + relPath
	}
	if relPath != "/" && !strings.HasSuffix(relPath, "/") {
		relPath += "/"
	}
	return relPath
}

func (s *Storage) shouldSkipEntry(isRootDir bool, name string) bool {
	return (isRootDir && (name == ".trash" || name == ".cache")) || isTempName(name) || s.IsOSJunk(name)
}

func (s *Storage) readDirEntryInfo(dirfd int, fullPath, relPrefix, name string, sym, includeItemCount bool, ids *dirIDs) (FileInfo, bool) {
	childFullPath := fullPath + string(filepath.Separator) + name
	childRelPath := relPrefix + name
	var (
		fi  FileInfo
		st  os.FileInfo
		err error
	)
	if !sym {
		fi, st, err = s.fileInfoStatx(dirfd, name, childFullPath, childRelPath, includeItemCount, ids != nil)
	} else {
		fi, st, err = s.fileInfoFull(childFullPath, childRelPath, includeItemCount)
	}
	if err != nil {
		return FileInfo{}, false
	}
	if ids != nil {
		fi.ID, fi.ParentID = ids.of(name, st, sym)
	}
	return fi, true
}

func paginateFileInfos(result []FileInfo, cursor string, limit int) ([]FileInfo, string) {
	if cursor != "" {
		idx := sort.Search(len(result), func(i int) bool {
			return result[i].Name > cursor
		})
		result = result[idx:]
	}
	if limit > 0 && len(result) > limit {
		return result[:limit], result[limit-1].Name
	}
	return result, ""
}

func computeListingETag(dirInfo os.FileInfo, result []FileInfo) string {
	h := sha256.New()
	var buf [256]byte
	b := append(buf[:0], "dir:"...)
	b = strconv.AppendInt(b, dirInfo.Size(), 10)
	b = append(b, ':')
	b = strconv.AppendInt(b, dirInfo.ModTime().UnixNano(), 10)
	b = append(b, '\n')
	h.Write(b)
	for i := range result {
		item := &result[i]
		b = append(buf[:0], item.Name...)
		b = append(b, ':')
		b = strconv.AppendBool(b, item.IsDir)
		b = append(b, ':')
		b = strconv.AppendInt(b, item.SizeBytes, 10)
		b = append(b, ':')
		b = strconv.AppendInt(b, item.ModifiedAt, 10)
		b = append(b, '\n')
		if item.ID != "" {
			b = append(b, "id:"...)
			b = append(b, item.ID...)
			b = append(b, ':')
			b = append(b, item.ParentID...)
			b = append(b, '\n')
		}
		h.Write(b)
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	var etagBytes [34]byte
	etagBytes[0] = '"'
	hex.Encode(etagBytes[1:33], sum[:16])
	etagBytes[33] = '"'
	return string(etagBytes[:])
}

// fileInfoStatx builds FileInfo + os.FileInfo from a single unix.Statx(dirfd, name)
// syscall, avoiding both full-path os.Root resolution and a second Statx birthtime syscall.
func (s *Storage) fileInfoStatx(dirfd int, name, fullPath, relPath string, includeItemCount, needInfo bool) (FileInfo, os.FileInfo, error) {
	var stx unix.Statx_t
	if err := unix.Statx(dirfd, name, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BASIC_STATS|unix.STATX_BTIME, &stx); err != nil {
		return FileInfo{}, nil, err
	}
	mode := unixModeToFileMode(stx.Mode)
	size := int64(stx.Size)
	mtime := time.Unix(stx.Mtime.Sec, int64(stx.Mtime.Nsec))
	mtimeNs := mtime.UnixNano()
	modifiedAt := mtime.UnixMilli()
	var info os.FileInfo
	if needInfo {
		info = statxToFileInfo(name, &stx)
	}
	createdAt := resolveStatxCreatedAt(fullPath, &stx, modifiedAt)
	isDir := mode.IsDir()
	mimeType, itemCount, dirETag, etag := s.statxMediaMeta(isDir, name, fullPath, size, mtimeNs, includeItemCount)

	return FileInfo{
		Name:        name,
		Path:        relPath,
		IsDir:       isDir,
		IsDirCamel:  isDir,
		SizeBytes:   size,
		Size:        size,
		MimeType:    mimeType,
		MimeTypeAlt: mimeType,
		CreatedAt:   createdAt,
		CreateTime:  createdAt,
		ModifiedAt:  modifiedAt,
		ModTime:     modifiedAt,
		Permissions: formatFilePerm(mode),
		ItemCount:   itemCount,
		ETag:        etag,
		DirETag:     dirETag,
	}, info, nil
}

func resolveStatxCreatedAt(fullPath string, stx *unix.Statx_t, modifiedAt int64) int64 {
	var xbuf [64]byte
	if sz, err := unix.Getxattr(fullPath, "user.cloudvault.created", xbuf[:]); err == nil && sz > 0 {
		if t, err := strconv.ParseInt(string(xbuf[:sz]), 10, 64); err == nil && t > 0 {
			return t
		}
	}
	if (stx.Mask&unix.STATX_BTIME) != 0 && stx.Btime.Sec > 0 {
		return time.Unix(stx.Btime.Sec, int64(stx.Btime.Nsec)).UnixMilli()
	}
	csec, cnsec := stx.Ctime.Sec, int64(stx.Ctime.Nsec)
	msec, mnsec := stx.Mtime.Sec, int64(stx.Mtime.Nsec)
	if csec < msec || (csec == msec && cnsec <= mnsec) {
		return time.Unix(csec, cnsec).UnixMilli()
	}
	return modifiedAt
}

func (s *Storage) statxMediaMeta(isDir bool, name, fullPath string, size, mtimeNs int64, includeItemCount bool) (mimeType string, itemCount int, dirETag, etag string) {
	if !isDir {
		return ResolveMimeType(name), 0, "", formatFileETag(size, mtimeNs)
	}
	if includeItemCount {
		itemCount = s.countVisibleDirEntries(fullPath)
	}
	return "inode/directory", itemCount, formatDirETag(mtimeNs, size), ""
}

func (s *Storage) countVisibleDirEntries(fullPath string) int {
	entries, err := os.ReadDir(fullPath)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if e.Name() != ".trash" && e.Name() != ".cache" && !s.IsOSJunk(e.Name()) {
			n++
		}
	}
	return n
}
