package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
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

// handleBatch runs the operations in order. Each one is carried out by the
// handler of its single-request counterpart (mkdir -> /api/fs/mkdir, rename ->
// /api/fs/rename, cut -> /api/fs/cut, copy -> /api/fs/copy, trash ->
// /api/fs/trash), called in-process with the same JSON and If-Match header, so
// the validations, the errors, the durability and the journal events are
// exactly those of the single request. The namespace lock is taken by each
// operation on its own, never for the whole batch.
//
// The answer is 200 whenever the batch itself was understood, also when
// operations failed: look at each result. A batch runs to the end even if the
// client disconnects, so that the answer stored for its Idempotency-Key is the
// complete one.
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
	results := make([]batchResult, 0, len(req.Ops))
	applied, stopped := 0, false
	for _, op := range req.Ops {
		if stopped {
			results = append(results, batchResult{ID: op.ID, Skipped: true})
			continue
		}
		res := s.runBatchOp(r.Context(), op)
		if res.OK {
			applied++
		} else if req.StopOnError {
			stopped = true
		}
		results = append(results, res)
	}
	if diag.IsVerboseDebug() {
		diag.LogDebug("FS", "Batch completed (ops=%d, applied=%d, stop_on_error=%v, %s) [request_id=%s]",
			len(req.Ops), applied, req.StopOnError, time.Since(started).Round(time.Millisecond), RequestID(r))
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"results": results,
		"applied": applied,
		"stopped": stopped,
	})
}

// batchTarget maps an operation to the single request it stands for.
func batchTarget(op batchOp) (handler string, path string, payload map[string]any, ok bool) {
	first := func(a, b string) string {
		if a != "" {
			return a
		}
		return b
	}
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
		return "new", "/api/fs/mkdir", payload, true
	case "rename":
		set("id", op.ItemID)
		set("src", first(op.Src, op.Path))
		set("dest", op.Dest)
		if op.ItemID != "" {
			set("name", op.Name) // by id the name is the new name
		} else {
			set("new_name", op.Name)
		}
		return "rename", "/api/fs/rename", payload, true
	case "cut":
		set("id", op.ItemID)
		set("src", first(op.Src, op.Path))
		set("dest", op.Dest)
		set("dest_parent_id", op.DestParentID)
		if op.DestParentID != "" {
			set("name", op.Name) // the name inside that folder
		}
		payload["overwrite"] = op.Overwrite
		return "cut", "/api/fs/cut", payload, true
	case "copy":
		set("id", op.ItemID)
		set("src", first(op.Src, op.Path))
		set("dest", op.Dest)
		set("dest_parent_id", op.DestParentID)
		if op.DestParentID != "" {
			set("name", op.Name) // the name inside that folder
		}
		return "copy", "/api/fs/copy", payload, true
	case "trash":
		set("id", op.ItemID)
		set("path", first(op.Path, op.Src))
		payload["permanent"] = op.Permanent
		return "trash", "/api/fs/trash", payload, true
	}
	return "", "", nil, false
}

