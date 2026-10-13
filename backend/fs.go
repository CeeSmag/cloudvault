package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type FileInfo struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	IsDir       bool   `json:"is_dir"`
	IsDirCamel  bool   `json:"isDir"`
	SizeBytes   int64  `json:"size_bytes"`
	Size        int64  `json:"size"`
	MimeType    string `json:"mime_type"`
	MimeTypeAlt string `json:"mimeType"`
	CreatedAt   int64  `json:"created_at"`
	CreateTime  int64  `json:"createTime"`
	ModifiedAt  int64  `json:"modified_at"`
	ModTime     int64  `json:"modTime"`
	Permissions string `json:"permissions"`
	ItemCount   int    `json:"item_count,omitempty"`
	// ETag is the file's version tag, the same value /files and
	// /api/fs/raw send in the ETag header (files only).
	ETag string `json:"etag,omitempty"`
	// DirETag tracks changes to a directory's entries (directories only).
	DirETag string `json:"dir_etag,omitempty"`
}

// fileETag is a strong version tag for a file: size and modification time.
// It changes whenever the content is rewritten, so clients can resume a
// download with If-Range / If-Match without mixing two versions.
func fileETag(info os.FileInfo) string {
	return fmt.Sprintf("\"%d-%d\"", info.Size(), info.ModTime().UnixNano())
}

// matchETag checks an If-Match header value against the item at fullPath.
func matchETag(header, fullPath string) (etag string, ok bool) {
	header = strings.TrimSpace(header)
	info, statErr := os.Stat(fullPath)
	if statErr == nil {
		etag = fileETag(info)
	}
	if header == "" {
		return etag, true
	}
	if statErr != nil {
		return "", false // a tag was given for something the server no longer has
	}
	if header == "*" {
		return etag, true
	}
	for _, tag := range strings.Split(header, ",") {
		cleanTag := strings.TrimSpace(tag)
		if strings.TrimPrefix(cleanTag, "W/") == etag || cleanTag == etag {
			return etag, true
		}
	}
	return etag, false
}

// ifMatchTarget checks a write request's If-Match header against the item at
// fullPath and returns that item's current ETag. ok is false when the header
// is set and the item is gone or carries a different tag; callers answer that
// with writeETagMismatch. A request without the header always passes.
func ifMatchTarget(r *http.Request, fullPath string) (etag string, ok bool) {
	if r == nil {
		return matchETag("", fullPath)
	}
	return matchETag(r.Header.Get("If-Match"), fullPath)
}

// writeETagMismatch answers a write whose If-Match no longer matches, so a
// client knows to re-read the item instead of retrying.
func writeETagMismatch(w http.ResponseWriter, r *http.Request) {
	writeErrorCode(w, r, http.StatusPreconditionFailed,
		"The item changed on the server since its tag was read", "etag_mismatch")
}

func safePath(relPath string) (string, error) {
	if strings.Contains(relPath, "..") || strings.Contains(relPath, "\x00") {
		return "", fmt.Errorf("invalid path traversal")
	}
	clean := filepath.Clean("/" + relPath)
	target := filepath.Join(rootDir, filepath.FromSlash(clean))
	cleanRoot := filepath.Clean(rootDir)
	if !isWithin(target, cleanRoot) {
		return "", fmt.Errorf("path escapes root directory")
	}

	// Symlink containment: resolve the deepest existing ancestor of target (the
	// target itself when it exists) and require it to stay inside the resolved
	// root, so neither an existing link nor a new file under a linked directory
	// can escape.
	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		realRoot = cleanRoot
	}
	existing := target
	for {
		if real, err := filepath.EvalSymlinks(existing); err == nil {
			if !isWithin(filepath.Clean(real), realRoot) {
				return "", fmt.Errorf("symbolic link escapes root directory")
			}
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing || !isWithin(parent, cleanRoot) {
			break
		}
		existing = parent
	}

	return target, nil
}

// itemExists reports whether relPath names an existing item inside the root.
func itemExists(relPath string) bool {
	full, err := safePath(relPath)
	if err != nil {
		return false
	}
	_, err = os.Stat(full)
	return err == nil
}

// isWithin reports whether p is dir or inside dir (both cleaned).
func isWithin(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+string(filepath.Separator))
}

func toRelPath(fullPath string) string {
	rel, err := filepath.Rel(rootDir, fullPath)
	if err != nil || rel == "." {
		return "/"
	}
	return "/" + filepath.ToSlash(rel)
}

// setFileCreatedAttr sets the upload/creation timestamp in an extended attribute
func setFileCreatedAttr(fullPath string, t int64) {
	if t <= 0 {
		t = time.Now().UnixMilli()
	}
	val := []byte(strconv.FormatInt(t, 10))
	_ = unix.Setxattr(fullPath, "user.cloudvault.created", val, 0)
}

// getFileBirthtime determines the true upload/creation time using xattr, statx btime, or fallback.
func getFileBirthtime(fullPath string, fi os.FileInfo) int64 {
	// 1. Try extended attribute user.cloudvault.created
	buf := make([]byte, 64)
	sz, err := unix.Getxattr(fullPath, "user.cloudvault.created", buf)
	if err == nil && sz > 0 {
		if t, err := strconv.ParseInt(string(buf[:sz]), 10, 64); err == nil && t > 0 {
			return t
		}
	}

	// 2. Try Linux statx for true birth time (Btrfs, Ext4, XFS, ZFS, F2FS, etc.)
	var stx unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, fullPath, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BTIME, &stx); err == nil {
		if (stx.Mask&unix.STATX_BTIME) != 0 && stx.Btime.Sec > 0 {
			return time.Unix(stx.Btime.Sec, int64(stx.Btime.Nsec)).UnixMilli()
		}
	}

	// 3. Fallback to stat.Ctim or ModTime
	if stat, ok := fi.Sys().(*syscall.Stat_t); ok && stat.Ctim.Sec > 0 {
		return time.Unix(stat.Ctim.Sec, stat.Ctim.Nsec).UnixMilli()
	}
	return fi.ModTime().UnixMilli()
}

var ignoreOSJunk atomic.Bool

func setIgnoreOSJunk(v bool) {
	ignoreOSJunk.Store(v)
}

func getIgnoreOSJunk() bool {
	return ignoreOSJunk.Load()
}

var defaultOSJunkNames = map[string]bool{
	"Thumbs.db":       true,
	"ehthumbs.db":     true,
	".DS_Store":       true,
	"$RECYCLE.BIN":    true,
	".Spotlight-V100": true,
	".Trashes":        true,
	".fseventsd":      true,
}

func isOSJunk(name string) bool {
	if !getIgnoreOSJunk() {
		return false
	}
	if defaultOSJunkNames[name] {
		return true
	}
	lower := strings.ToLower(name)
	if lower == "thumbs.db" || lower == "ehthumbs.db" || lower == ".ds_store" || lower == "$recycle.bin" {
		return true
	}
	if strings.HasPrefix(name, "._") {
		return true
	}
	if strings.HasPrefix(name, ".~lock.") {
		return true
	}
	return false
}

// checkNoneMatch checks an If-None-Match header value against the provided etag.
func checkNoneMatch(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	if header == "*" {
		return true
	}
	cleanETag := strings.TrimPrefix(etag, "W/")
	for _, tag := range strings.Split(header, ",") {
		cleanTag := strings.TrimPrefix(strings.TrimSpace(tag), "W/")
		if cleanTag == cleanETag || cleanTag == etag {
			return true
		}
	}
	return false
}

func getFileInfo(fullPath, relPath string, includeItemCount ...bool) (FileInfo, error) {
	withCount := false
	if len(includeItemCount) > 0 {
		withCount = includeItemCount[0]
	}
	return getFileInfoWithItemCount(fullPath, relPath, withCount)
}

func getFileInfoWithItemCount(fullPath, relPath string, includeItemCount bool) (FileInfo, error) {
	info, err := os.Stat(fullPath)
	if err != nil {
		return FileInfo{}, err
	}

	var createdAt int64 = getFileBirthtime(fullPath, info)
	var modifiedAt int64 = info.ModTime().UnixMilli()
	permStr := fmt.Sprintf("%s (%04o)", info.Mode().String(), info.Mode().Perm())

	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		modifiedAt = time.Unix(stat.Mtim.Sec, stat.Mtim.Nsec).UnixMilli()
	}

	var mimeType string
	if info.IsDir() {
		mimeType = "inode/directory"
	} else {
		mimeType = resolveMimeType(info.Name())
	}

	itemCount := 0
	dirETag := ""
	if info.IsDir() {
		dirETag = fmt.Sprintf("\"dir-%x-%d\"", info.ModTime().UnixNano(), info.Size())
		if includeItemCount {
			if entries, err := os.ReadDir(fullPath); err == nil {
				for _, e := range entries {
					if e.Name() != ".trash" && e.Name() != ".cache" && !isOSJunk(e.Name()) {
						itemCount++
					}
				}
			}
		}
	}

	etag := ""
	if !info.IsDir() {
		etag = fileETag(info)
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
	}, nil
}

