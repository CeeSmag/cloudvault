package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"cloudvault/internal/storage"
)

// Request headers of the folder precondition (`dir-seq`): the client read a
// folder's dir_seq (GET /api/fs/properties) and the epoch of that answer
// (X-CloudVault-Epoch), queued a delete or rename of the folder, and sends
// both back with it.
const (
	headerIfDirSeq   = "If-Dir-Seq"
	headerIfDirEpoch = "If-Dir-Epoch"
)

// dirSeqContext returns r's context with the folder precondition of the
// request, if it has one. A malformed If-Dir-Seq is answered with 400 and ok is
// false.
func dirSeqContext(w http.ResponseWriter, r *http.Request) (ctx context.Context, ok bool) {
	raw := strings.TrimSpace(r.Header.Get(headerIfDirSeq))
	if raw == "" {
		return r.Context(), true
	}
	seq, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || seq < 0 {
		WriteErrorCode(w, r, http.StatusBadRequest, "If-Dir-Seq must be a non-negative whole number", "invalid_request")
		return nil, false
	}
	return storage.WithDirSeq(r.Context(), seq, strings.TrimSpace(r.Header.Get(headerIfDirEpoch))), true
}
