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
		items, err := s.storage.ListTrash()
		if err != nil {
			ServerError(w, r, "Failed to list trash items", err)
			return
		}
		if items == nil {
			items = []storage.TrashItem{}
		}
		_ = json.NewEncoder(w).Encode(items)

	case http.MethodPost:
		path := r.URL.Path
		if strings.HasSuffix(path, "/restore") {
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
			return
		}

		var req struct {
			Path string `json:"path"`
			// ID is the permanent id of the item to trash (`ops-by-id`), not the
			// id of a trash item (restore takes that one).
			ID        string `json:"id"`
			Permanent bool   `json:"permanent"`
		}
		if err := decodeJSON(w, r, maxJSONBodyBytes, &req); err != nil || (req.Path == "" && req.ID == "") {
			WriteError(w, r, http.StatusBadRequest, "Invalid request, path required")
			return
		}
		if pathAndID(w, r, req.Path != "", req.ID) || !s.checkIDs(w, r, req.ID) {
			return
		}
		target := srcArg(req.Path, req.ID)

		ifMatch := strings.TrimSpace(r.Header.Get("If-Match"))
		ctx, ok := dirSeqContext(w, r)
		if !ok {
			return
		}

		if req.Permanent {
			ctx, result := storage.WithOpResult(ctx)
			if err := s.storage.RemovePermanently(ctx, target); err != nil {
				WriteFSError(w, r, err, "Failed to delete item")
				return
			}
			resp := map[string]any{"success": true, "permanent": true}
			addItemIDs(resp, storage.ItemRef{ID: result.ID}) // the ID the delete retired
			if diag.IsVerboseDebug() {
				diag.LogDebug("TRASH", "Deleted %q permanently [request_id=%s]", target, RequestID(r))
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		item, err := s.storage.MoveToTrash(ctx, target, ifMatch)
		if err != nil {
			WriteFSError(w, r, err, "Failed to move item to trash")
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "item": item})

	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		all := r.URL.Query().Get("all")
		if all == "true" {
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

	default:
		WriteError(w, r, http.StatusMethodNotAllowed, "Method not allowed")
	}
}