// GET /api/fs/list or /api/fs?path=<DIR>
func handleListDir(w http.ResponseWriter, r *http.Request) {
	targetRel := r.URL.Query().Get("path")
	if targetRel == "" {
		targetRel = "/"
	}

	fullPath, err := safePath(targetRel)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid directory path")
		return
	}

	dirInfo, err := os.Stat(fullPath)
	if err != nil {
		writeFSError(w, r, err, "Failed to read directory")
		return
	}
	if !dirInfo.IsDir() {
		writeError(w, r, http.StatusBadRequest, "Path is not a directory")
		return
	}

	entries, err := os.ReadDir(fullPath)
	if err != nil {
		writeFSError(w, r, err, "Failed to read directory")
		return
	}

	includeItemCount := r.URL.Query().Get("item_count") == "1"

	var result []FileInfo
	cleanRoot := filepath.Clean(rootDir)

	for _, entry := range entries {
		// Hide .trash and .cache from standard browsing in root directory
		if fullPath == cleanRoot && (entry.Name() == ".trash" || entry.Name() == ".cache") {
			continue
		}

		// Hide uploads still being written (handleUpload renames them into place)
		if strings.HasPrefix(entry.Name(), uploadTempPrefix) {
			continue
		}

		// Filter OS junk if enabled
		if isOSJunk(entry.Name()) {
			continue
		}

		childFullPath := filepath.Join(fullPath, entry.Name())
		childRelPath := filepath.ToSlash(filepath.Join(targetRel, entry.Name()))
		if !strings.HasPrefix(childRelPath, "/") {
			childRelPath = "/" + childRelPath
		}

		fi, err := getFileInfoWithItemCount(childFullPath, childRelPath, includeItemCount)
		if err == nil {
			result = append(result, fi)
		}
	}

	if result == nil {
		result = []FileInfo{}
	}

	// Stable alphabetical sorting by Name
	sort.Slice(result, func(i, j int) bool {
		return result[i].Name < result[j].Name
	})

	// Cursor-based filtering
	if cursor := r.URL.Query().Get("cursor"); cursor != "" {
		filtered := make([]FileInfo, 0, len(result))
		for _, item := range result {
			if item.Name > cursor {
				filtered = append(filtered, item)
			}
		}
		result = filtered
	}

	// Paging limit
	if limitStr := r.URL.Query().Get("limit"); limitStr != "" {
		if limit, err := strconv.Atoi(limitStr); err == nil && limit > 0 {
			if len(result) > limit {
				nextCursor := result[limit-1].Name
				w.Header().Set("X-Next-Cursor", nextCursor)
				result = result[:limit]
			}
		}
	}

	// Strong ETag for the directory listing
	h := sha256.New()
	fmt.Fprintf(h, "dir:%d:%d\n", dirInfo.Size(), dirInfo.ModTime().UnixNano())
	fmt.Fprintf(h, "query:%s\n", r.URL.RawQuery)
	for _, item := range result {
		fmt.Fprintf(h, "%s:%t:%d:%d\n", item.Name, item.IsDir, item.SizeBytes, item.ModifiedAt)
	}
	listingETag := fmt.Sprintf("\"%x\"", h.Sum(nil)[:16])
	w.Header().Set("ETag", listingETag)

	if checkNoneMatch(r.Header.Get("If-None-Match"), listingETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}

// uploadTempPrefix names the temporary files handleUpload writes before it
// renames them into place. handleListDir hides them while an upload is running.
const uploadTempPrefix = ".cv-upload-"

// maxUploadFieldBytes caps one non-file form field of an upload, so a client
// cannot grow the request with endless form values.
const maxUploadFieldBytes = 1 << 20

// uploadCopy writes one uploaded part into its temporary file. It is a package
// variable so tests can simulate a write failure such as ENOSPC.
var uploadCopy = io.Copy

// failUpload answers a failed upload: 413 or 507 when the size limit or the
// free space stopped it, 507 on a full disk, and a generic 500 otherwise.
func failUpload(w http.ResponseWriter, r *http.Request, available int64, err error) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		rejectOversizeUpload(w, r, available)
	case errors.Is(err, syscall.ENOSPC):
		writeErrorCode(w, r, http.StatusInsufficientStorage, "Not enough free space to store the upload", "insufficient_storage")
	case errors.Is(err, errReserveExhausted):
		writeErrorCode(w, r, http.StatusInsufficientStorage, reserveMessage(), "insufficient_storage")
	default:
		writeError(w, r, http.StatusInternalServerError, "Failed to save uploaded file content")
	}
}

// uploadSpoolDir holds upload parts while they stream in, before they are
// renamed to their final names. It sits inside the storage root, so the
// rename stays on one filesystem and the written bytes count against the same
// free space the limit is computed from, and inside .cache, which listings,
// the stats walk already hide.
func uploadSpoolDir() (string, error) {
	dir := filepath.Join(rootDir, ".cache", "uploads")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	return dir, nil
}

// spooledUpload is one received file part waiting to be renamed into place.
type spooledUpload struct {
	tmpPath  string
	filename string
}

// moveUploadIntoPlace renames a spooled upload to its final name. Both live
// under the storage root, so this is normally a plain rename; a mount point
// inside the vault makes it a cross-device move, which falls back to a copy.
func moveUploadIntoPlace(tmpPath, destFile string, guard *reserveGuard) error {
	err := os.Rename(tmpPath, destFile)
	if err == nil || !errors.Is(err, syscall.EXDEV) {
		return err
	}

	src, err := os.Open(tmpPath)
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := os.CreateTemp(filepath.Dir(destFile), uploadTempPrefix+"*")
	if err != nil {
		return err
	}
	tmpCopy := out.Name()
	_, copyErr := uploadCopy(guardedWriter{w: out, g: guard}, src)
	closeErr := out.Close()
	if copyErr == nil {
		copyErr = closeErr
	}
	if copyErr == nil {
		copyErr = os.Chmod(tmpCopy, 0644)
	}
	if copyErr == nil {
		copyErr = os.Rename(tmpCopy, destFile)
	}
	if copyErr != nil {
		_ = os.Remove(tmpCopy)
		return copyErr
	}
	_ = os.Remove(tmpPath)
	return nil
}

// ActiveUpload tracks an ongoing or interrupted upload spool session.
type ActiveUpload struct {
	UploadID     string    `json:"upload_id"`
	TmpPath      string    `json:"tmp_path"`
	DestDir      string    `json:"dest_dir"`
	Filename     string    `json:"filename"`
	CreatedAt    time.Time `json:"created_at"`
	LastActivity time.Time `json:"last_activity"`
	BytesRcvd    int64     `json:"bytes_rcvd"`
	IfMatch      string    `json:"if_match,omitempty"`
	Mtimes       []string  `json:"mtimes,omitempty"`
	Conflict     string    `json:"conflict,omitempty"`
	InProgress   int32     `json:"-"`
}

var (
	validUploadIDRegex  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	activeUploadsMu     sync.RWMutex
	activeUploads       = make(map[string]*ActiveUpload)
	activeUploadIdleTTL = 24 * time.Hour
)

func isValidUploadID(id string) bool {
	return validUploadIDRegex.MatchString(id)
}

func uploadMetaPath(spoolDir, uploadID string) string {
	return filepath.Join(spoolDir, uploadID+".meta.json")
}

func saveUploadMeta(u *ActiveUpload) error {
	if u == nil || u.UploadID == "" || !isValidUploadID(u.UploadID) {
		return nil
	}
	spoolDir, err := uploadSpoolDir()
	if err != nil {
		return err
	}
	data, err := json.Marshal(u)
	if err != nil {
		return err
	}
	metaPath := uploadMetaPath(spoolDir, u.UploadID)
	tmpFile := metaPath + ".tmp"
	if err := os.WriteFile(tmpFile, data, 0644); err != nil {
		return err
	}
	return os.Rename(tmpFile, metaPath)
}

func loadUploadMeta(spoolDir, uploadID string) (*ActiveUpload, error) {
	if !isValidUploadID(uploadID) {
		return nil, errors.New("invalid upload ID")
	}
	metaPath := uploadMetaPath(spoolDir, uploadID)
	data, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, err
	}
	var u ActiveUpload
	if err := json.Unmarshal(data, &u); err != nil {
		return nil, err
	}
	return &u, nil
}

func deleteUploadMeta(uploadID string) {
	if !isValidUploadID(uploadID) {
		return
	}
	if spoolDir, err := uploadSpoolDir(); err == nil {
		_ = os.Remove(uploadMetaPath(spoolDir, uploadID))
		_ = os.Remove(uploadMetaPath(spoolDir, uploadID) + ".tmp")
	}
}

