package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cloudvault/internal/diag"
	"cloudvault/internal/idempotency"
	"cloudvault/internal/storage"
)

// POST /api/fs/batch (`batch-ops`): many namespace operations in one request,
// for a client that replays a queue of renames, deletes and new folders.
const (
	batchMaxOps  = 500
	batchMaxBody = 1 << 20
)

type batchOp struct {
	ID        string `json:"id"`
	Op        string `json:"op"`
	Path      string `json:"path"`
	Src       string `json:"src"`
	Dest      string `json:"dest"`
	Name      string `json:"name"`
	Overwrite bool   `json:"overwrite"`
	Permanent bool   `json:"permanent"`
	IfMatch   string `json:"if_match"`
	Key       string `json:"key"`
	// ItemID, ParentID, DestParentID and Name address items by their permanent
	// id (`ops-by-id`): the item, the folder a new item is made in, and the
	// folder a moved or copied item goes into. (id stays the client's own id
	// for the operation.)
	ItemID       string `json:"item_id"`
	ParentID     string `json:"parent_id"`
	DestParentID string `json:"dest_parent_id"`
	// IfDirSeq and IfDirEpoch are If-Dir-Seq and If-Dir-Epoch (`dir-seq`) for
	// rename, cut and trash.
	IfDirSeq   *int64 `json:"if_dir_seq"`
	IfDirEpoch string `json:"if_dir_epoch"`
}

type batchRequest struct {
	Ops         []batchOp `json:"ops"`
	StopOnError bool      `json:"stop_on_error"`
}

type batchResult struct {
	ID     string `json:"id"`
	OK     bool   `json:"ok"`
	Status int    `json:"status,omitempty"`
	Code   string `json:"code"`
	Error  string `json:"error,omitempty"`
	ETag   string `json:"etag,omitempty"`
	// ItemID and ParentID are the permanent id of the item the operation made,
	// moved or removed and the id of the folder it is in (`item-ids`). They are
	// not called id: that field returns the client's own id for the operation.
	ItemID          string `json:"item_id,omitempty"`
	ParentID        string `json:"parent_id,omitempty"`
	Item            any    `json:"item,omitempty"`
	ReplacedTrashID string `json:"replaced_trash_id"`
	Replayed        bool   `json:"replayed,omitempty"`
	Skipped         bool   `json:"skipped,omitempty"`
}

// handleBatch runs the operations in order via direct domain dispatch shared
// with the single-request handlers (mkdir, rename, cut, copy, trash), so
// validations, errors, durability, and journal events match single requests
// without synthetic HTTP requests or redundant JSON round-trips.
func (s *Server) handleBatch(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, batchMaxBody))
	if err != nil {
		WriteErrorCode(w, r, http.StatusRequestEntityTooLarge, "Request body is too large", "request_too_large")
		return
	}
	var req batchRequest
	if err := json.Unmarshal(body, &req); err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if len(req.Ops) == 0 {
		WriteErrorCode(w, r, http.StatusBadRequest, "ops must list at least one operation", "invalid_request")
		return
	}
	if len(req.Ops) > batchMaxOps {
		WriteErrorCode(w, r, http.StatusBadRequest, "A batch holds at most 500 operations", "too_many_ops")
		return
	}

	started := time.Now()
	reqID := RequestID(r)
	results := make([]batchResult, 0, len(req.Ops))
	applied, stopped := 0, false
	for _, op := range req.Ops {
		if stopped {
			results = append(results, batchResult{ID: op.ID, Skipped: true})
			continue
		}
		res := s.runBatchOp(r.Context(), op, reqID)
		if res.OK {
			applied++
		} else if req.StopOnError {
			stopped = true
		}
		results = append(results, res)
	}
	if diag.IsVerboseDebug() {
		diag.LogDebug("FS", "Batch completed (ops=%d, applied=%d, stop_on_error=%v, %s) [request_id=%s]",
			len(req.Ops), applied, req.StopOnError, time.Since(started).Round(time.Millisecond), reqID)
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"results": results,
		"applied": applied,
		"stopped": stopped,
	})
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// batchFingerprint computes the same SHA-256 fingerprint as the corresponding
// single HTTP route so a client can reuse an Idempotency-Key across both.
func batchFingerprint(op batchOp) (string, bool) {
	routePath, payload, ok := batchCanonicalPayload(op)
	if !ok {
		return "", false
	}
	body, _ := json.Marshal(payload)
	var seqStr, epochStr string
	if op.IfDirSeq != nil {
		seqStr = strconv.FormatInt(*op.IfDirSeq, 10)
		epochStr = op.IfDirEpoch
	}
	return idemFingerprintParts(http.MethodPost, routePath, "", op.IfMatch, seqStr, epochStr, body), true
}

