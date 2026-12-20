package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"cloudvault/internal/diag"
	"cloudvault/internal/idempotency"
	"cloudvault/internal/storage"
)

// fsOpOutcome is the typed domain result of a single namespace mutation shared
// between single-request HTTP handlers and POST /api/fs/batch without synthetic
// HTTP requests or double JSON encoding.
type fsOpOutcome struct {
	status          int
	code            string
	errMsg          string
	retryAfter      string
	etag            string
	itemID          string
	parentID        string
	item            any
	replacedTrashID string
	body            map[string]any
	rawErr          error
	spaceErr        bool // use Server.writeFSError (includes limit description) when writing HTTP
}

func outcomeOK(body map[string]any) fsOpOutcome {
	return fsOpOutcome{status: http.StatusOK, body: body}
}

func outcomeErr(status int, code, msg string) fsOpOutcome {
	return fsOpOutcome{status: status, code: code, errMsg: msg}
}

func (s *Server) outcomeFSError(err error, defaultMsg string, includeRoom bool) fsOpOutcome {
	if code, msg, ok := storage.IDErrorCode(err); ok {
		return outcomeIDError(code, msg)
	}
	if errors.Is(err, storage.ErrNotAFile) {
		return outcomeErr(http.StatusBadRequest, "not_a_file", "The item is not a file")
	}
	if includeRoom && (errors.Is(err, storage.ErrStorageFull) || errors.Is(err, storage.ErrReserveExhausted)) {
		out := outcomeErr(http.StatusInsufficientStorage, "insufficient_storage", "Not enough free disk space on the server")
		if errors.Is(err, storage.ErrStorageFull) {
			out.code = "storage_full"
			out.errMsg = "Storage is full: the storage limit is reached"
		}
		out.rawErr = err
		out.spaceErr = true
		return out
	}
	return classifyStorageError(err, defaultMsg)
}

func outcomeIDError(code, msg string) fsOpOutcome {
	switch code {
	case "in_trash":
		return outcomeErr(http.StatusNotFound, code, msg)
	case "id_stale":
		return fsOpOutcome{status: http.StatusConflict, code: code, errMsg: msg, retryAfter: idRetryAfter}
	case "index_rebuilding":
		return fsOpOutcome{status: http.StatusServiceUnavailable, code: code, errMsg: msg, retryAfter: idRetryAfter}
	default:
		return outcomeErr(http.StatusBadRequest, code, msg)
	}
}

func classifyStorageError(err error, defaultMsg string) fsOpOutcome {
	switch {
	case isNotFound(err):
		return outcomeErr(http.StatusNotFound, "not_found", defaultMsg)
	case isPermission(err):
		return outcomeErr(http.StatusForbidden, "permission_denied", "Permission denied")
	case errors.Is(err, storage.ErrInvalidPath):
		return outcomeErr(http.StatusBadRequest, "invalid_path", "Invalid path or name")
	case errors.Is(err, storage.ErrDestinationExists):
		return outcomeErr(http.StatusConflict, "destination_exists", "Destination item already exists")
	case errors.Is(err, storage.ErrETagMismatch):
		return outcomeErr(http.StatusPreconditionFailed, "etag_mismatch", "The item changed on the server since its tag was read")
	case errors.Is(err, storage.ErrDirChanged):
		return outcomeErr(http.StatusPreconditionFailed, "dir_changed", "Something inside the folder changed since the sequence number you sent")
	case errors.Is(err, storage.ErrStorageFull):
		return fsOpOutcome{status: http.StatusInsufficientStorage, code: "storage_full", errMsg: "Storage is full: the storage limit is reached", rawErr: err}
	case errors.Is(err, storage.ErrReserveExhausted):
		return fsOpOutcome{status: http.StatusInsufficientStorage, code: "insufficient_storage", errMsg: "Not enough free disk space on the server", rawErr: err}
	default:
		return fsOpOutcome{status: http.StatusInternalServerError, code: "internal_error", errMsg: defaultMsg, rawErr: err}
	}
}