func getActiveUpload(uploadID string) *ActiveUpload {
	if !isValidUploadID(uploadID) {
		return nil
	}
	activeUploadsMu.RLock()
	u := activeUploads[uploadID]
	activeUploadsMu.RUnlock()
	if u != nil {
		return u
	}

	spoolDir, err := uploadSpoolDir()
	if err != nil {
		return nil
	}
	loaded, err := loadUploadMeta(spoolDir, uploadID)
	if err != nil || loaded == nil {
		return nil
	}
	if _, err := os.Stat(loaded.TmpPath); err != nil {
		deleteUploadMeta(uploadID)
		return nil
	}
	lastAct := loaded.LastActivity
	if lastAct.IsZero() {
		lastAct = loaded.CreatedAt
	}
	if time.Since(lastAct) > activeUploadIdleTTL {
		_ = os.Remove(loaded.TmpPath)
		deleteUploadMeta(uploadID)
		return nil
	}

	activeUploadsMu.Lock()
	if existing := activeUploads[uploadID]; existing != nil {
		activeUploadsMu.Unlock()
		return existing
	}
	activeUploads[uploadID] = loaded
	activeUploadsMu.Unlock()
	return loaded
}

func registerActiveUpload(u *ActiveUpload) {
	if u == nil || u.UploadID == "" {
		return
	}
	if u.CreatedAt.IsZero() {
		u.CreatedAt = time.Now()
	}
	if u.LastActivity.IsZero() {
		u.LastActivity = u.CreatedAt
	}
	activeUploadsMu.Lock()
	activeUploads[u.UploadID] = u
	activeUploadsMu.Unlock()
	_ = saveUploadMeta(u)
}

func removeActiveUpload(uploadID string) {
	activeUploadsMu.Lock()
	delete(activeUploads, uploadID)
	activeUploadsMu.Unlock()
	deleteUploadMeta(uploadID)
}

func isNetworkError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	var sysErr *os.SyscallError
	if errors.As(err, &sysErr) {
		if errors.Is(sysErr.Err, syscall.ECONNRESET) || errors.Is(sysErr.Err, syscall.EPIPE) {
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unexpected eof") ||
		strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "broken pipe") ||
		strings.Contains(msg, "client disconnected") ||
		strings.Contains(msg, "context canceled")
}

const (
	spoolOrphanMaxAge = 30 * time.Minute
)

// cleanExpiredActiveUploads evicts sessions that have exceeded the 24-hour idle period.
func cleanExpiredActiveUploads(now time.Time) {
	activeUploadsMu.Lock()
	defer activeUploadsMu.Unlock()
	for id, u := range activeUploads {
		if atomic.LoadInt32(&u.InProgress) > 0 {
			continue // active writer protects from reaping
		}
		lastAct := u.LastActivity
		if lastAct.IsZero() {
			lastAct = u.CreatedAt
		}
		if now.Sub(lastAct) > activeUploadIdleTTL {
			delete(activeUploads, id)
			_ = os.Remove(u.TmpPath)
			deleteUploadMeta(id)
		}
	}
}

// reapStaleUploadSpools removes idle expired active uploads (>24h) and orphaned spool files in .cache/uploads (>30m).
func reapStaleUploadSpools() {
	now := time.Now()
	cleanExpiredActiveUploads(now)

	dir, err := uploadSpoolDir()
	if err != nil {
		return
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}

	claimedTmp := make(map[string]bool)

	activeUploadsMu.RLock()
	for _, u := range activeUploads {
		if u.TmpPath != "" {
			claimedTmp[filepath.Base(u.TmpPath)] = true
		}
	}
	activeUploadsMu.RUnlock()

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".meta.json") {
			continue
		}
		uploadID := strings.TrimSuffix(entry.Name(), ".meta.json")
		loaded, err := loadUploadMeta(dir, uploadID)
		if err != nil || loaded == nil {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
			continue
		}
		lastAct := loaded.LastActivity
		if lastAct.IsZero() {
			lastAct = loaded.CreatedAt
		}
		if now.Sub(lastAct) > activeUploadIdleTTL {
			_ = os.Remove(loaded.TmpPath)
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		} else {
			if loaded.TmpPath != "" {
				claimedTmp[filepath.Base(loaded.TmpPath)] = true
			}
		}
	}

	for _, entry := range entries {
		if entry.IsDir() || strings.HasSuffix(entry.Name(), ".meta.json") || strings.HasSuffix(entry.Name(), ".meta.json.tmp") {
			continue
		}
		if claimedTmp[entry.Name()] {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) > spoolOrphanMaxAge {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

// startUploadSpoolReaper starts the 5-minute background ticker for stale spools.
func startUploadSpoolReaper() {
	reapStaleUploadSpools()
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			reapStaleUploadSpools()
		}
	}()
}

// GET /api/fs/upload/status?upload_id=<id> or HEAD /api/fs/upload
func handleUploadStatus(w http.ResponseWriter, r *http.Request) {
	uploadID := r.URL.Query().Get("upload_id")
	if uploadID == "" {
		uploadID = r.Header.Get("Upload-ID")
	}
	if uploadID == "" {
		writeError(w, r, http.StatusBadRequest, "Missing upload_id parameter or Upload-ID header")
		return
	}
	if !isValidUploadID(uploadID) {
		writeErrorCode(w, r, http.StatusBadRequest, "Invalid upload_id format", "invalid_upload_id")
		return
	}

	active := getActiveUpload(uploadID)
	if active == nil {
		writeErrorCode(w, r, http.StatusNotFound, "Upload session not found", "upload_not_found")
		return
	}

	var receivedBytes int64 = active.BytesRcvd
	if fi, err := os.Stat(active.TmpPath); err == nil {
		receivedBytes = fi.Size()
		activeUploadsMu.Lock()
		active.BytesRcvd = receivedBytes
		active.LastActivity = time.Now()
		_ = saveUploadMeta(active)
		activeUploadsMu.Unlock()
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Upload-Offset", strconv.FormatInt(receivedBytes, 10))

	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}

	json.NewEncoder(w).Encode(map[string]interface{}{
		"upload_id":      uploadID,
		"received_bytes": receivedBytes,
	})
}

// DELETE /api/fs/upload?upload_id=<id> or POST /api/fs/upload/abort?upload_id=<id>
func handleUploadAbort(w http.ResponseWriter, r *http.Request) {
	uploadID := r.URL.Query().Get("upload_id")
	if uploadID == "" {
		uploadID = r.Header.Get("Upload-ID")
	}
	if uploadID == "" {
		writeError(w, r, http.StatusBadRequest, "Missing upload_id parameter or Upload-ID header")
		return
	}
	if !isValidUploadID(uploadID) {
		writeErrorCode(w, r, http.StatusBadRequest, "Invalid upload_id format", "invalid_upload_id")
		return
	}

	active := getActiveUpload(uploadID)
	if active != nil {
		removeActiveUpload(uploadID)
		_ = os.Remove(active.TmpPath)
		log.Printf("INFO [UPLOAD] Aborted upload session %s (%s removed)", uploadID, active.TmpPath)
		LogInfo("UPLOAD", "Aborted upload session %s (%s removed)", uploadID, active.TmpPath)
	} else {
		// Defensively check if .cache/uploads/<uploadID>.tmp exists
		if spoolDir, err := uploadSpoolDir(); err == nil {
			defensivePath := filepath.Join(spoolDir, uploadID+".tmp")
			if _, err := os.Stat(defensivePath); err == nil {
				_ = os.Remove(defensivePath)
				log.Printf("INFO [UPLOAD] Aborted upload session %s (%s removed)", uploadID, defensivePath)
				LogInfo("UPLOAD", "Aborted upload session %s (%s removed)", uploadID, defensivePath)
			}
			deleteUploadMeta(uploadID)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"aborted":   true,
		"upload_id": uploadID,
	})
}