func batchCanonicalPayload(op batchOp) (routePath string, payload map[string]any, ok bool) {
	payload = map[string]any{}
	set := func(k, v string) {
		if v != "" {
			payload[k] = v
		}
	}
	switch op.Op {
	case "mkdir":
		set("path", op.Path)
		set("name", op.Name)
		set("parent_id", op.ParentID)
		return "/api/fs/mkdir", payload, true
	case "rename":
		set("id", op.ItemID)
		set("src", firstNonEmpty(op.Src, op.Path))
		set("dest", op.Dest)
		if op.ItemID != "" {
			set("name", op.Name)
		} else {
			set("new_name", op.Name)
		}
		return "/api/fs/rename", payload, true
	case "cut":
		set("id", op.ItemID)
		set("src", firstNonEmpty(op.Src, op.Path))
		set("dest", op.Dest)
		set("dest_parent_id", op.DestParentID)
		if op.DestParentID != "" {
			set("name", op.Name)
		}
		payload["overwrite"] = op.Overwrite
		return "/api/fs/cut", payload, true
	case "copy":
		set("id", op.ItemID)
		set("src", firstNonEmpty(op.Src, op.Path))
		set("dest", op.Dest)
		set("dest_parent_id", op.DestParentID)
		if op.DestParentID != "" {
			set("name", op.Name)
		}
		return "/api/fs/copy", payload, true
	case "trash":
		set("id", op.ItemID)
		set("path", firstNonEmpty(op.Path, op.Src))
		payload["permanent"] = op.Permanent
		return "/api/fs/trash", payload, true
	default:
		return "", nil, false
	}
}

// runBatchOp carries out one operation directly, routing through the
// idempotency store only when the operation supplies its own key.
func (s *Server) runBatchOp(ctx context.Context, op batchOp, reqID string) batchResult {
	res := batchResult{ID: op.ID}
	switch op.Op {
	case "mkdir", "rename", "cut", "copy", "trash":
	default:
		return failedBatchResult(res, http.StatusBadRequest, "unknown_op", "op must be mkdir, rename, cut, copy or trash")
	}
	if op.Key != "" {
		if !idempotency.ValidKey(op.Key) {
			return failedBatchResult(res, http.StatusBadRequest, "invalid_idempotency_key",
				"key must be 1 to 128 visible ASCII characters")
		}
		ctx = storage.WithOrigin(ctx, op.Key)
		return s.runBatchOpWithKey(ctx, op, reqID)
	}
	return s.dispatchBatchOpSafe(ctx, op, reqID).toBatchResult(op.ID)
}

func (s *Server) runBatchOpWithKey(ctx context.Context, op batchOp, reqID string) batchResult {
	res := batchResult{ID: op.ID}
	fp, _ := batchFingerprint(op)
	for range 3 {
		e, state := s.idem.Begin(op.Key, fp)
		switch state {
		case idempotency.StateMismatch:
			return failedBatchResult(res, http.StatusUnprocessableEntity, "idempotency_key_reuse",
				"This key was already used for a different request")
		case idempotency.StateFull:
			return failedBatchResult(res, http.StatusTooManyRequests, "rate_limited",
				"Too many requests are in progress. Try again shortly.")
		case idempotency.StateReplay:
			replayed := batchResultOf(res, e.Response())
			replayed.Replayed = true
			return replayed
		case idempotency.StateRunning:
			if waitRes, ok := waitBatchIdem(ctx, res, e); !ok {
				return waitRes
			}
			continue
		}
		// idempotency.StateStarted
		return s.finishBatchOpWithKey(ctx, op, reqID, e)
	}
	return failedBatchResult(res, http.StatusConflict, "in_progress", "A request with this key is still running")
}

func waitBatchIdem(ctx context.Context, res batchResult, e *idempotency.Entry) (batchResult, bool) {
	timer := time.NewTimer(idemWait)
	defer timer.Stop()
	select {
	case <-e.Done():
		return res, true
	case <-timer.C:
		return failedBatchResult(res, http.StatusConflict, "in_progress",
			"A request with this key is still running"), false
	case <-ctx.Done():
		return failedBatchResult(res, http.StatusServiceUnavailable, "cancelled",
			"Request was cancelled while waiting on an in-flight key"), false
	}
}

func (s *Server) finishBatchOpWithKey(ctx context.Context, op batchOp, reqID string, e *idempotency.Entry) batchResult {
	var kept *idempotency.Response
	defer func() { s.idem.Finish(op.Key, e, kept) }()
	out := s.dispatchBatchOpSafe(ctx, op, reqID)
	resp := out.toIdemResponse()
	if resp.Status < 500 && len(resp.Body) <= idempotency.MaxStoredBody {
		kept = resp
	}
	return out.toBatchResult(op.ID)
}

