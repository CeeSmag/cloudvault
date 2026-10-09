package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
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
}

// fileETag is a strong version tag for a file: size and modification time.
// It changes whenever the content is rewritten, so clients can resume a
// download with If-Range / If-Match without mixing two versions.
func fileETag(info os.FileInfo) string {
	return fmt.Sprintf("\"%d-%d\"", info.Size(), info.ModTime().UnixNano())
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

func getFileInfo(fullPath, relPath string) (FileInfo, error) {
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
	if info.IsDir() {
		if entries, err := os.ReadDir(fullPath); err == nil {
			for _, e := range entries {
				if e.Name() != ".trash" && e.Name() != ".cache" {
					itemCount++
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

	entries, err := os.ReadDir(fullPath)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "Failed to read directory")
		return
	}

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

		childFullPath := filepath.Join(fullPath, entry.Name())
		childRelPath := filepath.ToSlash(filepath.Join(targetRel, entry.Name()))
		if !strings.HasPrefix(childRelPath, "/") {
			childRelPath = "/" + childRelPath
		}

		fi, err := getFileInfo(childFullPath, childRelPath)
		if err == nil {
			result = append(result, fi)
		}
	}

	if result == nil {
		result = []FileInfo{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}

// uploadTempPrefix names the temporary files handleUpload writes before it
// renames them into place. handleListDir hides them while an upload is running.
const uploadTempPrefix = ".cv-upload-"

// uploadCopy writes one uploaded part into its temporary file. It is a package
// variable so tests can simulate a write failure such as ENOSPC.
var uploadCopy = io.Copy

// failUploadWrite discards the temporary file and answers with 507 plus the
// "insufficient_storage" code when the disk was full, or a generic 500.
func failUploadWrite(w http.ResponseWriter, r *http.Request, tmpPath string, err error) {
	_ = os.Remove(tmpPath)
	if errors.Is(err, syscall.ENOSPC) {
		writeErrorCode(w, r, http.StatusInsufficientStorage, "Not enough free space to store the upload", "insufficient_storage")
		return
	}
	writeError(w, r, http.StatusInternalServerError, "Failed to save uploaded file content")
}

// POST /api/fs/upload
func handleUpload(w http.ResponseWriter, r *http.Request) {
	// Check max upload size
	maxBytes := maxUploadMB * 1024 * 1024
	if r.ContentLength > maxBytes {
		writeError(w, r, http.StatusRequestEntityTooLarge, fmt.Sprintf("Upload exceeds the %d MB limit", maxUploadMB))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)

	// Buffer up to 32MB in RAM, rest in temp files
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, r, http.StatusBadRequest, "Failed to parse upload payload")
		return
	}

	targetPath := r.FormValue("path")
	if targetPath == "" {
		targetPath = "/"
	}

	destDir, err := safePath(targetPath)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid destination path")
		return
	}

	if err := os.MkdirAll(destDir, 0755); err != nil {
		writeError(w, r, http.StatusInternalServerError, "Failed to create destination directory")
		return
	}

	files := r.MultipartForm.File["files"]
	mtimes := r.MultipartForm.Value["mtimes"]

	conflictMode := r.FormValue("conflict") // "overwrite", "rename", "skip"
	if conflictMode == "" {
		conflictMode = "overwrite"
	}

	var uploaded []string

	for i, fileHeader := range files {
		file, err := fileHeader.Open()
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "Failed to read uploaded file")
			return
		}

		cleanFilename := filepath.Base(fileHeader.Filename)
		destFile, finalName, ok := resolveConflictFilename(destDir, cleanFilename, conflictMode)
		if !ok {
			file.Close()
			continue // Skipped due to conflict=skip
		}

		// Write to a temporary file in the destination directory, then rename it
		// into place, so a half-written upload is never visible under its final
		// name and nothing partial survives a failure.
		out, err := os.CreateTemp(destDir, uploadTempPrefix+"*")
		if err != nil {
			file.Close()
			writeError(w, r, http.StatusInternalServerError, "Failed to write uploaded file")
			return
		}
		tmpPath := out.Name()

		if _, err := uploadCopy(out, file); err != nil {
			out.Close()
			file.Close()
			failUploadWrite(w, r, tmpPath, err)
			return
		}
		if err := out.Close(); err != nil {
			file.Close()
			failUploadWrite(w, r, tmpPath, err)
			return
		}
		file.Close()

		// os.CreateTemp makes the file 0600; keep the 0644 uploads used to get.
		if err := os.Chmod(tmpPath, 0644); err != nil {
			failUploadWrite(w, r, tmpPath, err)
			return
		}
		if err := os.Rename(tmpPath, destFile); err != nil {
			failUploadWrite(w, r, tmpPath, err)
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
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success":  true,
		"uploaded": uploaded,
	})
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

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "new_path": destRel})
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

	if req.Src != "" {
		srcPath, err := safePath(req.Src)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "Invalid source path")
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