// handleResumeUpload handles resuming an upload session from Upload-Offset.
func handleResumeUpload(w http.ResponseWriter, r *http.Request, uploadID string, uploadOffset int64) {
	if !isValidUploadID(uploadID) {
		writeErrorCode(w, r, http.StatusBadRequest, "Invalid upload_id format", "invalid_upload_id")
		return
	}

	effective, available := uploadLimit()
	if effective >= 0 {
		if r.ContentLength > 0 && uploadOffset+r.ContentLength > effective {
			rejectOversizeUpload(w, r, available)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, effective)
	}

	active := getActiveUpload(uploadID)
	if active == nil {
		writeErrorCode(w, r, http.StatusNotFound, "Upload session not found", "upload_not_found")
		return
	}

	if !atomic.CompareAndSwapInt32(&active.InProgress, 0, 1) {
		writeErrorCode(w, r, http.StatusConflict, "Upload session is currently in progress", "upload_in_progress")
		return
	}
	defer atomic.StoreInt32(&active.InProgress, 0)

	active.LastActivity = time.Now()

	fi, err := os.Stat(active.TmpPath)
	if err != nil {
		removeActiveUpload(uploadID)
		writeErrorCode(w, r, http.StatusNotFound, "Upload spool file missing", "spool_missing")
		return
	}

	if isOSJunk(active.Filename) {
		_ = os.Remove(active.TmpPath)
		removeActiveUpload(uploadID)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success":  true,
			"uploaded": []string{},
			"skipped":  []string{active.Filename},
			"etags":    map[string]string{},
		})
		return
	}

	if fi.Size() != uploadOffset {
		writeErrorCode(w, r, http.StatusConflict, fmt.Sprintf("Upload-Offset mismatch: server has %d, request sent %d", fi.Size(), uploadOffset), "offset_mismatch")
		return
	}

	// Update If-Match if provided in resume request
	if reqMatch := strings.TrimSpace(r.Header.Get("If-Match")); reqMatch != "" {
		active.IfMatch = reqMatch
	}

	// Check 1: Double If-Match validation at resume start (fail-fast before receiving chunk bytes)
	if active.IfMatch != "" && active.DestDir != "" && active.Filename != "" {
		targetFile := filepath.Join(active.DestDir, active.Filename)
		if _, ok := matchETag(active.IfMatch, targetFile); !ok {
			_ = os.Remove(active.TmpPath)
			removeActiveUpload(uploadID)
			writeETagMismatch(w, r)
			return
		}
	}

	out, err := os.OpenFile(active.TmpPath, os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "Failed to open spool file for append")
		return
	}

	guard := newReserveGuard()
	values := map[string][]string{}

	isMultipart := strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data")
	var copyErr error

	if isMultipart {
		mr, err := r.MultipartReader()
		if err != nil {
			out.Close()
			writeError(w, r, http.StatusBadRequest, "Failed to parse upload payload")
			return
		}
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				copyErr = err
				break
			}
			if part.FileName() == "" {
				val, err := io.ReadAll(io.LimitReader(part, maxUploadFieldBytes))
				if err == nil {
					values[part.FormName()] = append(values[part.FormName()], string(val))
				}
				part.Close()
				continue
			}
			if part.FormName() != "files" {
				part.Close()
				continue
			}
			_, copyErr = uploadCopy(guardedWriter{w: out, g: guard}, part)
			part.Close()
			if copyErr != nil {
				break
			}
		}
	} else {
		_, copyErr = uploadCopy(guardedWriter{w: out, g: guard}, r.Body)
	}

	closeErr := out.Close()
	if copyErr == nil {
		copyErr = closeErr
	}

	if copyErr != nil {
		if isNetworkError(copyErr) {
			if nfi, nerr := os.Stat(active.TmpPath); nerr == nil {
				activeUploadsMu.Lock()
				active.BytesRcvd = nfi.Size()
				active.LastActivity = time.Now()
				_ = saveUploadMeta(active)
				activeUploadsMu.Unlock()
			}
			return
		}
		_ = os.Remove(active.TmpPath)
		removeActiveUpload(uploadID)
		failUpload(w, r, available, copyErr)
		return
	}

	if nfi, nerr := os.Stat(active.TmpPath); nerr == nil {
		activeUploadsMu.Lock()
		active.BytesRcvd = nfi.Size()
		active.LastActivity = time.Now()
		_ = saveUploadMeta(active)
		activeUploadsMu.Unlock()
	}

	targetPath := firstFormValue(values, "path")
	if targetPath == "" && r.URL.Query().Get("path") != "" {
		targetPath = r.URL.Query().Get("path")
	}
	if targetPath == "" && active.DestDir != "" {
		targetPath = toRelPath(active.DestDir)
	}
	if targetPath == "" {
		targetPath = "/"
	}

	destDir, err := safePath(targetPath)
	if err != nil {
		_ = os.Remove(active.TmpPath)
		removeActiveUpload(uploadID)
		writeError(w, r, http.StatusBadRequest, "Invalid destination path")
		return
	}
	if err := os.MkdirAll(destDir, 0755); err != nil {
		_ = os.Remove(active.TmpPath)
		removeActiveUpload(uploadID)
		writeError(w, r, http.StatusInternalServerError, "Failed to create destination directory")
		return
	}

	filename := active.Filename
	if filename == "" {
		filename = filepath.Base(active.TmpPath)
	}

	conflictMode := firstFormValue(values, "conflict")
	if conflictMode == "" {
		conflictMode = r.URL.Query().Get("conflict")
	}
	if conflictMode == "" && active.Conflict != "" {
		conflictMode = active.Conflict
	}
	if conflictMode == "" {
		conflictMode = "overwrite"
	}

	// Check 2: Double If-Match validation right before moveUploadIntoPlace
	targetFile := filepath.Join(destDir, filename)
	if active.IfMatch != "" {
		if _, ok := matchETag(active.IfMatch, targetFile); !ok {
			_ = os.Remove(active.TmpPath)
			removeActiveUpload(uploadID)
			writeETagMismatch(w, r)
			return
		}
	}

	destFile, finalName, ok := resolveConflictFilename(destDir, filename, conflictMode)
	if !ok {
		_ = os.Remove(active.TmpPath)
		removeActiveUpload(uploadID)
		writeError(w, r, http.StatusConflict, "Upload skipped due to conflict")
		return
	}

	if err := os.Chmod(active.TmpPath, 0644); err != nil {
		_ = os.Remove(active.TmpPath)
		removeActiveUpload(uploadID)
		failUpload(w, r, available, err)
		return
	}

	if err := moveUploadIntoPlace(active.TmpPath, destFile, guard); err != nil {
		_ = os.Remove(active.TmpPath)
		removeActiveUpload(uploadID)
		failUpload(w, r, available, err)
		return
	}

	setFileCreatedAttr(destFile, time.Now().UnixMilli())
	mtimes := values["mtimes"]
	if len(mtimes) == 0 {
		mtimes = active.Mtimes
	}
	if len(mtimes) > 0 && mtimes[0] != "" {
		var ts int64
		if _, err := fmt.Sscanf(mtimes[0], "%d", &ts); err == nil && ts > 0 {
			mtime := time.UnixMilli(ts)
			os.Chtimes(destFile, mtime, mtime)
		}
	}

	etag := ""
	if info, err := os.Stat(destFile); err == nil {
		etag = fileETag(info)
	}

	removeActiveUpload(uploadID)

	resp := map[string]interface{}{
		"success":  true,
		"uploaded": []string{finalName},
		"etags":    map[string]string{finalName: etag},
	}
	if etag != "" {
		w.Header().Set("ETag", etag)
		resp["etag"] = etag
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

type keepAliveListener struct {
	net.Listener
	keepAlivePeriod time.Duration
}

func newKeepAliveListener(ln net.Listener, d time.Duration) net.Listener {
	if ln == nil {
		return nil
	}
	return &keepAliveListener{
		Listener:        ln,
		keepAlivePeriod: d,
	}
}

func (l *keepAliveListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetKeepAlive(true)
		_ = tc.SetKeepAlivePeriod(l.keepAlivePeriod)
	} else if kc, ok := conn.(interface {
		SetKeepAlive(bool) error
		SetKeepAlivePeriod(time.Duration) error
	}); ok {
		_ = kc.SetKeepAlive(true)
		_ = kc.SetKeepAlivePeriod(l.keepAlivePeriod)
	}
	return conn, nil
}

