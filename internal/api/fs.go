package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
)

// longFSRoutes are the /api/fs routes that stream, hash, transcode or wait:
// they do not count as short requests the background rescan makes way for.
var longFSRoutes = []string{"/upload", "/raw", "/download", "/archive", "/thumbnail", "/video", "/stream",
	"/changes", "/abort-stream", "/cancel-stream", "/checksum", "/batch"}

func isShortFSRoute(subpath string) bool {
	for _, p := range longFSRoutes {
		if subpath == p || strings.HasPrefix(subpath, p+"/") {
			return false
		}
	}
	return true
}

func (s *Server) dispatchFSAPI(w http.ResponseWriter, r *http.Request) {
	subpath := strings.TrimPrefix(r.URL.Path, "/api/fs")
	isGetOrHead := r.Method == http.MethodGet || r.Method == http.MethodHead
	if isShortFSRoute(subpath) {
		defer s.storage.BeginOp()() // the rescan waits while short requests run
	}

	if subpath == "" || subpath == "/" {
		if isGetOrHead {
			s.handleListDir(w, r)
			return
		}
		WriteError(w, r, http.StatusNotFound, "Not found")
		return
	}

	switch {
	case subpath == "/list" && isGetOrHead:
		s.handleListDir(w, r)
	case subpath == "/changes" && isGetOrHead:
		s.handleChanges(w, r)
	case subpath == "/tree" && isGetOrHead:
		s.handleTree(w, r)
	case subpath == "/stat" && r.Method == http.MethodPost:
		s.handleStat(w, r)
	case (subpath == "/upload" || subpath == "/upload/abort") && (r.Method == http.MethodDelete || (r.Method == http.MethodPost && subpath == "/upload/abort")):
		s.handleUploadAbort(w, r)
	case (subpath == "/upload/status" || subpath == "/upload/resume") && isGetOrHead:
		s.handleUploadStatus(w, r)
	case subpath == "/upload" && r.Method == http.MethodHead:
		s.handleUploadStatus(w, r)
	case (subpath == "/upload" || subpath == "/upload/resume") && r.Method == http.MethodPost:
		s.handleUpload(w, r)
	// These routes honour Idempotency-Key (idempotency.go); uploads do not, they
	// have their own resume logic.
	case (subpath == "/new" || subpath == "/mkdir") && r.Method == http.MethodPost:
		s.idempotent(s.handleNewItem)(w, r)
	case subpath == "/batch":
		AllowMethods(s.idempotent(s.handleBatch), http.MethodPost)(w, r)
	case subpath == "/rename" && r.Method == http.MethodPost:
		s.idempotent(s.handleRename)(w, r)
	case subpath == "/copy" && r.Method == http.MethodPost:
		s.idempotent(s.handleCopy)(w, r)
	case subpath == "/cut" && r.Method == http.MethodPost:
		s.idempotent(s.handleCut)(w, r)
	case strings.HasPrefix(subpath, "/trash"):
		AllowMethods(s.idempotent(s.handleTrashAPI), http.MethodGet, http.MethodHead, http.MethodPost, http.MethodDelete)(w, r)
	case (subpath == "/permanent" || subpath == "/delete"):
		AllowMethods(s.idempotent(s.handlePermanentDelete), http.MethodPost, http.MethodDelete)(w, r)
	case (subpath == "/abort-stream" || subpath == "/cancel-stream" || subpath == "/stream/abort"):
		AllowMethods(s.handleAbortStream, http.MethodPost, http.MethodDelete)(w, r)
	case (subpath == "/download" || subpath == "/archive") && isGetOrHead:
		s.handleDownloadArchive(w, r)
	case (subpath == "/raw" || strings.HasPrefix(subpath, "/raw/")) && isGetOrHead:
		s.handleRawFile(w, r)
	case subpath == "/thumbnail" && isGetOrHead:
		s.handleThumbnail(w, r)
	case (subpath == "/touch" || subpath == "/times") && r.Method == http.MethodPost:
		s.handleSetTimes(w, r)
	case subpath == "/properties" && isGetOrHead:
		s.handleProperties(w, r)
	case subpath == "/checksum":
		AllowMethods(s.handleChecksum, http.MethodGet, http.MethodHead, http.MethodPost)(w, r)
	case subpath == "/content":
		AllowMethods(s.handleFileContent, http.MethodGet, http.MethodPost)(w, r)
	case (subpath == "/video/stream" || subpath == "/stream") && isGetOrHead:
		s.handleVideoStream(w, r)
	case (subpath == "/video/info" || subpath == "/video-info") && isGetOrHead:
		s.handleVideoInfo(w, r)
	case (subpath == "/video/hls/index.m3u8" || subpath == "/video/hls/master.m3u8") && isGetOrHead:
		s.handleHLSPlaylist(w, r)
	case subpath == "/video/hls/segment" && isGetOrHead:
		s.handleHLSSegment(w, r)
	case subpath == "/video/hls" && r.Method == http.MethodDelete:
		s.handleHLSStop(w, r)
	case subpath == "/video/subtitles" && isGetOrHead:
		s.handleVideoSubtitles(w, r)
	case subpath == "/search" && isGetOrHead:
		s.handleSearch(w, r)
	case subpath == "/stats" && isGetOrHead:
		s.handleStats(w, r)
	default:
		WriteError(w, r, http.StatusNotFound, "Not found")
	}
}

