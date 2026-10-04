package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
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
}

func safePath(relPath string) (string, error) {
	clean := filepath.Clean("/" + relPath)
	if strings.Contains(clean, "..") {
		return "", fmt.Errorf("invalid path traversal")
	}
	target := filepath.Join(rootDir, filepath.FromSlash(clean))
	cleanRoot := filepath.Clean(rootDir)
	if !strings.HasPrefix(target, cleanRoot) {
		return "", fmt.Errorf("path escapes root directory")
	}
	return target, nil
}

func toRelPath(fullPath string) string {
	rel, err := filepath.Rel(rootDir, fullPath)
	if err != nil || rel == "." {
		return "/"
	}
	return "/" + filepath.ToSlash(rel)
}

func getFileInfo(fullPath, relPath string) (FileInfo, error) {
	info, err := os.Stat(fullPath)
	if err != nil {
		return FileInfo{}, err
	}

	var createdAt int64 = info.ModTime().UnixMilli()
	var modifiedAt int64 = info.ModTime().UnixMilli()
	permStr := fmt.Sprintf("%s (%04o)", info.Mode().String(), info.Mode().Perm())

	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		createdAt = time.Unix(stat.Ctim.Sec, stat.Ctim.Nsec).UnixMilli()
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

	return FileInfo{
		Name:        info.Name(),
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
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusBadRequest)
		return
	}

	entries, err := os.ReadDir(fullPath)
	if err != nil {
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusInternalServerError)
		return
	}

	var result []FileInfo
	cleanRoot := filepath.Clean(rootDir)

	for _, entry := range entries {
		// Hide .trash and .cache from standard browsing in root directory
		if fullPath == cleanRoot && (entry.Name() == ".trash" || entry.Name() == ".cache") {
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

// POST /api/fs/upload
func handleUpload(w http.ResponseWriter, r *http.Request) {
	// Check max upload size
	maxBytes := maxUploadMB * 1024 * 1024
	if r.ContentLength > maxBytes {
		http.Error(w, fmt.Sprintf(`{"error":"Upload exceeds max-upload limit of %d MB"}`, maxUploadMB), http.StatusRequestEntityTooLarge)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)

	// Buffer up to 32MB in RAM, rest in temp files
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusBadRequest)
		return
	}

	targetPath := r.FormValue("path")
	if targetPath == "" {
		targetPath = "/"
	}

	destDir, err := safePath(targetPath)
	if err != nil {
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusBadRequest)
		return
	}

	if err := os.MkdirAll(destDir, 0755); err != nil {
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusInternalServerError)
		return
	}

	files := r.MultipartForm.File["files"]
	mtimes := r.MultipartForm.Value["mtimes"]

	var uploaded []string

	for i, fileHeader := range files {
		file, err := fileHeader.Open()
		if err != nil {
			http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusInternalServerError)
			return
		}

		cleanFilename := filepath.Base(fileHeader.Filename)
		destFile := filepath.Join(destDir, cleanFilename)

		out, err := os.OpenFile(destFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
		if err != nil {
			file.Close()
			http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusInternalServerError)
			return
		}

		if _, err := io.Copy(out, file); err != nil {
			out.Close()
			file.Close()
			http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusInternalServerError)
			return
		}
		out.Close()
		file.Close()

		// Preserve client mtime if provided
		if i < len(mtimes) && mtimes[i] != "" {
			var ts int64
			if _, err := fmt.Sscanf(mtimes[i], "%d", &ts); err == nil && ts > 0 {
				mtime := time.UnixMilli(ts)
				os.Chtimes(destFile, mtime, mtime)
			}
		}

		uploaded = append(uploaded, cleanFilename)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success":  true,
		"uploaded": uploaded,
	})
}

// POST /api/fs/new
func handleNewItem(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path    string `json:"path"`
		Type    string `json:"type"` // "directory" or "file"
		Content string `json:"content,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Path == "" {
		http.Error(w, `{"error":"Invalid request payload, path required"}`, http.StatusBadRequest)
		return
	}

	destPath, err := safePath(req.Path)
	if err != nil {
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusBadRequest)
		return
	}

	if req.Type == "directory" || strings.HasSuffix(req.Path, "/") {
		if err := os.MkdirAll(destPath, 0755); err != nil {
			http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusInternalServerError)
			return
		}
	} else {
		// Ensure parent directory exists
		if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
			http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusInternalServerError)
			return
		}
		if err := os.WriteFile(destPath, []byte(req.Content), 0644); err != nil {
			http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusInternalServerError)
			return
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true})
}

// POST /api/fs/rename
func handleRename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Src  string `json:"src"`
		Dest string `json:"dest"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Src == "" || req.Dest == "" {
		http.Error(w, `{"error":"Invalid request payload, src and dest required"}`, http.StatusBadRequest)
		return
	}

	srcPath, err := safePath(req.Src)
	if err != nil {
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusBadRequest)
		return
	}

	destPath, err := safePath(req.Dest)
	if err != nil {
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusBadRequest)
		return
	}

	if err := os.Rename(srcPath, destPath); err != nil {
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true})
}