// POST /api/fs/upload
func handleUpload(w http.ResponseWriter, r *http.Request) {
	uploadID := strings.TrimSpace(r.Header.Get("Upload-ID"))
	if uploadID == "" {
		uploadID = strings.TrimSpace(r.URL.Query().Get("upload_id"))
	}
	if uploadID != "" && !isValidUploadID(uploadID) {
		writeErrorCode(w, r, http.StatusBadRequest, "Invalid upload_id format", "invalid_upload_id")
		return
	}

	offsetStr := strings.TrimSpace(r.Header.Get("Upload-Offset"))
	if offsetStr == "" {
		offsetStr = strings.TrimSpace(r.URL.Query().Get("upload_offset"))
	}
	var uploadOffset int64 = 0
	if offsetStr != "" {
		var err error
		uploadOffset, err = strconv.ParseInt(offsetStr, 10, 64)
		if err != nil || uploadOffset < 0 {
			writeError(w, r, http.StatusBadRequest, "Invalid Upload-Offset header")
			return
		}
	}

	if uploadID != "" && uploadOffset > 0 {
		handleResumeUpload(w, r, uploadID, uploadOffset)
		return
	}

	if uploadID != "" {
		if act := getActiveUpload(uploadID); act != nil {
			if !atomic.CompareAndSwapInt32(&act.InProgress, 0, 1) {
				writeErrorCode(w, r, http.StatusConflict, "Upload session is currently in progress", "upload_in_progress")
				return
			}
			defer atomic.StoreInt32(&act.InProgress, 0)
		}
	}

	// An upload is bounded by max_upload_mb (0 = unlimited) and always by the
	// free space left above the system reserve, whichever is smaller.
	effective, available := uploadLimit()
	if effective >= 0 {
		if r.ContentLength > effective {
			rejectOversizeUpload(w, r, available)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, effective)
	}

	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Failed to parse upload payload")
		return
	}

	spoolDir, err := uploadSpoolDir()
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "Failed to prepare the upload")
		return
	}

	// File parts stream straight to disk: nothing is buffered in memory or in
	// the system temp folder, so an upload needs no more free space than its
	// own size. The form fields are applied once the whole body arrived, so
	// the destination does not depend on the order a client sends them in.
	var spooled []spooledUpload
	var skipped []string
	values := map[string][]string{}
	guard := newReserveGuard()
	cleanup := func(netDrop bool) {
		for _, s := range spooled {
			if netDrop && uploadID != "" {
				continue
			}
			_ = os.Remove(s.tmpPath)
		}
		_ = os.Remove(spoolDir) // only removes it while it is empty
	}

	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if uploadID != "" && isNetworkError(err) && len(spooled) > 0 {
				cleanup(true)
				return
			}
			cleanup(false)
			if uploadID != "" {
				removeActiveUpload(uploadID)
			}
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				rejectOversizeUpload(w, r, available)
				return
			}
			writeError(w, r, http.StatusBadRequest, "Failed to parse upload payload")
			return
		}

		// Form fields (path, conflict, mtimes) are small; only "files" parts
		// carry file content.
		if part.FileName() == "" {
			value, err := io.ReadAll(io.LimitReader(part, maxUploadFieldBytes))
			name := part.FormName()
			part.Close()
			if err != nil {
				cleanup(false)
				if uploadID != "" {
					removeActiveUpload(uploadID)
				}
				failUpload(w, r, available, err)
				return
			}
			values[name] = append(values[name], string(value))
			continue
		}
		if part.FormName() != "files" {
			part.Close()
			continue
		}

		cleanFilename := filepath.Base(part.FileName())
		if cleanFilename == "." || cleanFilename == ".." || cleanFilename == string(filepath.Separator) {
			part.Close()
			cleanup(false)
			if uploadID != "" {
				removeActiveUpload(uploadID)
			}
			writeError(w, r, http.StatusBadRequest, "Invalid file name in upload")
			return
		}

		if isOSJunk(cleanFilename) {
			_, _ = io.Copy(io.Discard, part)
			part.Close()
			skipped = append(skipped, cleanFilename)
			continue
		}

		var destDir string
		if uploadID != "" {
			targetPath := firstFormValue(values, "path")
			if targetPath == "" {
				targetPath = r.URL.Query().Get("path")
			}
			if targetPath == "" {
				part.Close()
				cleanup(false)
				writeErrorCode(w, r, http.StatusBadRequest, "Destination path required for resumable upload", "destination_required")
				return
			}
			var dErr error
			destDir, dErr = safePath(targetPath)
			if dErr != nil {
				part.Close()
				cleanup(false)
				writeErrorCode(w, r, http.StatusBadRequest, "Invalid destination path", "invalid_path")
				return
			}
		}

		out, err := os.CreateTemp(spoolDir, uploadTempPrefix+"*")
		if err != nil {
			part.Close()
			cleanup(false)
			if uploadID != "" {
				removeActiveUpload(uploadID)
			}
			writeError(w, r, http.StatusInternalServerError, "Failed to write uploaded file")
			return
		}
		// Record the temp file before writing to it, so cleanup removes it
		// even when the write fails half way.
		spooled = append(spooled, spooledUpload{tmpPath: out.Name(), filename: cleanFilename})
		if uploadID != "" {
			conflictMode := firstFormValue(values, "conflict")
			if conflictMode == "" {
				conflictMode = r.URL.Query().Get("conflict")
			}
			if conflictMode == "" {
				conflictMode = "overwrite"
			}
			mtimes := values["mtimes"]
			if len(mtimes) == 0 && r.URL.Query().Get("mtimes") != "" {
				mtimes = []string{r.URL.Query().Get("mtimes")}
			}
			registerActiveUpload(&ActiveUpload{
				UploadID:     uploadID,
				TmpPath:      out.Name(),
				DestDir:      destDir,
				Filename:     cleanFilename,
				CreatedAt:    time.Now(),
				LastActivity: time.Now(),
				BytesRcvd:    0,
				IfMatch:      strings.TrimSpace(r.Header.Get("If-Match")),
				Mtimes:       mtimes,
				Conflict:     conflictMode,
				InProgress:   1,
			})
			defer func() {
				if act := getActiveUpload(uploadID); act != nil {
					atomic.StoreInt32(&act.InProgress, 0)
				}
			}()
		}

		_, copyErr := uploadCopy(guardedWriter{w: out, g: guard}, part)
		closeErr := out.Close()
		part.Close()
		if copyErr == nil {
			copyErr = closeErr
		}
		if copyErr != nil {
			if uploadID != "" && isNetworkError(copyErr) {
				if fi, serr := os.Stat(out.Name()); serr == nil {
					activeUploadsMu.Lock()
					if act := activeUploads[uploadID]; act != nil {
						act.BytesRcvd = fi.Size()
						act.LastActivity = time.Now()
						atomic.StoreInt32(&act.InProgress, 0)
						_ = saveUploadMeta(act)
					}
					activeUploadsMu.Unlock()
				}
				cleanup(true)
				return
			}
			cleanup(false)
			if uploadID != "" {
				removeActiveUpload(uploadID)
			}
			failUpload(w, r, available, copyErr)
			return
		}
	}

	// A body whose file part is not called "files" used to answer 200 with
	// "uploaded": null, which reads as success and hides the client bug.
	if len(spooled) == 0 {
		cleanup(false)
		if uploadID != "" {
			removeActiveUpload(uploadID)
		}
		if len(skipped) > 0 {
			resp := map[string]interface{}{
				"success":  true,
				"uploaded": []string{},
				"skipped":  skipped,
				"etags":    map[string]string{},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
			return
		}
		writeError(w, r, http.StatusBadRequest, "No file part named \"files\" in the upload")
		return
	}

	// If-Match guards a single file against a change made meanwhile (e.g. in
	// the web UI); with several files there is no one item it could refer to.
	ifMatch := strings.TrimSpace(r.Header.Get("If-Match"))
	if ifMatch != "" && len(spooled) > 1 {
		cleanup(false)
		if uploadID != "" {
			removeActiveUpload(uploadID)
		}
		writeError(w, r, http.StatusBadRequest, "If-Match works on a single-file upload only")
		return
	}

	targetPath := firstFormValue(values, "path")
	if targetPath == "" {
		targetPath = "/"
	}

	destDir, err := safePath(targetPath)
	if err != nil {
		cleanup(false)
		if uploadID != "" {
			removeActiveUpload(uploadID)
		}
		writeError(w, r, http.StatusBadRequest, "Invalid destination path")
		return
	}

	if err := os.MkdirAll(destDir, 0755); err != nil {
		cleanup(false)
		if uploadID != "" {
			removeActiveUpload(uploadID)
		}
		writeError(w, r, http.StatusInternalServerError, "Failed to create destination directory")
		return
	}

	conflictMode := firstFormValue(values, "conflict") // "overwrite", "rename", "skip"
	if conflictMode == "" {
		conflictMode = "overwrite"
	}
	mtimes := values["mtimes"]

	uploaded := []string{}
	etags := map[string]string{}

	for i, s := range spooled {
		// The tag is checked against the name the client sent, before
		// conflict=rename can pick a different one.
		if ifMatch != "" {
			if _, ok := ifMatchTarget(r, filepath.Join(destDir, s.filename)); !ok {
				cleanup(false)
				if uploadID != "" {
					removeActiveUpload(uploadID)
				}
				writeETagMismatch(w, r)
				return
			}
		}

		destFile, finalName, ok := resolveConflictFilename(destDir, s.filename, conflictMode)
		if !ok {
			_ = os.Remove(s.tmpPath)
			continue // Skipped due to conflict=skip
		}

		// os.CreateTemp makes the file 0600; keep the 0644 uploads used to get.
		if err := os.Chmod(s.tmpPath, 0644); err != nil {
			cleanup(false)
			if uploadID != "" {
				removeActiveUpload(uploadID)
			}
			failUpload(w, r, available, err)
			return
		}
		// The upload becomes visible under its final name only now, so a
		// half-written upload is never served and nothing partial survives a
		// failure.
		if err := moveUploadIntoPlace(s.tmpPath, destFile, guard); err != nil {
			cleanup(false)
			if uploadID != "" {
				removeActiveUpload(uploadID)
			}
			failUpload(w, r, available, err)
			return
		}

		// Explicitly record upload timestamp in extended attributes
		setFileCreatedAttr(destFile, time.Now().UnixMilli())

		// Preserve client mtime if provided
		if i < len(mtimes) && mtimes[i] != "" {
			var ts int64
			if _, err := fmt.Sscanf(mtimes[i], "%d", &ts); err == nil && ts > 0 {
				mtime := time.UnixMilli(ts)
				os.Chtimes(destFile, mtime, mtime)
			}
		}

		uploaded = append(uploaded, finalName)
		// The new tag is reported straight away (it is read after the mtime was
		// applied), so a client does not have to re-list to learn it.
		if info, err := os.Stat(destFile); err == nil {
			etags[finalName] = fileETag(info)
		}
	}

	_ = os.Remove(spoolDir) // only removes it while it is empty

	if uploadID != "" {
		removeActiveUpload(uploadID)
	}

	resp := map[string]interface{}{
		"success":  true,
		"uploaded": uploaded,
		"etags":    etags,
	}
	if len(skipped) > 0 {
		resp["skipped"] = skipped
	}
	if len(uploaded) == 1 {
		if tag := etags[uploaded[0]]; tag != "" {
			w.Header().Set("ETag", tag)
			resp["etag"] = tag
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// firstFormValue returns the first value a multipart form sent for name.
func firstFormValue(values map[string][]string, name string) string {
	if v := values[name]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// resolveConflictFilename resolves duplicate filename collisions based on mode ("overwrite", "rename", "skip").
func resolveConflictFilename(dir, filename, mode string) (string, string, bool) {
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

// POST /api/fs/new or /api/fs/mkdir
func handleNewItem(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path    string `json:"path"`
		Name    string `json:"name"`
		Type    string `json:"type"` // "directory", "folder", "dir", or "file"
		Content string `json:"content,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid request payload")
		return
	}

	targetRel := req.Path
	if targetRel == "" {
		targetRel = "/"
	}
	if req.Name != "" {
		targetRel = filepath.ToSlash(filepath.Join(targetRel, req.Name))
	}
	if !strings.HasPrefix(targetRel, "/") {
		targetRel = "/" + targetRel
	}

	if targetRel == "" || targetRel == "/" {
		writeError(w, r, http.StatusBadRequest, "Item name is required")
		return
	}

	destPath, err := safePath(targetRel)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid path traversal")
		return
	}

	// Check if already exists
	if _, err := os.Stat(destPath); err == nil {
		writeError(w, r, http.StatusConflict, "A file or directory with this name already exists")
		return
	}

	isDir := strings.HasSuffix(r.URL.Path, "/mkdir") ||
		req.Type == "directory" ||
		req.Type == "folder" ||
		req.Type == "dir" ||
		strings.HasSuffix(targetRel, "/")

	if isDir {
		if err := os.MkdirAll(destPath, 0755); err != nil {
			writeError(w, r, http.StatusInternalServerError, "Failed to create directory")
			return
		}
	} else {
		// Ensure parent directory exists
		if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
			writeError(w, r, http.StatusInternalServerError, "Failed to create parent directory")
			return
		}
		if err := os.WriteFile(destPath, []byte(req.Content), 0644); err != nil {
			writeError(w, r, http.StatusInternalServerError, "Failed to create file")
			return
		}
	}

	setFileCreatedAttr(destPath, time.Now().UnixMilli())

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"path":    targetRel,
	})
}

// POST /api/fs/rename
func handleRename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Src     string `json:"src"`
		Dest    string `json:"dest"`
		Path    string `json:"path"`
		NewName string `json:"new_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid request payload")
		return
	}

	srcRel := req.Src
	if srcRel == "" {
		srcRel = req.Path
	}
	destRel := req.Dest
	if destRel == "" && req.NewName != "" {
		destRel = filepath.ToSlash(filepath.Join(filepath.Dir(srcRel), req.NewName))
	}

	if srcRel == "" || destRel == "" {
		writeError(w, r, http.StatusBadRequest, "Source path and new name required")
		return
	}

	srcPath, err := safePath(srcRel)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid source path")
		return
	}

	if _, ok := ifMatchTarget(r, srcPath); !ok {
		writeETagMismatch(w, r)
		return
	}

	destPath, err := safePath(destRel)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid destination path")
		return
	}

	if _, err := os.Stat(destPath); err == nil {
		writeError(w, r, http.StatusConflict, "An item with that name already exists")
		return
	}

	if err := os.Rename(srcPath, destPath); err != nil {
		writeError(w, r, http.StatusInternalServerError, "Failed to rename item")
		return
	}

	resp := map[string]interface{}{"success": true, "new_path": destRel}
	if info, err := os.Stat(destPath); err == nil && !info.IsDir() {
		tag := fileETag(info)
		w.Header().Set("ETag", tag)
		resp["etag"] = tag
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// POST /api/fs/copy
func handleCopy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Src   string   `json:"src"`
		Dest  string   `json:"dest"`
		Paths []string `json:"paths"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid request payload")
		return
	}

	destRel := req.Dest
	if destRel == "" {
		writeError(w, r, http.StatusBadRequest, "Destination path required")
		return
	}
	destPath, err := safePath(destRel)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid destination path")
		return
	}

	ifMatch := strings.TrimSpace(r.Header.Get("If-Match"))
	if ifMatch != "" && (req.Src == "" || len(req.Paths) > 0) {
		writeError(w, r, http.StatusBadRequest, "If-Match works on a single src copy only")
		return
	}

	if req.Src != "" {
		srcPath, err := safePath(req.Src)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "Invalid source path")
			return
		}
		if _, ok := ifMatchTarget(r, srcPath); !ok {
			writeETagMismatch(w, r)
			return
		}
		finalDest := destPath
		if fi, err := os.Stat(destPath); err == nil && fi.IsDir() {
			finalDest = filepath.Join(destPath, filepath.Base(srcPath))
		}
		if err := handleCopyInternal(srcPath, finalDest); err != nil {
			writeError(w, r, http.StatusInternalServerError, "Failed to copy item")
			return
		}
		resp := map[string]interface{}{"success": true}
		if info, err := os.Stat(finalDest); err == nil && !info.IsDir() {
			tag := fileETag(info)
			w.Header().Set("ETag", tag)
			resp["etag"] = tag
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
		return
	}

	for _, p := range req.Paths {
		srcPath, err := safePath(p)
		if err != nil {
			continue
		}
		finalDest := filepath.Join(destPath, filepath.Base(srcPath))
		_ = handleCopyInternal(srcPath, finalDest)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true})
}

type failedCutItem struct {
	Path  string `json:"path"`
	Error string `json:"error"`
	Code  string `json:"code"`
}

// POST /api/fs/cut
func handleCut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Src       string   `json:"src"`
		Dest      string   `json:"dest"`
		Paths     []string `json:"paths"`
		Overwrite bool     `json:"overwrite"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid request payload")
		return
	}

	destRel := req.Dest
	if destRel == "" {
		writeError(w, r, http.StatusBadRequest, "Destination path required")
		return
	}
	destPath, err := safePath(destRel)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid destination path")
		return
	}

	// If-Match refers to the item being moved, so it needs a single src.
	ifMatch := strings.TrimSpace(r.Header.Get("If-Match"))
	if ifMatch != "" && (req.Src == "" || len(req.Paths) > 0) {
		writeError(w, r, http.StatusBadRequest, "If-Match works on a single src move only")
		return
	}

	if req.Src == "" && len(req.Paths) == 0 {
		writeError(w, r, http.StatusBadRequest, "Source path or paths required")
		return
	}

	if req.Src != "" {
		srcPath, err := safePath(req.Src)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "Invalid source path")
			return
		}
		if _, err := os.Stat(srcPath); err != nil {
			writeFSError(w, r, err, "Failed to move item")
			return
		}
		if _, ok := ifMatchTarget(r, srcPath); !ok {
			writeETagMismatch(w, r)
			return
		}
		finalDest := destPath
		if fi, err := os.Stat(destPath); err == nil && fi.IsDir() {
			finalDest = filepath.Join(destPath, filepath.Base(srcPath))
		}
		if filepath.Clean(srcPath) != filepath.Clean(finalDest) {
			if _, err := os.Lstat(finalDest); err == nil {
				if !req.Overwrite {
					writeErrorCode(w, r, http.StatusConflict, "Destination item already exists", "destination_exists")
					return
				}
				_ = os.RemoveAll(finalDest)
			}
		}
		if err := os.Rename(srcPath, finalDest); err != nil {
			if copyErr := handleCopyInternal(srcPath, finalDest); copyErr != nil {
				writeFSError(w, r, copyErr, "Failed to move item")
				return
			}
			_ = os.RemoveAll(srcPath)
		}

		resp := map[string]interface{}{
			"success": true,
			"moved":   []string{req.Src},
		}
		if info, err := os.Stat(finalDest); err == nil && !info.IsDir() {
			tag := fileETag(info)
			w.Header().Set("ETag", tag)
			resp["etag"] = tag
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
		return
	}

	moved := []string{}
	var failed []failedCutItem

	for _, p := range req.Paths {
		srcPath, err := safePath(p)
		if err != nil {
			failed = append(failed, failedCutItem{
				Path:  p,
				Error: "Invalid source path",
				Code:  "invalid_path",
			})
			continue
		}
		if _, err := os.Stat(srcPath); err != nil {
			code := "not_found"
			if errors.Is(err, fs.ErrPermission) || os.IsPermission(err) {
				code = "permission_denied"
			}
			failed = append(failed, failedCutItem{
				Path:  p,
				Error: "Source item not found",
				Code:  code,
			})
			continue
		}
		finalDest := filepath.Join(destPath, filepath.Base(srcPath))
		if filepath.Clean(srcPath) != filepath.Clean(finalDest) {
			if _, err := os.Lstat(finalDest); err == nil {
				if !req.Overwrite {
					failed = append(failed, failedCutItem{
						Path:  p,
						Error: "Destination item already exists",
						Code:  "destination_exists",
					})
					continue
				}
				_ = os.RemoveAll(finalDest)
			}
		}
		if err := os.Rename(srcPath, finalDest); err != nil {
			if copyErr := handleCopyInternal(srcPath, finalDest); copyErr != nil {
				failed = append(failed, failedCutItem{
					Path:  p,
					Error: copyErr.Error(),
					Code:  "move_failed",
				})
				continue
			}
			_ = os.RemoveAll(srcPath)
		}
		moved = append(moved, p)
	}

	if failed == nil {
		failed = []failedCutItem{}
	}
	resp := map[string]interface{}{
		"success": len(failed) == 0,
		"moved":   moved,
		"failed":  failed,
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func handleCopyInternal(srcPath, destPath string) error {
	cleanSrc := filepath.Clean(srcPath)
	cleanDest := filepath.Clean(destPath)

	// Prevent infinite recursive copy when copying a directory into itself or a subfolder of itself
	if cleanDest == cleanSrc || strings.HasPrefix(cleanDest, cleanSrc+string(filepath.Separator)) {
		return fmt.Errorf("cannot copy a folder into itself or a subfolder of itself")
	}

	copySingleFile := func(src, dst string, mode os.FileMode, mtime time.Time) error {
		srcF, err := os.Open(src)
		if err != nil {
			return err
		}
		defer srcF.Close()

		dstF, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return err
		}
		defer dstF.Close()

		if _, err := io.Copy(dstF, srcF); err != nil {
			return err
		}
		_ = os.Chmod(dst, mode)
		_ = os.Chtimes(dst, mtime, mtime)
		setFileCreatedAttr(dst, time.Now().UnixMilli())
		return nil
	}

	srcInfo, err := os.Stat(srcPath)
	if err != nil {
		return err
	}

	if !srcInfo.IsDir() {
		// If destination is an existing directory, copy into it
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
			return os.MkdirAll(d, info.Mode())
		}

		return copySingleFile(path, d, info.Mode(), info.ModTime())
	})
}

