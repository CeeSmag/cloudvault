package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"cloudvault/internal/storage"
)

const (
	treeDefaultLimit = 1000
	treeMaxLimit     = 5000
	statMaxPaths     = 200
	statMaxBody      = 1 << 20
)

// handleTree serves GET /api/fs/tree: everything below a folder, depth first,
// in pages. The cursor is the `path` of the last entry of the previous page,
// sent back in X-Next-Cursor.
func (s *Server) handleTree(w http.ResponseWriter, r *http.Request) {
	rel, ok := s.readPath(w, r, r.URL.Query().Get("path"), queryID(r), "/")
	if !ok {
		return
	}
	limit := treeDefaultLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			WriteErrorCode(w, r, http.StatusBadRequest, "limit must be a whole number of at least 1", "invalid_request")
			return
		}
		limit = min(n, treeMaxLimit)
	}

	s.stampJournalPosition(w) // before the folders are read, as for listings
	items, next, err := s.storage.WalkTree(rel, r.URL.Query().Get("cursor"), limit)
	if errors.Is(err, storage.ErrInvalidPath) {
		WriteErrorCode(w, r, http.StatusBadRequest, "Invalid path or cursor", "invalid_path")
		return
	}
	if err != nil {
		WriteFSError(w, r, err, "Failed to read directory")
		return
	}
	if next != "" {
		w.Header().Set("X-Next-Cursor", next)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(items)
}

// statResult is the answer for one path of POST /api/fs/stat.
type statResult struct {
	// ID is set for an item the request named by id (`ops-by-id`); Path is then
	// where the item is now.
	ID     string            `json:"id,omitempty"`
	Path   string            `json:"path,omitempty"`
	Exists bool              `json:"exists"`
	Entry  *storage.FileInfo `json:"entry,omitempty"`
	// Error is set (with exists false) for a path that cannot be looked at:
	// "invalid_path" or "permission_denied", for an id: "in_trash", "id_stale" or
	// "index_rebuilding". A missing item is just exists:false.
	Error string `json:"error,omitempty"`
}

// handleStat serves POST /api/fs/stat: the metadata of many paths (or many item
// ids) in one request. It only reads; POST carries the list.
func (s *Server) handleStat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths []string `json:"paths"`
		IDs   []string `json:"ids"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, statMaxBody)).Decode(&req); err != nil {
		WriteErrorCode(w, r, http.StatusBadRequest, "Invalid request payload", "invalid_request")
		return
	}
	if len(req.Paths) > 0 && len(req.IDs) > 0 {
		WriteErrorCode(w, r, http.StatusBadRequest, "Give paths or ids, not both", codePathAndID)
		return
	}
	if len(req.Paths) == 0 && len(req.IDs) == 0 {
		WriteErrorCode(w, r, http.StatusBadRequest, "paths is required", "invalid_request")
		return
	}
	if len(req.Paths) > statMaxPaths || len(req.IDs) > statMaxPaths {
		WriteErrorCode(w, r, http.StatusBadRequest, "At most 200 paths per request", "too_many_paths")
		return
	}
	if !s.checkIDs(w, r, req.IDs...) {
		return
	}

	s.stampJournalPosition(w) // before anything is read
	results := make([]statResult, 0, len(req.Paths)+len(req.IDs))
	for _, p := range req.Paths {
		results = append(results, s.statOne(statResult{Path: p}, p))
	}
	for _, id := range req.IDs {
		res := statResult{ID: id}
		rel, err := s.storage.ResolveItemPath(id)
		if err != nil {
			if code, _, ok := storage.IDErrorCode(err); ok {
				res.Error = code
			} else if !isNotFound(err) {
				res.Error = "id_stale"
			}
			results = append(results, res)
			continue
		}
		res.Path = rel
		results = append(results, s.statOne(res, rel))
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
}

// statOne fills in the metadata of the item at rel.
func (s *Server) statOne(res statResult, rel string) statResult {
	fi, err := s.storage.GetFileInfo(rel)
	switch {
	case err == nil:
		res.Exists, res.Entry = true, &fi
	case isNotFound(err):
		// exists: false
	case isPermission(err):
		res.Error = "permission_denied"
	default:
		res.Error = "invalid_path"
	}
	return res
}