// POST /api/fs/copy
func handleCopy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Src  string `json:"src"`
		Dest string `json:"dest"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Src == "" || req.Dest == "" {
		http.Error(w, `{"error":"Invalid request payload, src and dest required"}`, http.StatusBadRequest)
		return
	}

	srcPath, err := safePath(req.Src)
	if err != nil {
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusBadRequest)
		return
	}

	destPath, err := safePath(req.Dest)
	if err != nil {
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusBadRequest)
		return
	}

	err = filepath.Walk(srcPath, func(path string, info os.FileInfo, err error) error {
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

		srcF, err := os.Open(path)
		if err != nil {
			return err
		}
		defer srcF.Close()

		dstF, err := os.OpenFile(d, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
		if err != nil {
			return err
		}
		defer dstF.Close()

		if _, err := io.Copy(dstF, srcF); err != nil {
			return err
		}

		// Replicate POSIX permissions and timestamps
		os.Chmod(d, info.Mode())
		os.Chtimes(d, info.ModTime(), info.ModTime())
		return nil
	})

	if err != nil {
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true})
}

// POST /api/fs/cut
func handleCut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Src  string `json:"src"`
		Dest string `json:"dest"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Src == "" || req.Dest == "" {
		http.Error(w, `{"error":"Invalid request payload, src and dest required"}`, http.StatusBadRequest)
		return
	}

	srcPath, err := safePath(req.Src)
	if err != nil {
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusBadRequest)
		return
	}

	destPath, err := safePath(req.Dest)
	if err != nil {
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusBadRequest)
		return
	}

	// Try atomic rename
	if err := os.Rename(srcPath, destPath); err != nil {
		// Fallback for cross-device: copy and remove
		errCopy := handleCopyInternal(srcPath, destPath)
		if errCopy != nil {
			http.Error(w, `{"error":"`+errCopy.Error()+`"}`, http.StatusInternalServerError)
			return
		}
		os.RemoveAll(srcPath)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true})
}

func handleCopyInternal(srcPath, destPath string) error {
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

		srcF, err := os.Open(path)
		if err != nil {
			return err
		}
		defer srcF.Close()

		dstF, err := os.OpenFile(d, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
		if err != nil {
			return err
		}
		defer dstF.Close()

		if _, err := io.Copy(dstF, srcF); err != nil {
			return err
		}

		os.Chmod(d, info.Mode())
		os.Chtimes(d, info.ModTime(), info.ModTime())
		return nil
	})
}

// DELETE /api/fs/permanent
func handlePermanentDelete(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" && r.Method == http.MethodPost || r.Method == http.MethodDelete {
		var req struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil && req.Path != "" {
			relPath = req.Path
		}
	}

	if relPath == "" {
		http.Error(w, `{"error":"path parameter required"}`, http.StatusBadRequest)
		return
	}

	fullPath, err := safePath(relPath)
	if err != nil {
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusBadRequest)
		return
	}

	// Never allow deleting rootDir itself
	if filepath.Clean(fullPath) == filepath.Clean(rootDir) {
		http.Error(w, `{"error":"Cannot delete root storage directory"}`, http.StatusForbidden)
		return
	}

	if err := os.RemoveAll(fullPath); err != nil {
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusInternalServerError)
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
		http.Error(w, "Invalid path", http.StatusBadRequest)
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
	w.Header().Set("Accept-Ranges", "bytes")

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
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusBadRequest)
		return
	}

	fi, err := getFileInfo(fullPath, relPath)
	if err != nil {
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusNotFound)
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
			http.Error(w, "path required", http.StatusBadRequest)
			return
		}
		fullPath, err := safePath(relPath)
		if err != nil {
			http.Error(w, "Invalid path", http.StatusBadRequest)
			return
		}
		data, err := os.ReadFile(fullPath)
		if err != nil {
			http.Error(w, "Failed to read file", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write(data)
		return
	}

	if r.Method == http.MethodPost {
		var req struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Path == "" {
			http.Error(w, `{"error":"Invalid request payload"}`, http.StatusBadRequest)
			return
		}
		fullPath, err := safePath(req.Path)
		if err != nil {
			http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusBadRequest)
			return
		}
		if err := os.WriteFile(fullPath, []byte(req.Content), 0644); err != nil {
			http.Error(w, `{"error":"Failed to save file"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"success": true})
		return
	}

	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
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
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusBadRequest)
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

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"total_bytes":   totalBytes,
		"file_count":    fileCount,
		"dir_count":     dirCount,
		"trash_count":   len(trashedItems),
		"max_upload_mb": maxUploadMB,
	})
}