// DELETE /api/fs/permanent
var (
	// errBadDeletePath and errDeleteRoot let removePermanently's callers answer
	// 400 and 403 without resolving the path twice.
	errBadDeletePath = errors.New("invalid path")
	errDeleteRoot    = errors.New("cannot delete the storage root")
)

// removePermanently deletes relPath outright, without the .trash detour, so
// the space is free right away.
func removePermanently(relPath string) error {
	fullPath, err := safePath(relPath)
	if err != nil {
		return fmt.Errorf("%w: %v", errBadDeletePath, err)
	}
	if filepath.Clean(fullPath) == filepath.Clean(rootDir) {
		return errDeleteRoot
	}
	return os.RemoveAll(fullPath)
}

func handlePermanentDelete(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" && (r.Method == http.MethodPost || r.Method == http.MethodDelete) {
		var req struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil && req.Path != "" {
			relPath = req.Path
		}
	}

	if relPath == "" {
		writeError(w, r, http.StatusBadRequest, "path parameter required")
		return
	}

	if err := removePermanently(relPath); err != nil {
		switch {
		case errors.Is(err, errBadDeletePath):
			writeError(w, r, http.StatusBadRequest, "Invalid file path")
		case errors.Is(err, errDeleteRoot):
			writeError(w, r, http.StatusForbidden, "Cannot delete root storage directory")
		default:
			writeError(w, r, http.StatusInternalServerError, "Failed to delete item")
		}
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true})
}

