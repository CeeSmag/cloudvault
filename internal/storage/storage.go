package storage

import (
	"crypto/sha256"
	"errors"
	"fmt"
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

	st := &Storage{
		root:           root,
		rootDir:        cleanRoot,
		trashDir:       filepath.Clean(trashDir),
		storageLimitMB: opts.StorageLimitMB,
		diskReserveMB:  opts.DiskReserveMB,
		trashTTLDays:   ttl,
		journalOpts:    opts.Journal,
		logInfo:        opts.LogInfo,
		logWarn:        opts.LogWarn,
		logDebug:       opts.LogDebug,
	}
	st.junkFilter.SetEnabled(opts.IgnoreOSJunk)
	st.use.dirty = make(chan struct{}, 1)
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
	s.junkFilter.SetEnabled(v)
}

func (s *Storage) GetIgnoreOSJunk() bool {
	return s.junkFilter.Enabled()
}

// IsOSJunk reports whether name is filtered as OS metadata junk for this vault.
func (s *Storage) IsOSJunk(name string) bool {
	return s.junkFilter.IsOSJunk(name)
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

	dirInfo, err := s.StatFull(fullPath)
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
		if s.IsOSJunk(entry.Name()) {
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