func (s *Server) writeOpOutcome(w http.ResponseWriter, r *http.Request, out fsOpOutcome) {
	if out.status >= 200 && out.status < 300 {
		if out.etag != "" {
			w.Header().Set("ETag", out.etag)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out.body)
		return
	}
	if out.spaceErr && out.rawErr != nil {
		s.writeFSError(w, r, out.rawErr, out.errMsg)
		return
	}
	if out.retryAfter != "" {
		w.Header().Set("Retry-After", out.retryAfter)
	}
	if out.rawErr != nil {
		WriteErrorCodeErr(w, r, out.status, out.errMsg, out.code, out.rawErr)
		return
	}
	WriteErrorCode(w, r, out.status, out.errMsg, out.code)
}

func (out fsOpOutcome) toIdemResponse() *idempotency.Response {
	hdr := make(http.Header)
	hdr.Set("Content-Type", "application/json")
	if out.etag != "" {
		hdr.Set("ETag", out.etag)
	}
	if out.retryAfter != "" {
		hdr.Set("Retry-After", out.retryAfter)
	}
	var payload []byte
	if out.status >= 200 && out.status < 300 {
		payload, _ = json.Marshal(out.body)
	} else {
		payload, _ = json.Marshal(apiErrorBody{Error: out.errMsg, Code: out.code})
	}
	return &idempotency.Response{Status: out.status, Header: hdr, Body: payload}
}

func (out fsOpOutcome) toBatchResult(id string) batchResult {
	ok := out.status >= 200 && out.status < 300
	res := batchResult{
		ID:              id,
		OK:              ok,
		Status:          out.status,
		Code:            out.code,
		ETag:            out.etag,
		ItemID:          out.itemID,
		ParentID:        out.parentID,
		Item:            out.item,
		ReplacedTrashID: out.replacedTrashID,
	}
	if !ok {
		res.Error = out.errMsg
	}
	return res
}

func (s *Server) validateIDs(ids ...string) *fsOpOutcome {
	for _, id := range ids {
		if id == "" {
			continue
		}
		if !storage.ValidItemID(id) {
			out := outcomeErr(http.StatusBadRequest, codeInvalidID, "Invalid item id")
			return &out
		}
		if !s.itemsOn() {
			out := outcomeErr(http.StatusBadRequest, "ids_unsupported", "This server does not keep item ids")
			return &out
		}
	}
	return nil
}