func (s *Server) dispatchBatchOpSafe(ctx context.Context, op batchOp, reqID string) (out fsOpOutcome) {
	defer func() {
		if v := recover(); v != nil {
			out = outcomeErr(http.StatusInternalServerError, "internal_error", "Something went wrong. Please try again.")
		}
	}()
	return s.dispatchBatchOp(ctx, op, reqID)
}

func batchDirSeqCtx(ctx context.Context, op batchOp) (context.Context, *fsOpOutcome) {
	if op.IfDirSeq == nil {
		return ctx, nil
	}
	if *op.IfDirSeq < 0 {
		out := outcomeErr(http.StatusBadRequest, "invalid_request", "If-Dir-Seq must be a non-negative whole number")
		return nil, &out
	}
	return storage.WithDirSeq(ctx, *op.IfDirSeq, strings.TrimSpace(op.IfDirEpoch)), nil
}

func (s *Server) dispatchBatchOp(ctx context.Context, op batchOp, reqID string) fsOpOutcome {
	ifMatch := strings.TrimSpace(op.IfMatch)
	switch op.Op {
	case "mkdir":
		return s.execNewItem(ctx, newItemRequest{
			Path:     op.Path,
			Name:     op.Name,
			ParentID: op.ParentID,
		}, true)
	case "rename":
		dctx, fail := batchDirSeqCtx(ctx, op)
		if fail != nil {
			return *fail
		}
		req := renameRequest{
			ID:   op.ItemID,
			Src:  firstNonEmpty(op.Src, op.Path),
			Dest: op.Dest,
		}
		if op.ItemID != "" {
			req.Name = op.Name
		} else {
			req.NewName = op.Name
		}
		return s.execRename(dctx, req, ifMatch)
	case "cut":
		return s.dispatchBatchMove(ctx, op, true, ifMatch)
	case "copy":
		return s.dispatchBatchMove(ctx, op, false, ifMatch)
	case "trash":
		dctx, fail := batchDirSeqCtx(ctx, op)
		if fail != nil {
			return *fail
		}
		return s.execTrash(dctx, trashRequest{
			ID:        op.ItemID,
			Path:      firstNonEmpty(op.Path, op.Src),
			Permanent: op.Permanent,
		}, ifMatch, reqID)
	default:
		return outcomeErr(http.StatusBadRequest, "unknown_op", "op must be mkdir, rename, cut, copy or trash")
	}
}

func (s *Server) dispatchBatchMove(ctx context.Context, op batchOp, isCut bool, ifMatch string) fsOpOutcome {
	src := firstNonEmpty(op.Src, op.Path)
	if isCut && src == "" && op.ItemID == "" {
		if op.Dest == "" && op.DestParentID == "" {
			return outcomeErr(http.StatusBadRequest, "", "Destination path required")
		}
		return outcomeErr(http.StatusBadRequest, "", "Source path or paths required")
	}
	name := ""
	if op.DestParentID != "" {
		name = op.Name
	}
	t, fail := s.parseMoveTarget(src, op.Dest, nil, op.ItemID, nil, op.DestParentID, name)
	if fail != nil {
		return *fail
	}
	if ifMatch != "" && t.src == "" {
		if isCut {
			return outcomeErr(http.StatusBadRequest, "", "If-Match works on a single src move only")
		}
		return outcomeErr(http.StatusBadRequest, "", "If-Match works on a single src copy only")
	}
	if isCut {
		if op.IfDirSeq != nil && t.src == "" {
			return outcomeErr(http.StatusBadRequest, "", "If-Dir-Seq works on a single src move only")
		}
		dctx, dfail := batchDirSeqCtx(ctx, op)
		if dfail != nil {
			return *dfail
		}
		return s.execCutSingle(dctx, t, op.Overwrite, ifMatch)
	}
	return s.execCopySingle(ctx, t, ifMatch)
}

func failedBatchResult(res batchResult, status int, code, msg string) batchResult {
	res.OK, res.Status, res.Code, res.Error = false, status, code, msg
	return res
}

// batchResultOf turns a replayed idempotency response into a batchResult.
func batchResultOf(res batchResult, resp *idempotency.Response) batchResult {
	res.Status = resp.Status
	res.OK = resp.Status >= 200 && resp.Status < 300
	var m map[string]any
	_ = json.Unmarshal(resp.Body, &m)
	if code, _ := m["code"].(string); code != "" {
		res.Code = code
	}
	if msg, _ := m["error"].(string); msg != "" && !res.OK {
		res.Error = msg
	}
	res.ETag = resp.Header.Get("ETag")
	if res.ETag == "" {
		res.ETag, _ = m["etag"].(string)
	}
	res.Item = m["item"]
	res.ItemID, _ = m["id"].(string)
	res.ParentID, _ = m["parent_id"].(string)
	if item, ok := m["item"].(map[string]any); ok && res.ItemID == "" {
		res.ItemID, _ = item["item_id"].(string)
	}
	res.ReplacedTrashID, _ = m["replaced_trash_id"].(string)
	return res
}
