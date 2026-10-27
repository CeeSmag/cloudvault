package api

import (
	"errors"
	"net/http"
	"strings"

	"cloudvault/internal/storage"
)

// Addressing by item ID (`ops-by-id`, step 5 of ITEM_IDS_PLAN.md): every route
// that takes a path also takes the item's permanent id. The handlers turn what
// the request names into the argument the storage operation takes, a path or an
// ID reference (storage.ItemRefPath and friends), and the operation resolves it
// under the namespace lock together with the change itself.

const (
	codePathAndID = "path_and_id"
	codeInvalidID = "invalid_id"
)

// idRetryAfter is what Retry-After says on id_stale and index_rebuilding.
const idRetryAfter = "5"

// writeIDError answers the errors of an ID lookup; it reports false for any
// other error.
func writeIDError(w http.ResponseWriter, r *http.Request, err error) bool {
	code, msg, ok := storage.IDErrorCode(err)
	if !ok {
		if errors.Is(err, storage.ErrNotAFile) {
			WriteErrorCode(w, r, http.StatusBadRequest, "The item is not a file", "not_a_file")
			return true
		}
		return false
	}
	switch code {
	case "in_trash":
		WriteErrorCode(w, r, http.StatusNotFound, msg, code)
	case "id_stale":
		w.Header().Set("Retry-After", idRetryAfter)
		WriteErrorCode(w, r, http.StatusConflict, msg, code)
	case "index_rebuilding":
		w.Header().Set("Retry-After", idRetryAfter)
		WriteErrorCode(w, r, http.StatusServiceUnavailable, msg, code)
	default: // ids_unsupported, invalid_id, not_a_directory
		WriteErrorCode(w, r, http.StatusBadRequest, msg, code)
	}
	return true
}

// itemsOn reports whether the server keeps item IDs.
func (s *Server) itemsOn() bool { return s.storage.ItemIDs() }

// checkIDs validates ids given in a request: each must be shaped like an ID,
// and item IDs must be on. It answers the request and reports false otherwise.
func (s *Server) checkIDs(w http.ResponseWriter, r *http.Request, ids ...string) bool {
	for _, id := range ids {
		if id == "" {
			continue
		}
		if !storage.ValidItemID(id) {
			WriteErrorCode(w, r, http.StatusBadRequest, "Invalid item id", codeInvalidID)
			return false
		}
		if !s.itemsOn() {
			WriteErrorCode(w, r, http.StatusBadRequest, "This server does not keep item ids", "ids_unsupported")
			return false
		}
	}
	return true
}

// pathAndID answers 400 path_and_id when the request names an item both ways.
func pathAndID(w http.ResponseWriter, r *http.Request, byPath bool, byID string) bool {
	if byPath && byID != "" {
		WriteErrorCode(w, r, http.StatusBadRequest, "Give the item either by path or by id, not both", codePathAndID)
		return true
	}
	return false
}

// readPath finds the path a read request (list, properties, tree, ...) names:
// the path (default def), or the current path of the item with the given id.
// ok is false when the request was answered.
func (s *Server) readPath(w http.ResponseWriter, r *http.Request, path, id, def string) (string, bool) {
	if pathAndID(w, r, path != "", id) || !s.checkIDs(w, r, id) {
		return "", false
	}
	if id == "" {
		if path == "" {
			path = def
		}
		return path, true
	}
	rel, err := s.storage.ResolveItemPath(id)
	if err != nil {
		WriteFSError(w, r, err, "Failed to find the item")
		return "", false
	}
	return rel, true
}

// srcArg is what a handler passes to a storage operation for a source item:
// the path, or an ID reference.
func srcArg(path, id string) string {
	if id != "" {
		return storage.ItemRefPath(id)
	}
	return path
}

// refDisplay turns an argument back into what the client sent: the path, or the id.
func refDisplay(arg string) string {
	if id := storage.RefID(arg); id != "" {
		return id
	}
	return arg
}

// queryID reads the id of a GET request.
func queryID(r *http.Request) string { return strings.TrimSpace(r.URL.Query().Get("id")) }