// POST /api/fs/cut
func handleCut(w http.ResponseWriter, r *http.Request) {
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

	if req.Src != "" {
		srcPath, err := safePath(req.Src)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "Invalid source path")
			return
		}
		finalDest := destPath
		if fi, err := os.Stat(destPath); err == nil && fi.IsDir() {
			finalDest = filepath.Join(destPath, filepath.Base(srcPath))
		}
		if err := os.Rename(srcPath, finalDest); err != nil {
			if copyErr := handleCopyInternal(srcPath, finalDest); copyErr != nil {
				writeError(w, r, http.StatusInternalServerError, "Failed to move item")
				return
			}
			_ = os.RemoveAll(srcPath)
		}
	}

	for _, p := range req.Paths {
		srcPath, err := safePath(p)
		if err != nil {
			continue
		}
		finalDest := filepath.Join(destPath, filepath.Base(srcPath))
		if err := os.Rename(srcPath, finalDest); err != nil {
			if copyErr := handleCopyInternal(srcPath, finalDest); copyErr == nil {
				_ = os.RemoveAll(srcPath)
			}
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true})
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

	fullPath, err := safePath(relPath)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid file path")
		return
	}

	// Never allow deleting rootDir itself
	if filepath.Clean(fullPath) == filepath.Clean(rootDir) {
		writeError(w, r, http.StatusForbidden, "Cannot delete root storage directory")
		return
	}

	if err := os.RemoveAll(fullPath); err != nil {
		writeError(w, r, http.StatusInternalServerError, "Failed to delete item")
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
		http.NotFound(w, r)
		return
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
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

	fi, err := getFileInfo(fullPath, relPath)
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

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"success": true})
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
func handleStats(w http.ResponseWriter, r *http.Request) {
	var totalBytes int64 = 0
	var fileCount int = 0
	var dirCount int = 0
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

		if info.IsDir() {
			dirCount++
		} else {
			fileCount++
			totalBytes += info.Size()
		}
		return nil
	})

	trashedItems, _ := listTrashItems()

	var diskTotal, diskFree, diskUsed uint64
	var stat syscall.Statfs_t
	if err := syscall.Statfs(rootDir, &stat); err == nil {
		diskTotal = stat.Blocks * uint64(stat.Bsize)
		diskFree = stat.Bavail * uint64(stat.Bsize)
		if diskTotal > diskFree {
			diskUsed = diskTotal - diskFree
		}
	}

	tsOnline, tsDesc, tsURL := checkTailscaleStatus()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"total_bytes":      totalBytes,
		"vault_bytes":      totalBytes,
		"disk_total_bytes": diskTotal,
		"disk_free_bytes":  diskFree,
		"disk_used_bytes":  diskUsed,
		"file_count":       fileCount,
		"dir_count":        dirCount,
		"trash_count":      len(trashedItems),
		"max_upload_mb":    maxUploadMB,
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
