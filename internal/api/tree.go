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
	rel := r.URL.Query().Get("path")
	if rel == "" {
		rel = "/"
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
	Path   string            `json:"path"`
	Exists bool              `json:"exists"`
	Entry  *storage.FileInfo `json:"entry,omitempty"`
	// Error is set (with exists false) for a path that cannot be looked at:
	// "invalid_path" or "permission_denied". A missing item is just exists:false.
	Error string `json:"error,omitempty"`
}

// handleStat serves POST /api/fs/stat: the metadata of many paths in one
// request. It only reads; POST carries the list.
func (s *Server) handleStat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths []string `json:"paths"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, statMaxBody)).Decode(&req); err != nil {
		WriteErrorCode(w, r, http.StatusBadRequest, "Invalid request payload", "invalid_request")
		return
	}
	if len(req.Paths) == 0 {
		WriteErrorCode(w, r, http.StatusBadRequest, "paths is required", "invalid_request")
		return
	}
	if len(req.Paths) > statMaxPaths {
		WriteErrorCode(w, r, http.StatusBadRequest, "At most 200 paths per request", "too_many_paths")
		return
	}

	s.stampJournalPosition(w) // before anything is read
	results := make([]statResult, 0, len(req.Paths))
	for _, p := range req.Paths {
		res := statResult{Path: p}
		fi, err := s.storage.GetFileInfo(p)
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
		results = append(results, res)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
}
