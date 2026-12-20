package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
)

func (s *Server) handleTrashAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleTrashList(w, r)
	case http.MethodPost:
		if strings.HasSuffix(r.URL.Path, "/restore") {
			s.handleTrashRestore(w, r)
			return
		}
		s.handleTrashPost(w, r)
	case http.MethodDelete:
		s.handleTrashDelete(w, r)
	default:
		WriteError(w, r, http.StatusMethodNotAllowed, "Method not allowed")
	}
}

func (s *Server) handleTrashList(w http.ResponseWriter, r *http.Request) {
	items, err := s.storage.ListTrash()
	if err != nil {
		ServerError(w, r, "Failed to list trash items", err)
		return
	}
	if items == nil {
		items = []storage.TrashItem{}
	}
	_ = json.NewEncoder(w).Encode(items)
}

func (s *Server) handleTrashRestore(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := decodeJSON(w, r, maxJSONBodyBytes, &req); err != nil || req.ID == "" {
		WriteError(w, r, http.StatusBadRequest, "Invalid request, id required")
		return
	}
	res, err := s.storage.RestoreTrash(r.Context(), req.ID)
	if err != nil {
		WriteFSError(w, r, err, "Failed to restore item from trash")
		return
	}
	resp := map[string]any{
		"success":       true,
		"message":       "Restored successfully",
		"restored_path": res.Path,
		"renamed":       res.Renamed,
	}
	if res.ItemID != "" {
		resp["restored_id"] = res.ItemID
	}
	if diag.IsVerboseDebug() {
		diag.LogDebug("TRASH", "Restored %s -> %s (renamed=%v) [request_id=%s]", req.ID, res.Path, res.Renamed, RequestID(r))
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleTrashPost(w http.ResponseWriter, r *http.Request) {
	var req trashRequest
	if err := decodeJSON(w, r, maxJSONBodyBytes, &req); err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid request, path required")
		return
	}
	ctx, ok := dirSeqContext(w, r)
	if !ok {
		return
	}
	out := s.execTrash(ctx, req, strings.TrimSpace(r.Header.Get("If-Match")), RequestID(r))
	s.writeOpOutcome(w, r, out)
}

func (s *Server) handleTrashDelete(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if r.URL.Query().Get("all") == "true" {
		if err := s.storage.EmptyTrash(); err != nil {
			ServerError(w, r, "Failed to empty trash", err)
			return
		}
		if diag.IsVerboseDebug() {
			diag.LogDebug("TRASH", "Emptied trash bin [request_id=%s]", RequestID(r))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "message": "Trash emptied"})
		return
	}
	if id != "" {
		if err := s.storage.DeletePermanentlyFromTrash(id); err != nil {
			WriteFSError(w, r, err, "Failed to delete item from trash")
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "message": "Item deleted permanently"})
		return
	}
	WriteError(w, r, http.StatusBadRequest, "Provide id or all=true")
}