// runBatchOp carries out one operation, through the idempotency store when it
// has a key of its own.
func (s *Server) runBatchOp(ctx context.Context, op batchOp) (res batchResult) {
	res = batchResult{ID: op.ID}
	kind, path, payload, ok := batchTarget(op)
	if !ok {
		return failedBatchResult(res, http.StatusBadRequest, "unknown_op", "op must be mkdir, rename, cut, copy or trash")
	}
	if op.Key != "" && !idempotency.ValidKey(op.Key) {
		return failedBatchResult(res, http.StatusBadRequest, "invalid_idempotency_key",
			"key must be 1 to 128 visible ASCII characters")
	}
	body, _ := json.Marshal(payload)
	if op.Key != "" {
		ctx = storage.WithOrigin(ctx, op.Key) // else the batch's own key (from the context), if it has one
	}
	sub, err := http.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return failedBatchResult(res, http.StatusBadRequest, "invalid_request", "Invalid operation")
	}
	sub.Header.Set("Content-Type", "application/json")
	if op.IfMatch != "" {
		sub.Header.Set("If-Match", op.IfMatch)
	}
	if op.IfDirSeq != nil {
		sub.Header.Set(headerIfDirSeq, strconv.FormatInt(*op.IfDirSeq, 10))
		if op.IfDirEpoch != "" {
			sub.Header.Set(headerIfDirEpoch, op.IfDirEpoch)
		}
	}

	run := func() *captureWriter {
		cw := &captureWriter{header: make(http.Header)}
		func() {
			defer func() {
				if v := recover(); v != nil { // one operation's panic must not lose the others' results
					cw.header = make(http.Header)
					cw.status = http.StatusInternalServerError
					cw.body.Reset()
					cw.body.WriteString(`{"error":"Something went wrong. Please try again.","code":"internal_error"}`)
				}
			}()
			sub.Body = io.NopCloser(bytes.NewReader(body))
			switch kind {
			case "new":
				s.handleNewItem(cw, sub)
			case "rename":
				s.handleRename(cw, sub)
			case "cut":
				s.handleCut(cw, sub)
			case "copy":
				s.handleCopy(cw, sub)
			case "trash":
				s.handleTrashAPI(cw, sub)
			}
		}()
		return cw
	}

	if op.Key == "" {
		return batchResultOf(res, run().response())
	}

	fp := idemFingerprint(sub, body)
	for range 3 { // a run that fails hands its waiters a new turn
		e, state := s.idem.Begin(op.Key, fp)
		switch state {
		case idempotency.StateMismatch:
			return failedBatchResult(res, http.StatusUnprocessableEntity, "idempotency_key_reuse",
				"This key was already used for a different request")
		case idempotency.StateFull:
			return failedBatchResult(res, http.StatusTooManyRequests, "rate_limited",
				"Too many requests are in progress. Try again shortly.")
		case idempotency.StateReplay:
			res = batchResultOf(res, e.Response())
			res.Replayed = true
			return res
		case idempotency.StateRunning:
			timer := time.NewTimer(idemWait)
			select {
			case <-e.Done():
				timer.Stop()
				continue
			case <-timer.C:
				return failedBatchResult(res, http.StatusConflict, "in_progress",
					"A request with this key is still running")
			case <-ctx.Done():
				timer.Stop()
				return failedBatchResult(res, http.StatusServiceUnavailable, "cancelled",
					"Request was cancelled while waiting on an in-flight key")
			}
		}
		// idempotency.StateStarted
		var kept *idempotency.Response
		func() {
			defer func() { s.idem.Finish(op.Key, e, kept) }() // also if run panics
			cw := run()
			resp := cw.response()
			if resp.Status < 500 && len(resp.Body) <= idempotency.MaxStoredBody {
				kept = resp
			}
			res = batchResultOf(res, resp)
		}()
		return res
	}
	return failedBatchResult(res, http.StatusConflict, "in_progress", "A request with this key is still running")
}

// response is what the handler answered, in the form the store keeps.
func (c *captureWriter) response() *idempotency.Response {
	status := c.status
	if status == 0 {
		status = http.StatusOK
	}
	return &idempotency.Response{Status: status, Header: c.header.Clone(), Body: bytes.Clone(c.body.Bytes())}
}

func failedBatchResult(res batchResult, status int, code, msg string) batchResult {
	res.OK, res.Status, res.Code, res.Error = false, status, code, msg
	return res
}

// batchResultOf turns a single-request answer into the result of one operation.
func batchResultOf(res batchResult, resp *idempotency.Response) batchResult {
	res.Status = resp.Status
	res.OK = resp.Status >= 200 && resp.Status < 300
	var m map[string]any
	_ = json.Unmarshal(resp.Body, &m) // the handlers answer JSON objects; anything else leaves the fields empty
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
		res.ItemID, _ = item["item_id"].(string) // a trashed item keeps its id
	}
	res.ReplacedTrashID, _ = m["replaced_trash_id"].(string)
	return res
}