type newItemRequest struct {
	Path     string `json:"path"`
	ParentID string `json:"parent_id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Content  string `json:"content,omitempty"`
}

func (s *Server) execNewItem(ctx context.Context, req newItemRequest, isMkdirPath bool) fsOpOutcome {
	if req.Path != "" && req.ParentID != "" {
		return outcomeErr(http.StatusBadRequest, codePathAndID, "Give the item either by path or by id, not both")
	}
	if fail := s.validateIDs(req.ParentID); fail != nil {
		return *fail
	}

	isDir := isMkdirPath || req.Type == "directory" || req.Type == "folder" || req.Type == "dir"
	target, targetIsDir, fail := resolveNewItemTarget(req)
	if fail != nil {
		return *fail
	}
	isDir = isDir || targetIsDir

	ctx, result := storage.WithOpResult(ctx)
	if isDir {
		if err := s.storage.Mkdir(ctx, target); err != nil {
			return s.outcomeFSError(err, "Failed to create directory", false)
		}
	} else {
		if err := s.storage.CreateFile(ctx, target, []byte(req.Content)); err != nil {
			return s.outcomeFSError(err, "Failed to create file", true)
		}
	}

	targetRel := target
	if req.ParentID != "" {
		targetRel = result.Path
	}
	resp := map[string]any{"success": true, "path": targetRel}
	out := outcomeOK(resp)
	if result.ID != "" {
		addItemIDs(resp, result.ItemRef)
		out.itemID = result.ID
		out.parentID = result.ParentID
		if fi, err := s.storage.GetFileInfo(targetRel); err == nil {
			resp["item"] = fi
			out.item = fi
		}
	}
	return out
}

func resolveNewItemTarget(req newItemRequest) (target string, trailingSlash bool, fail *fsOpOutcome) {
	if req.ParentID != "" {
		if !storage.ValidItemName(req.Name) {
			out := outcomeErr(http.StatusBadRequest, "invalid_name", "A single, valid item name is required")
			return "", false, &out
		}
		return storage.ItemRefDest(req.ParentID, req.Name), false, nil
	}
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
		out := outcomeErr(http.StatusBadRequest, "", "Item name is required")
		return "", false, &out
	}
	return target, strings.HasSuffix(target, "/"), nil
}

type renameRequest struct {
	Src          string `json:"src"`
	Dest         string `json:"dest"`
	Path         string `json:"path"`
	NewName      string `json:"new_name"`
	ID           string `json:"id"`
	Name         string `json:"name"`
	DestParentID string `json:"dest_parent_id"`
}

func (s *Server) execRename(ctx context.Context, req renameRequest, ifMatch string) fsOpOutcome {
	if req.NewName == "" {
		req.NewName = req.Name
	}
	srcRel := req.Src
	if srcRel == "" {
		srcRel = req.Path
	}
	srcArgStr, destRel, fail := s.resolveRenameTargets(srcRel, req)
	if fail != nil {
		return *fail
	}

	ctx, result := storage.WithOpResult(ctx)
	newETag, err := s.storage.Rename(ctx, srcArgStr, destRel, ifMatch)
	if err != nil {
		return s.outcomeFSError(err, "Failed to rename item", false)
	}

	newPath := destRel
	if req.ID != "" {
		newPath = result.Path
	}
	resp := map[string]any{"success": true, "new_path": newPath}
	addItemIDs(resp, result.ItemRef)
	out := outcomeOK(resp)
	out.itemID = result.ID
	out.parentID = result.ParentID
	if newETag != "" {
		resp["etag"] = newETag
		out.etag = newETag
	}
	return out
}

func (s *Server) resolveRenameTargets(srcRel string, req renameRequest) (string, string, *fsOpOutcome) {
	if (srcRel != "" || req.Dest != "") && req.ID != "" {
		out := outcomeErr(http.StatusBadRequest, codePathAndID, "Give the item either by path or by id, not both")
		return "", "", &out
	}
	if fail := s.validateIDs(req.ID); fail != nil {
		return "", "", fail
	}
	if req.ID != "" {
		if req.DestParentID != "" {
			out := outcomeErr(http.StatusBadRequest, "invalid_request", "A rename by id takes only a name; use cut to move the item to another folder")
			return "", "", &out
		}
		if !storage.ValidItemName(req.NewName) {
			out := outcomeErr(http.StatusBadRequest, "invalid_name", "A single, valid new name is required")
			return "", "", &out
		}
		return storage.ItemRefPath(req.ID), storage.ItemRefSibling(req.ID, req.NewName), nil
	}
	destRel := req.Dest
	if destRel == "" && req.NewName != "" {
		destRel = filepath.ToSlash(filepath.Join(filepath.Dir(srcRel), req.NewName))
	}
	if srcRel == "" || destRel == "" {
		out := outcomeErr(http.StatusBadRequest, "", "Source path and new name required")
		return "", "", &out
	}
	return srcRel, destRel, nil
}

func (s *Server) parseMoveTarget(src, dest string, paths []string, id string, ids []string, destParentID, name string) (transferTarget, *fsOpOutcome) {
	var t transferTarget
	byPath := src != "" || len(paths) > 0
	byID := id != "" || len(ids) > 0
	if (byPath && byID) || (dest != "" && destParentID != "") {
		out := outcomeErr(http.StatusBadRequest, codePathAndID, "Give the item either by path or by id, not both")
		return t, &out
	}
	if id != "" && len(ids) > 0 {
		out := outcomeErr(http.StatusBadRequest, "invalid_request", "Give id or ids, not both")
		return t, &out
	}
	if fail := s.validateIDs(append([]string{id, destParentID}, ids...)...); fail != nil {
		return t, fail
	}
	t.byID = byID
	t.multi = len(paths) > 0 || len(ids) > 0
	if name != "" && (dest != "" || t.multi || destParentID == "") {
		out := outcomeErr(http.StatusBadRequest, "invalid_request", "name names the item inside dest_parent_id and works on a single item only")
		return t, &out
	}
	return finishMoveTarget(t, src, dest, paths, id, ids, destParentID, name)
}

func finishMoveTarget(t transferTarget, src, dest string, paths []string, id string, ids []string, destParentID, name string) (transferTarget, *fsOpOutcome) {
	if destParentID != "" {
		t.dest = storage.ItemRefDest(destParentID, name)
	} else {
		t.dest = dest
	}
	if t.dest == "" {
		out := outcomeErr(http.StatusBadRequest, "", "Destination path required")
		return t, &out
	}
	if name != "" && !storage.ValidItemName(name) {
		out := outcomeErr(http.StatusBadRequest, "invalid_name", "A single, valid item name is required")
		return t, &out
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
	return t, nil
}

func (s *Server) execCopySingle(ctx context.Context, t transferTarget, ifMatch string) fsOpOutcome {
	ctx, result := storage.WithOpResult(ctx)
	newETag, replacedID, err := s.storage.Copy(ctx, t.src, t.dest, ifMatch)
	if err != nil {
		return s.outcomeFSError(err, "Failed to copy item", true)
	}
	resp := map[string]any{"success": true, "replaced_trash_id": replacedID}
	addItemIDs(resp, result.ItemRef)
	if t.byID {
		resp["path"] = result.Path
	}
	out := outcomeOK(resp)
	out.itemID = result.ID
	out.parentID = result.ParentID
	out.replacedTrashID = replacedID
	if newETag != "" {
		resp["etag"] = newETag
		out.etag = newETag
	}
	return out
}

func (s *Server) execCutSingle(ctx context.Context, t transferTarget, overwrite bool, ifMatch string) fsOpOutcome {
	ctx, result := storage.WithOpResult(ctx)
	newETag, replacedID, err := s.storage.Cut(ctx, t.src, t.dest, overwrite, ifMatch)
	if err != nil {
		return s.outcomeFSError(err, "Failed to move item", false)
	}
	resp := map[string]any{
		"success":           true,
		"moved":             []string{refDisplay(t.src)},
		"replaced_trash_id": replacedID,
	}
	addItemIDs(resp, result.ItemRef)
	if t.byID {
		resp["path"] = result.Path
	}
	out := outcomeOK(resp)
	out.itemID = result.ID
	out.parentID = result.ParentID
	out.replacedTrashID = replacedID
	if newETag != "" {
		resp["etag"] = newETag
		out.etag = newETag
	}
	return out
}

type trashRequest struct {
	Path      string `json:"path"`
	ID        string `json:"id"`
	Permanent bool   `json:"permanent"`
}

func (s *Server) execTrash(ctx context.Context, req trashRequest, ifMatch, reqID string) fsOpOutcome {
	if req.Path == "" && req.ID == "" {
		return outcomeErr(http.StatusBadRequest, "", "Invalid request, path required")
	}
	if req.Path != "" && req.ID != "" {
		return outcomeErr(http.StatusBadRequest, codePathAndID, "Give the item either by path or by id, not both")
	}
	if fail := s.validateIDs(req.ID); fail != nil {
		return *fail
	}
	target := srcArg(req.Path, req.ID)
	if req.Permanent {
		ctx, result := storage.WithOpResult(ctx)
		if err := s.storage.RemovePermanently(ctx, target); err != nil {
			return s.outcomeFSError(err, "Failed to delete item", false)
		}
		resp := map[string]any{"success": true, "permanent": true}
		addItemIDs(resp, storage.ItemRef{ID: result.ID})
		if diag.IsVerboseDebug() {
			diag.LogDebug("TRASH", "Deleted %q permanently [request_id=%s]", target, reqID)
		}
		out := outcomeOK(resp)
		out.itemID = result.ID
		return out
	}

	item, err := s.storage.MoveToTrash(ctx, target, ifMatch)
	if err != nil {
		return s.outcomeFSError(err, "Failed to move item to trash", false)
	}
	out := outcomeOK(map[string]any{"success": true, "item": item})
	out.item = item
	if item != nil {
		out.itemID = item.ItemID
	}
	return out
}