var (
	activeStreamsMu sync.Mutex
	activeStreams   = make(map[string]context.CancelFunc)
)

func registerStream(id string, cancel context.CancelFunc) {
	activeStreamsMu.Lock()
	defer activeStreamsMu.Unlock()
	activeStreams[id] = cancel
}

func unregisterStream(id string) {
	activeStreamsMu.Lock()
	defer activeStreamsMu.Unlock()
	delete(activeStreams, id)
}

func cancelStream(id string) bool {
	activeStreamsMu.Lock()
	defer activeStreamsMu.Unlock()
	if cancel, exists := activeStreams[id]; exists {
		cancel()
		delete(activeStreams, id)
		return true
	}
	return false
}

// POST/GET /api/fs/abort-stream?stream_id=<ID>
func handleAbortStream(w http.ResponseWriter, r *http.Request) {
	streamID := r.URL.Query().Get("stream_id")
	if streamID == "" {
		streamID = r.FormValue("stream_id")
	}
	if streamID != "" {
		cancelStream(streamID)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(`{"success":true}`))
}

type contextReadSeeker struct {
	ctx context.Context
	rs  io.ReadSeeker
}

func (c *contextReadSeeker) Read(p []byte) (n int, err error) {
	select {
	case <-c.ctx.Done():
		return 0, c.ctx.Err()
	default:
		return c.rs.Read(p)
	}
}

func (c *contextReadSeeker) Seek(offset int64, whence int) (int64, error) {
	select {
	case <-c.ctx.Done():
		return 0, c.ctx.Err()
	default:
		return c.rs.Seek(offset, whence)
	}
}

// GET /api/fs/raw?path=<FILE>&stream_id=<OPTIONAL_ID>
func handleRawFile(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		relPath = strings.TrimPrefix(r.URL.Path, "/files")
	}

	fullPath, err := safePath(relPath)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}

	file, err := os.Open(fullPath)
	if err != nil {
		writeFSError(w, r, err, "File not found")
		return
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		writeFSError(w, r, err, "File not found")
		return
	}
	if info.IsDir() {
		writeErrorCode(w, r, http.StatusBadRequest, "Cannot download directory as raw file", "is_directory")
		return
	}

	streamID := r.URL.Query().Get("stream_id")
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	if streamID != "" {
		registerStream(streamID, cancel)
		defer unregisterStream(streamID)
	}

	mimeType := resolveMimeType(info.Name())
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Content-Disposition", "inline")
	// Sandbox everything except PDFs (the browser's PDF viewer needs plugins,
	// which sandbox disables; it already runs isolated from the page).
	if mimeType != "application/pdf" {
		w.Header().Set("Content-Security-Policy", rawFileCSP)
	}
	w.Header().Set("Accept-Ranges", "bytes")
	// With an ETag, ServeContent answers If-Match (412 when the file changed)
	// and If-Range (full file instead of a stale range) itself.
	w.Header().Set("ETag", fileETag(info))

	crs := &contextReadSeeker{
		ctx: ctx,
		rs:  file,
	}

	// http.ServeContent handles HTTP Range requests natively for streaming!
	http.ServeContent(w, r.WithContext(ctx), info.Name(), info.ModTime(), crs)
}