func (s *Server) handleListDir(w http.ResponseWriter, r *http.Request) {
	targetRel, ok := s.readPath(w, r, r.URL.Query().Get("path"), queryID(r), "/")
	if !ok {
		return
	}

	includeItemCount := r.URL.Query().Get("item_count") == "1"
	cursor := r.URL.Query().Get("cursor")
	limit := 0
	if limitStr := r.URL.Query().Get("limit"); limitStr != "" {
		if l, err := strconv.Atoi(limitStr); err == nil && l > 0 {
			limit = l
		}
	}

	s.stampJournalPosition(w) // before the directory is read, see there

	// Nothing recorded since the listing was computed: answer without reading
	// the directory at all.
	if inm := r.Header.Get("If-None-Match"); inm != "" {
		if tag, next, _, ok := s.storage.CachedListETag(targetRel, includeItemCount, cursor, limit); ok && storage.CheckNoneMatch(inm, tag) {
			if next != "" {
				w.Header().Set("X-Next-Cursor", next)
			}
			w.Header().Set("ETag", tag)
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}

	result, nextCursor, listingETag, err := s.storage.ListDir(targetRel, includeItemCount, cursor, limit)
	if err != nil {
		WriteFSError(w, r, err, "Failed to read directory")
		return
	}

	if nextCursor != "" {
		w.Header().Set("X-Next-Cursor", nextCursor)
	}
	w.Header().Set("ETag", listingETag)

	if storage.CheckNoneMatch(r.Header.Get("If-None-Match"), listingETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

// addItemIDs adds the id and parent_id of an item to an answer (nothing while
// item IDs are off or the item has none).
func addItemIDs(resp map[string]any, ref storage.ItemRef) {
	if ref.ID == "" {
		return
	}
	resp["id"] = ref.ID
	if ref.ParentID != "" {
		resp["parent_id"] = ref.ParentID
	}
}

// itemIDMap turns the per-source-path refs of a multi-item operation into
// {path: id}; nil (and so omitted) while item IDs are off.
func itemIDMap(items map[string]storage.ItemRef) map[string]string {
	if len(items) == 0 {
		return nil
	}
	out := make(map[string]string, len(items))
	for p, ref := range items {
		out[refDisplay(p)] = ref.ID
	}
	return out
}

func (s *Server) handleNewItem(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path     string `json:"path"`
		ParentID string `json:"parent_id"`
		Name     string `json:"name"`
		Type     string `json:"type"`
		Content  string `json:"content,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if pathAndID(w, r, req.Path != "", req.ParentID) || !s.checkIDs(w, r, req.ParentID) {
		return
	}

	isDir := strings.HasSuffix(r.URL.Path, "/mkdir") ||
		req.Type == "directory" || req.Type == "folder" || req.Type == "dir"

	// The item is made at a path, or by name inside the folder with an id.
	var target string
	if req.ParentID != "" {
		if !storage.ValidItemName(req.Name) {
			WriteErrorCode(w, r, http.StatusBadRequest, "A single, valid item name is required", "invalid_name")
			return
		}
		target = storage.ItemRefDest(req.ParentID, req.Name)
	} else {
		target = req.Path
		if target == "" {
			target = "/"
		}
		if req.Name != "" {
			target = filepath.ToSlash(filepath.Join(target, req.Name))
		}
		if !strings.HasPrefix(target, "/") {
			target = "/" + target
		}
		if target == "" || target == "/" {
			WriteError(w, r, http.StatusBadRequest, "Item name is required")
			return
		}
		isDir = isDir || strings.HasSuffix(target, "/")
	}

	ctx, result := storage.WithOpResult(r.Context())
	if isDir {
		if err := s.storage.Mkdir(ctx, target); err != nil {
			WriteFSError(w, r, err, "Failed to create directory")
			return
		}
	} else {
		if err := s.storage.CreateFile(ctx, target, []byte(req.Content)); err != nil {
			s.writeFSError(w, r, err, "Failed to create file")
			return
		}
	}

	targetRel := target
	if req.ParentID != "" {
		targetRel = result.Path // where the operation put it
	}
	resp := map[string]any{
		"success": true,
		"path":    targetRel,
	}
	if result.ID != "" {
		addItemIDs(resp, result.ItemRef)
		if fi, err := s.storage.GetFileInfo(targetRel); err == nil { // the created item
			resp["item"] = fi
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleRename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Src          string `json:"src"`
		Dest         string `json:"dest"`
		Path         string `json:"path"`
		NewName      string `json:"new_name"`
		ID           string `json:"id"`
		Name         string `json:"name"`
		DestParentID string `json:"dest_parent_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if req.NewName == "" {
		req.NewName = req.Name
	}

	srcRel := req.Src
	if srcRel == "" {
		srcRel = req.Path
	}
	var destRel string
	byID := req.ID != ""
	switch {
	case pathAndID(w, r, srcRel != "" || req.Dest != "", req.ID) || !s.checkIDs(w, r, req.ID):
		return
	case byID && req.DestParentID != "":
		WriteErrorCode(w, r, http.StatusBadRequest, "A rename by id takes only a name; use cut to move the item to another folder", "invalid_request")
		return
	case byID:
		if !storage.ValidItemName(req.NewName) {
			WriteErrorCode(w, r, http.StatusBadRequest, "A single, valid new name is required", "invalid_name")
			return
		}
		srcRel, destRel = storage.ItemRefPath(req.ID), storage.ItemRefSibling(req.ID, req.NewName)
	default:
		destRel = req.Dest
		if destRel == "" && req.NewName != "" {
			destRel = filepath.ToSlash(filepath.Join(filepath.Dir(srcRel), req.NewName))
		}
		if srcRel == "" || destRel == "" {
			WriteError(w, r, http.StatusBadRequest, "Source path and new name required")
			return
		}
	}

	ctx, ok := dirSeqContext(w, r)
	if !ok {
		return
	}
	ifMatch := strings.TrimSpace(r.Header.Get("If-Match"))
	ctx, result := storage.WithOpResult(ctx)
	newETag, err := s.storage.Rename(ctx, srcRel, destRel, ifMatch)
	if err != nil {
		WriteFSError(w, r, err, "Failed to rename item")
		return
	}

	newPath := destRel
	if byID {
		newPath = result.Path
	}
	resp := map[string]any{"success": true, "new_path": newPath}
	addItemIDs(resp, result.ItemRef)
	if newETag != "" {
		w.Header().Set("ETag", newETag)
		resp["etag"] = newETag
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// moveTarget is what a copy or cut names: its sources and its destination, as
// the arguments the storage operations take (paths or ID references).
type moveTarget struct {
	src   string   // one source (empty with many)
	srcs  []string // many sources
	dest  string
	byID  bool // the sources are named by id
	multi bool
}

// moveRequest reads the source and destination fields shared by copy and cut.
// It answers the request and reports false when they are wrong.
func (s *Server) moveRequest(w http.ResponseWriter, r *http.Request, src, dest string, paths []string, id string, ids []string, destParentID, name string) (moveTarget, bool) {
	var t moveTarget
	byPath := src != "" || len(paths) > 0
	byID := id != "" || len(ids) > 0
	if (byPath && byID) || (dest != "" && destParentID != "") {
		WriteErrorCode(w, r, http.StatusBadRequest, "Give the item either by path or by id, not both", codePathAndID)
		return t, false
	}
	if id != "" && len(ids) > 0 {
		WriteErrorCode(w, r, http.StatusBadRequest, "Give id or ids, not both", "invalid_request")
		return t, false
	}
	if !s.checkIDs(w, r, append([]string{id, destParentID}, ids...)...) {
		return t, false
	}
	t.byID = byID
	t.multi = len(paths) > 0 || len(ids) > 0
	if name != "" && (dest != "" || t.multi || destParentID == "") {
		WriteErrorCode(w, r, http.StatusBadRequest, "name names the item inside dest_parent_id and works on a single item only", "invalid_request")
		return t, false
	}
	if destParentID != "" {
		t.dest = storage.ItemRefDest(destParentID, name)
	} else {
		t.dest = dest
	}
	if t.dest == "" {
		WriteError(w, r, http.StatusBadRequest, "Destination path required")
		return t, false
	}
	if name != "" && !storage.ValidItemName(name) {
		WriteErrorCode(w, r, http.StatusBadRequest, "A single, valid item name is required", "invalid_name")
		return t, false
	}
	switch {
	case id != "":
		t.src = storage.ItemRefPath(id)
	case len(ids) > 0:
		for _, one := range ids {
			t.srcs = append(t.srcs, storage.ItemRefPath(one))
		}
	default:
		t.src, t.srcs = src, paths
	}
	return t, true
}

func (s *Server) handleCopy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Src          string   `json:"src"`
		Dest         string   `json:"dest"`
		Paths        []string `json:"paths"`
		ID           string   `json:"id"`
		IDs          []string `json:"ids"`
		DestParentID string   `json:"dest_parent_id"`
		Name         string   `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid request payload")
		return
	}
	t, ok := s.moveRequest(w, r, req.Src, req.Dest, req.Paths, req.ID, req.IDs, req.DestParentID, req.Name)
	if !ok {
		return
	}

	ifMatch := strings.TrimSpace(r.Header.Get("If-Match"))
	if ifMatch != "" && (t.src == "" || t.multi) {
		WriteError(w, r, http.StatusBadRequest, "If-Match works on a single src copy only")
		return
	}

	ctx, result := storage.WithOpResult(r.Context())
	if t.src != "" && !t.multi {
		newETag, replacedID, err := s.storage.Copy(ctx, t.src, t.dest, ifMatch)
		if err != nil {
			s.writeFSError(w, r, err, "Failed to copy item")
			return
		}
		resp := map[string]any{"success": true, "replaced_trash_id": replacedID}
		addItemIDs(resp, result.ItemRef)
		if t.byID {
			resp["path"] = result.Path // where the copy is
		}
		if newETag != "" {
			w.Header().Set("ETag", newETag)
			resp["etag"] = newETag
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
		return
	}

	failed, replaced, err := s.storage.CopyMultiple(ctx, t.srcs, t.dest)
	if err != nil {
		s.writeFSError(w, r, err, "Failed to copy items")
		return
	}

	resp := map[string]any{"success": len(failed) == 0, "failed": failed}
	if ids := itemIDMap(result.Items); ids != nil {
		resp["ids"] = ids // the new item's id by source path (or source id)
	}
	if len(replaced) > 0 {
		resp["replaced_trash_ids"] = displayKeys(replaced)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleCut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Src          string   `json:"src"`
		Dest         string   `json:"dest"`
		Paths        []string `json:"paths"`
		Overwrite    bool     `json:"overwrite"`
		ID           string   `json:"id"`
		IDs          []string `json:"ids"`
		DestParentID string   `json:"dest_parent_id"`
		Name         string   `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if req.Src == "" && len(req.Paths) == 0 && req.ID == "" && len(req.IDs) == 0 {
		if req.Dest == "" && req.DestParentID == "" {
			WriteError(w, r, http.StatusBadRequest, "Destination path required")
			return
		}
		WriteError(w, r, http.StatusBadRequest, "Source path or paths required")
		return
	}
	t, ok := s.moveRequest(w, r, req.Src, req.Dest, req.Paths, req.ID, req.IDs, req.DestParentID, req.Name)
	if !ok {
		return
	}

	ifMatch := strings.TrimSpace(r.Header.Get("If-Match"))
	if ifMatch != "" && (t.src == "" || t.multi) {
		WriteError(w, r, http.StatusBadRequest, "If-Match works on a single src move only")
		return
	}
	if r.Header.Get(headerIfDirSeq) != "" && (t.src == "" || t.multi) {
		WriteError(w, r, http.StatusBadRequest, "If-Dir-Seq works on a single src move only")
		return
	}
	ctx, ok := dirSeqContext(w, r)
	if !ok {
		return
	}

	ctx, result := storage.WithOpResult(ctx)
	if t.src != "" && !t.multi {
		newETag, replacedID, err := s.storage.Cut(ctx, t.src, t.dest, req.Overwrite, ifMatch)
		if err != nil {
			WriteFSError(w, r, err, "Failed to move item")
			return
		}
		resp := map[string]any{
			"success":           true,
			"moved":             []string{refDisplay(t.src)},
			"replaced_trash_id": replacedID,
		}
		addItemIDs(resp, result.ItemRef)
		if t.byID {
			resp["path"] = result.Path // where the item is now
		}
		if newETag != "" {
			w.Header().Set("ETag", newETag)
			resp["etag"] = newETag
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
		return
	}

	moved, failed, replaced := s.storage.CutMultiple(ctx, t.srcs, t.dest, req.Overwrite)
	for i, p := range moved {
		moved[i] = refDisplay(p)
	}
	resp := map[string]any{
		"success": len(failed) == 0,
		"moved":   moved,
		"failed":  failed,
	}
	if ids := itemIDMap(result.Items); ids != nil {
		resp["ids"] = ids // the moved item's id by source path (or source id)
	}
	if len(replaced) > 0 {
		resp["replaced_trash_ids"] = displayKeys(replaced)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// displayKeys renames the keys of a per-source map from ID references to ids.
func displayKeys[V any](m map[string]V) map[string]V {
	out := make(map[string]V, len(m))
	for k, v := range m {
		out[refDisplay(k)] = v
	}
	return out
}

func (s *Server) handlePermanentDelete(w http.ResponseWriter, r *http.Request) {
	relPath, id := r.URL.Query().Get("path"), queryID(r)
	if relPath == "" && id == "" && (r.Method == http.MethodPost || r.Method == http.MethodDelete) {
		var req struct {
			Path string `json:"path"`
			ID   string `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
			relPath, id = req.Path, req.ID
		}
	}
	if pathAndID(w, r, relPath != "", id) || !s.checkIDs(w, r, id) {
		return
	}
	if relPath == "" && id == "" {
		WriteError(w, r, http.StatusBadRequest, "path required")
		return
	}

	ctx, ok := dirSeqContext(w, r)
	if !ok {
		return
	}
	ctx, result := storage.WithOpResult(ctx)
	if err := s.storage.RemovePermanently(ctx, srcArg(relPath, id)); err != nil {
		WriteFSError(w, r, err, "Failed to permanently delete item")
		return
	}

	resp := map[string]any{
		"success":   true,
		"permanent": true,
	}
	addItemIDs(resp, storage.ItemRef{ID: result.ID}) // the ID the delete retired
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleSetTimes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path       string `json:"path"`
		ID         string `json:"id"`
		MtimeMs    int64  `json:"mtime_ms"`
		ModifiedAt int64  `json:"modified_at"`
		AtimeMs    int64  `json:"atime_ms"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || (req.Path == "" && req.ID == "") {
		WriteError(w, r, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if pathAndID(w, r, req.Path != "", req.ID) || !s.checkIDs(w, r, req.ID) {
		return
	}
	mtimeMs := req.MtimeMs
	if mtimeMs == 0 {
		mtimeMs = req.ModifiedAt
	}
	if mtimeMs <= 0 && req.AtimeMs <= 0 {
		WriteError(w, r, http.StatusBadRequest, "mtime_ms required")
		return
	}

	ifMatch := strings.TrimSpace(r.Header.Get("If-Match"))
	modTime, newETag, err := s.storage.SetTimes(srcArg(req.Path, req.ID), req.AtimeMs, mtimeMs, ifMatch)
	if err != nil {
		WriteFSError(w, r, err, "Failed to set times")
		return
	}

	resp := map[string]any{"success": true, "path": req.Path, "modified_at": modTime}
	if req.ID != "" {
		resp["id"] = req.ID
		if rel, err := s.storage.ResolveItemPath(req.ID); err == nil {
			resp["path"] = rel
		}
	}
	if newETag != "" {
		w.Header().Set("ETag", newETag)
		resp["etag"] = newETag
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleProperties(w http.ResponseWriter, r *http.Request) {
	relPath, ok := s.readPath(w, r, r.URL.Query().Get("path"), queryID(r), "/")
	if !ok {
		return
	}

	s.stampJournalPosition(w) // before the item is read, see there
	dirSeq := s.storage.DirSeq(relPath)
	fi, err := s.storage.GetFileInfo(relPath, true)
	if err != nil {
		WriteFSError(w, r, err, "Failed to get properties")
		return
	}
	fi.DirSeq = &dirSeq

	// A file's SHA-256 is included when it is free to give: already recorded,
	// or small enough to read right now. Bigger files use /api/fs/checksum.
	if !fi.IsDir {
		if fullPath, pathErr := s.storage.SafePath(relPath); pathErr == nil {
			fi.SHA256, fi.Damaged = s.cheapSHA256(r.Context(), fullPath, fi.SizeBytes)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(fi)
}

// inlineChecksumMaxBytes is the largest file whose SHA-256 /api/fs/properties
// will compute while the request waits.
const inlineChecksumMaxBytes = 32 << 20

// cheapSHA256 returns the file's SHA-256 if it is recorded or the file is small
// enough to hash inline (an empty string otherwise), and whether the file is
// marked damaged.
func (s *Server) cheapSHA256(ctx context.Context, fullPath string, size int64) (sum string, damaged bool) {
	if info, err := os.Stat(fullPath); err == nil {
		if rec := storage.RecordedChecksum(fullPath, info); rec.SHA256 != "" {
			return rec.SHA256, rec.Damaged
		}
	}
	if size > inlineChecksumMaxBytes {
		return "", false
	}
	res, err := storage.CheckFile(ctx, fullPath, storage.CheckOptions{})
	if err != nil {
		return "", false
	}
	return res.SHA256, res.Damaged
}

// queryFlag reads a boolean query parameter written as 1 or true.
func queryFlag(r *http.Request, name string) bool {
	v := r.URL.Query().Get(name)
	return v == "1" || v == "true"
}

// handleChecksum returns the SHA-256 of a file, hashing it if no valid one is
// recorded. refresh=1 hashes it again, which is how silent damage to a stored
// file is found: if the bytes no longer match the record the record is kept,
// the file is marked damaged and the answer says so (changed, damaged,
// previous_sha256). POST with refresh=1&accept=1 [&sha256=<hash to keep>] makes
// the server adopt what is on disk now and clear the mark.
func (s *Server) handleChecksum(w http.ResponseWriter, r *http.Request) {
	relPath, id := r.URL.Query().Get("path"), queryID(r)
	if relPath == "" && id == "" {
		WriteError(w, r, http.StatusBadRequest, "path required")
		return
	}
	relPath, ok := s.readPath(w, r, relPath, id, "")
	if !ok {
		return
	}
	fullPath, err := s.storage.SafePath(relPath)
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}
	opts := storage.CheckOptions{Refresh: queryFlag(r, "refresh"), Accept: queryFlag(r, "accept")}
	switch {
	case opts.Accept && r.Method != http.MethodPost:
		WriteErrorCode(w, r, http.StatusBadRequest, "accept=1 changes what the server vouches for, so it needs POST", "accept_requires_post")
		return
	case r.Method == http.MethodPost && !opts.Accept:
		WriteErrorCode(w, r, http.StatusBadRequest, "POST is only for accept=1", "invalid_request")
		return
	case opts.Accept && !opts.Refresh:
		WriteErrorCode(w, r, http.StatusBadRequest, "accept=1 needs refresh=1", "accept_requires_refresh")
		return
	}
	if v := r.URL.Query().Get("sha256"); v != "" {
		if !opts.Accept {
			WriteErrorCode(w, r, http.StatusBadRequest, "sha256 is only used with accept=1", "invalid_request")
			return
		}
		if opts.Expect, err = storage.NormalizeSHA256(v); err != nil {
			WriteErrorCode(w, r, http.StatusBadRequest, "sha256 must be 64 hexadecimal characters", "invalid_checksum")
			return
		}
	}

	res, err := storage.CheckFile(r.Context(), fullPath, opts)
	if err != nil {
		switch {
		case errors.Is(err, storage.ErrNotAFile):
			WriteError(w, r, http.StatusBadRequest, "Checksums are only available for files")
		case errors.Is(err, storage.ErrAcceptMismatch):
			WriteErrorCode(w, r, http.StatusConflict, "The file no longer hashes to the checksum you asked to keep", "accept_mismatch")
		case errors.Is(err, storage.ErrFileChanged):
			WriteErrorCode(w, r, http.StatusConflict, "The file changed while it was being read; try again", "file_changed")
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		default:
			WriteFSError(w, r, err, "Failed to checksum file")
		}
		return
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		WriteFSError(w, r, err, "Failed to checksum file")
		return
	}
	switch {
	case res.NewlyDamaged:
		diag.LogError("INTEGRITY", nil, "%s is damaged: it hashes to %s but %s was recorded and its size and time are unchanged", relPath, res.DamagedSum, res.Previous)
	case res.Accepted:
		diag.LogInfo("INTEGRITY", "%s: the checksum of the bytes on disk (%s) was accepted", relPath, res.SHA256)
	}

	resp := map[string]any{
		"path":       relPath,
		"algorithm":  "sha256",
		"sha256":     res.SHA256,
		"size_bytes": info.Size(),
		"etag":       storage.FileETag(info),
		"cached":     res.Cached,
		"changed":    res.Changed,
		"damaged":    res.Damaged,
	}
	if res.Previous != "" {
		resp["previous_sha256"] = res.Previous
	}
	if res.Damaged {
		resp["damaged_sha256"] = res.DamagedSum
		resp["damaged_at"] = res.DamagedAt
	}
	if res.Accepted {
		resp["accepted"] = true
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleFileContent(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		relPath, id := r.URL.Query().Get("path"), queryID(r)
		if relPath == "" && id == "" {
			WriteError(w, r, http.StatusBadRequest, "path required")
			return
		}
		relPath, ok := s.readPath(w, r, relPath, id, "")
		if !ok {
			return
		}
		data, err := s.storage.ReadFile(relPath, 5*1024*1024)
		if err != nil {
			WriteFSError(w, r, err, "Failed to read file")
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write(data)
		return
	}

	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 10*1024*1024)
		var req struct {
			Path    string `json:"path"`
			ID      string `json:"id"`
			Content string `json:"content"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || (req.Path == "" && req.ID == "") {
			WriteError(w, r, http.StatusBadRequest, "Invalid request payload")
			return
		}
		if pathAndID(w, r, req.Path != "", req.ID) || !s.checkIDs(w, r, req.ID) {
			return
		}
		ifMatch := strings.TrimSpace(r.Header.Get("If-Match"))
		newETag, err := s.storage.WriteFile(srcArg(req.Path, req.ID), []byte(req.Content), ifMatch)
		if err != nil {
			s.writeFSError(w, r, err, "Failed to save file")
			return
		}
		resp := map[string]any{"success": true}
		if newETag != "" {
			w.Header().Set("ETag", newETag)
			resp["etag"] = newETag
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
		return
	}

	WriteError(w, r, http.StatusMethodNotAllowed, "Method not allowed")
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("query")
	mode := r.URL.Query().Get("mode")
	startPath, ok := s.readPath(w, r, r.URL.Query().Get("path"), queryID(r), "/")
	if !ok {
		return
	}

	matches, err := s.storage.Search(startPath, query, mode)
	if err != nil {
		WriteFSError(w, r, err, "Failed to search")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(matches)
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	stats, err := s.storage.Stats()
	if err != nil {
		WriteFSError(w, r, err, "Failed to retrieve stats")
		return
	}

	tsStatus := s.tailscale.Status()

	resp := map[string]any{
		"total_bytes":            stats.TotalBytes,
		"vault_bytes":            stats.VaultBytes,
		"disk_total_bytes":       stats.DiskTotalBytes,
		"disk_free_bytes":        stats.DiskFreeBytes,
		"disk_used_bytes":        stats.DiskUsedBytes,
		"disk_reserve_bytes":     stats.DiskReserveBytes,
		"upload_available_bytes": stats.UploadAvailableBytes,
		"storage_mode":           stats.StorageMode,
		"storage_limit_bytes":    stats.StorageLimitBytes,
		"storage_used_bytes":     stats.StorageUsedBytes,
		"file_count":             stats.FileCount,
		"dir_count":              stats.DirCount,
		"trash_count":            stats.TrashCount,
		"trash_bytes":            stats.TrashBytes,
		"upload_workers":         config.NormalizeUploadWorkers(s.config().UploadWorkers),
		"upload_workers_mode":    config.NormalizeUploadWorkersMode(s.config().UploadWorkersMode),
		"cpu_cores":              runtime.NumCPU(),
		"tailscale": map[string]any{
			"online":      tsStatus.Connected,
			"description": tsStatus.BackendState,
			"url":         tsStatus.ServeURL,
		},
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleDownloadArchive(w http.ResponseWriter, r *http.Request) {
	rawPaths := r.URL.Query()["paths"]
	if len(rawPaths) == 0 {
		if p := r.URL.Query().Get("path"); p != "" {
			rawPaths = []string{p}
		}
	}

	// Items named by id (`ops-by-id`): `id`, and `ids` repeated or separated by commas.
	var ids []string
	if id := queryID(r); id != "" {
		ids = append(ids, id)
	}
	for _, v := range r.URL.Query()["ids"] {
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				ids = append(ids, part)
			}
		}
	}
	if len(rawPaths) > 0 && len(ids) > 0 {
		WriteErrorCode(w, r, http.StatusBadRequest, "Give the items either by path or by id, not both", codePathAndID)
		return
	}
	if !s.checkIDs(w, r, ids...) {
		return
	}

	var targetPaths []string
	if len(ids) > 0 {
		for _, id := range ids {
			rel, err := s.storage.ResolveItemPath(id)
			if err != nil {
				WriteFSError(w, r, err, "File not found")
				return
			}
			targetPaths = append(targetPaths, rel)
		}
	} else if len(rawPaths) == 1 && !s.storage.ItemExists(rawPaths[0]) {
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
		WriteError(w, r, http.StatusBadRequest, "No files or directories specified")
		return
	}

	if len(targetPaths) == 1 && r.URL.Query().Get("zip") != "1" {
		fullPath, err := s.storage.SafePath(targetPaths[0])
		if err == nil {
			if f, err := s.storage.OpenFull(fullPath); err == nil {
				if info, err := f.Stat(); err == nil && !info.IsDir() {
					defer f.Close()
					name := filepath.Base(fullPath) // an opened link reports its target's name
					w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
					http.ServeContent(w, r, name, info.ModTime(), f)
					return
				}
				_ = f.Close()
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

	_ = s.storage.WriteZipArchive(w, targetPaths)
}