func resolveMimeType(filename string) string {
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

// POST /api/fs/touch sets an item's modification time on its own. An upload
// can carry mtimes, but cp -p and file managers set the time after closing the
// file, so a pasted copy would otherwise keep the upload time. Honors If-Match
// and answers the new ETag, which the new mtime changes.
func handleSetTimes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path       string `json:"path"`
		MtimeMs    int64  `json:"mtime_ms"`
		ModifiedAt int64  `json:"modified_at"` // alias, same name the listing uses
		AtimeMs    int64  `json:"atime_ms"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if req.Path == "" {
		writeError(w, r, http.StatusBadRequest, "path required")
		return
	}
	mtimeMs := req.MtimeMs
	if mtimeMs == 0 {
		mtimeMs = req.ModifiedAt
	}
	if mtimeMs <= 0 && req.AtimeMs <= 0 {
		writeError(w, r, http.StatusBadRequest, "mtime_ms required (Unix milliseconds)")
		return
	}

	fullPath, err := safePath(req.Path)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid file path")
		return
	}
	if _, err := os.Stat(fullPath); err != nil {
		writeError(w, r, http.StatusNotFound, "Item not found")
		return
	}
	if _, ok := ifMatchTarget(r, fullPath); !ok {
		writeETagMismatch(w, r)
		return
	}

	// A zero time leaves that timestamp alone, so atime_ms is optional.
	var atime, mtime time.Time
	if req.AtimeMs > 0 {
		atime = time.UnixMilli(req.AtimeMs)
	}
	if mtimeMs > 0 {
		mtime = time.UnixMilli(mtimeMs)
	}
	if err := os.Chtimes(fullPath, atime, mtime); err != nil {
		writeError(w, r, http.StatusInternalServerError, "Failed to set the modification time")
		return
	}

	resp := map[string]interface{}{"success": true, "path": req.Path}
	if info, err := os.Stat(fullPath); err == nil {
		resp["modified_at"] = info.ModTime().UnixMilli()
		if !info.IsDir() {
			tag := fileETag(info)
			w.Header().Set("ETag", tag)
			resp["etag"] = tag
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// GET /api/fs/properties?path=<ITEM>
func handleProperties(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		relPath = "/"
	}

	fullPath, err := safePath(relPath)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid file path")
		return
	}

	fi, err := getFileInfo(fullPath, relPath, true)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "File not found")
		return
	}

	// For directories, calculate total recursive size
	if fi.IsDir {
		var totalSize int64 = 0
		filepath.Walk(fullPath, func(path string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() {
				totalSize += info.Size()
			}
			return nil
		})
		fi.SizeBytes = totalSize
		fi.Size = totalSize
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(fi)
}

// GET & POST /api/fs/content (for Text / Code editor)
func handleFileContent(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		relPath := r.URL.Query().Get("path")
		if relPath == "" {
			writeError(w, r, http.StatusBadRequest, "path required")
			return
		}
		fullPath, err := safePath(relPath)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "Invalid path")
			return
		}
		info, err := os.Stat(fullPath)
		if err != nil {
			writeError(w, r, http.StatusNotFound, "File not found")
			return
		}
		if info.IsDir() {
			writeError(w, r, http.StatusBadRequest, "Cannot view directory as text file")
			return
		}
		const maxEditorBytes = 5 * 1024 * 1024 // 5 MB max for text editor
		if info.Size() > maxEditorBytes {
			writeError(w, r, http.StatusRequestEntityTooLarge, "File exceeds maximum editable size (5 MB)")
			return
		}
		data, err := os.ReadFile(fullPath)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "Failed to read file")
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write(data)
		return
	}

	if r.Method == http.MethodPost {
		// Limit incoming body to 10MB to prevent memory exhaustion
		r.Body = http.MaxBytesReader(w, r.Body, 10*1024*1024)
		var req struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Path == "" {
			writeError(w, r, http.StatusBadRequest, "Invalid request payload")
			return
		}
		fullPath, err := safePath(req.Path)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "Invalid file path")
			return
		}

		if _, ok := ifMatchTarget(r, fullPath); !ok {
			writeETagMismatch(w, r)
			return
		}

		// Atomic write to temporary file and rename
		tmpPath := fullPath + ".tmp"
		if err := os.WriteFile(tmpPath, []byte(req.Content), 0644); err != nil {
			writeError(w, r, http.StatusInternalServerError, "Failed to save file")
			return
		}
		if err := os.Rename(tmpPath, fullPath); err != nil {
			_ = os.Remove(tmpPath)
			writeError(w, r, http.StatusInternalServerError, "Failed to commit file update")
			return
		}

		resp := map[string]interface{}{"success": true}
		if info, err := os.Stat(fullPath); err == nil {
			tag := fileETag(info)
			w.Header().Set("ETag", tag)
			resp["etag"] = tag
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
		return
	}

	writeError(w, r, http.StatusMethodNotAllowed, "Method not allowed")
}

// GET /api/fs/search?query=...&mode=file|dir&path=/&recursive=true
func handleSearch(w http.ResponseWriter, r *http.Request) {
	query := strings.ToLower(r.URL.Query().Get("query"))
	mode := r.URL.Query().Get("mode") // "file", "dir", or ""
	startPath := r.URL.Query().Get("path")
	if startPath == "" {
		startPath = "/"
	}

	fullStart, err := safePath(startPath)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid search path")
		return
	}

	var matches []FileInfo
	cleanRoot := filepath.Clean(rootDir)

	filepath.Walk(fullStart, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}

		// Skip root storage folder itself
		if filepath.Clean(path) == cleanRoot {
			return nil
		}

		// Skip .trash and .cache directories
		if info.IsDir() && (info.Name() == ".trash" || info.Name() == ".cache") {
			return filepath.SkipDir
		}
		if isOSJunk(info.Name()) {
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

		relPath := toRelPath(path)
		fi, err := getFileInfo(path, relPath)
		if err == nil {
			matches = append(matches, fi)
		}
		return nil
	})

	if matches == nil {
		matches = []FileInfo{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(matches)
}

// GET /api/fs/stats
// vaultTotals measures what the vault actually holds: the files a client can
// see, without the trash, the thumbnail cache or half-finished uploads.
// It walks the whole storage folder, so callers that run often should keep
// the answer rather than ask again (see webdav.go).
func vaultTotals() (totalBytes int64, fileCount, dirCount int) {
	cleanRoot := filepath.Clean(rootDir)
	filepath.Walk(rootDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if filepath.Clean(path) == cleanRoot {
			return nil
		}
		if info.IsDir() && (info.Name() == ".trash" || info.Name() == ".cache") {
			return filepath.SkipDir
		}
		if isOSJunk(info.Name()) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		// Uploads still being written are hidden from listings, so counting
		// them here would report files the client cannot see.
		if !info.IsDir() && strings.HasPrefix(info.Name(), uploadTempPrefix) {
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

func handleStats(w http.ResponseWriter, r *http.Request) {
	totalBytes, fileCount, dirCount := vaultTotals()

	// trash_bytes is what emptying the trash would free: the sizes the trash
	// manifests recorded when each item was moved there.
	trashedItems, _ := listTrashItems()
	var trashBytes int64
	for _, item := range trashedItems {
		trashBytes += item.SizeBytes
	}

	var diskTotal, diskFree, diskUsed uint64
	if total, avail, err := diskUsage(rootDir); err == nil {
		diskTotal = total
		diskFree = avail
		if diskTotal > diskFree {
			diskUsed = diskTotal - diskFree
		}
	}

	// What an upload may still use: disk_free_bytes is the plain statfs value,
	// upload_available_bytes takes the system reserve off it, and
	// max_upload_bytes is the smaller of that and max_upload_mb. Clients size
	// their uploads with max_upload_bytes and report the free space they offer
	// with upload_available_bytes.
	effectiveLimit, available := uploadLimit()
	if available < 0 {
		available = 0
	}
	if effectiveLimit < 0 {
		effectiveLimit = 0
	}

	tsOnline, tsDesc, tsURL := checkTailscaleStatus()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"total_bytes":            totalBytes,
		"vault_bytes":            totalBytes,
		"disk_total_bytes":       diskTotal,
		"disk_free_bytes":        diskFree,
		"disk_used_bytes":        diskUsed,
		"disk_reserve_bytes":     reserveBytes(),
		"upload_available_bytes": available,
		"max_upload_bytes":       effectiveLimit,
		"file_count":             fileCount,
		"dir_count":              dirCount,
		"trash_count":            len(trashedItems),
		"trash_bytes":            trashBytes,
		"max_upload_mb":          maxUploadMB,
		"tailscale": map[string]interface{}{
			"online":      tsOnline,
			"description": tsDesc,
			"url":         tsURL,
		},
	})
}

// GET /api/fs/download?paths=/docs,/photos (streams on-the-fly zip archive)
func handleDownloadArchive(w http.ResponseWriter, r *http.Request) {
	rawPaths := r.URL.Query()["paths"]
	if len(rawPaths) == 0 {
		if p := r.URL.Query().Get("path"); p != "" {
			rawPaths = []string{p}
		}
	}

	// Preferred form: one `paths` parameter per item (names may contain
	// commas). Legacy form: a single comma-joined value, used only when that
	// value is not itself an existing item.
	var targetPaths []string
	if len(rawPaths) == 1 && !itemExists(rawPaths[0]) {
		for _, part := range strings.Split(rawPaths[0], ",") {
			if part = strings.TrimSpace(part); part != "" {
				targetPaths = append(targetPaths, part)
			}
		}
	} else {
		for _, rp := range rawPaths {
			if rp != "" {
				targetPaths = append(targetPaths, rp)
			}
		}
	}

	if len(targetPaths) == 0 {
		writeError(w, r, http.StatusBadRequest, "No files or directories specified")
		return
	}

	// Single file download directly (unless the client explicitly asked for a zip)
	if len(targetPaths) == 1 && r.URL.Query().Get("zip") != "1" {
		fullPath, err := safePath(targetPaths[0])
		if err == nil {
			if info, err := os.Stat(fullPath); err == nil && !info.IsDir() {
				w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", info.Name()))
				http.ServeFile(w, r, fullPath)
				return
			}
		}
	}

	archiveName := "CloudVault-Export.zip"
	if len(targetPaths) == 1 {
		base := filepath.Base(targetPaths[0])
		if base != "/" && base != "." && base != "" {
			archiveName = base + ".zip"
		}
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", archiveName))

	zipWriter := zip.NewWriter(w)
	defer zipWriter.Close()

	for _, relP := range targetPaths {
		fullP, err := safePath(relP)
		if err != nil {
			continue
		}
		info, err := os.Stat(fullP)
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
			file, err := os.Open(fullP)
			if err == nil {
				_, _ = io.Copy(writer, file)
				_ = file.Close()
			}
			continue
		}

		// Directory: walk and add all entries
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
				file, err := os.Open(path)
				if err == nil {
					_, _ = io.Copy(writer, file)
					_ = file.Close()
				}
			}
			return nil
		})
	}
}
