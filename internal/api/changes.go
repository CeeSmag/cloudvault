package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
)

const (
	changesDefaultLimit = 1000
	changesMaxLimit     = 5000
	changesMaxWait      = 30 // seconds
)

// changesResponse is the answer of GET /api/fs/changes.
type changesResponse struct {
	Epoch  string                `json:"epoch"`
	Seq    int64                 `json:"seq"`
	Events []storage.ChangeEvent `json:"events"`
	Reset  bool                  `json:"reset"`
	More   bool                  `json:"more"`
	// Catchup marks an answer made from the item index for a position older
	// than the journal's ring (`feed-catchup`, opt-in with catchup=1).
	Catchup bool `json:"catchup,omitempty"`
}

// intParam reads an optional non-negative integer query parameter. ok is false
// (and the request answered) when the value is not a number.
func intParam(w http.ResponseWriter, r *http.Request, name string) (v int64, present, ok bool) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return 0, false, true
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		WriteErrorCode(w, r, http.StatusBadRequest, name+" must be a non-negative whole number", "invalid_request")
		return 0, false, false
	}
	return n, true, true
}

// Headers that tell a client where in the change journal a read was taken.
const (
	headerEpoch = "X-CloudVault-Epoch"
	headerSeq   = "X-CloudVault-Seq"
)

// stampJournalPosition adds the journal's epoch and latest sequence number to
// the response. A handler calls it BEFORE it reads the directory or the file:
// every change with a number up to that seq was recorded after it reached the
// disk, so what is read next contains it, and the client can apply the events
// after that seq on top of what it caches. (A change that lands while the read
// runs may be in the data and arrive as an event later; events are idempotent.)
func (s *Server) stampJournalPosition(w http.ResponseWriter) {
	epoch, seq := s.storage.Journal().State()
	w.Header().Set(headerEpoch, epoch)
	w.Header().Set(headerSeq, strconv.FormatInt(seq, 10))
}

// handleChanges serves the change feed: what changed in the storage folder
// after the sequence number the client has applied. See docs/client-api.md.
func (s *Server) handleChanges(w http.ResponseWriter, r *http.Request) {
	sinceVal, hasSince, ok := intParam(w, r, "since")
	if !ok {
		return
	}
	waitSecs, _, ok := intParam(w, r, "wait")
	if !ok {
		return
	}
	limitVal, _, ok := intParam(w, r, "limit")
	if !ok {
		return
	}
	limit := int(min(limitVal, changesMaxLimit))
	if limit == 0 {
		limit = changesDefaultLimit
	}
	wait := time.Duration(min(waitSecs, changesMaxWait)) * time.Second
	if r.Method == http.MethodHead {
		wait = 0
	}
	var since *int64
	if hasSince {
		since = &sinceVal
	}
	epoch := r.URL.Query().Get("epoch")

	j := s.storage.Journal()
	res := j.Read(since, epoch, limit)
	if res.Stale && queryFlag(r, "catchup") {
		// Only because the position is older than the ring: the index may be able
		// to say what changed since (it answers nothing it cannot vouch for).
		caught, ok, err := s.storage.Catchup(epoch, sinceVal, limit)
		if err != nil {
			diag.LogWarn("SYSTEM", "Change feed catch-up failed, answering reset: %v", err)
		} else if ok {
			if diag.IsVerboseDebug() {
				diag.LogDebug("FS", "Change feed catch-up answered (events=%d, seq=%d, more=%v) [request_id=%s]",
					len(caught.Events), caught.Seq, caught.More, RequestID(r))
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(changesResponse{
				Epoch: res.Epoch, Seq: caught.Seq, Events: caught.Events, More: caught.More, Catchup: true,
			})
			return
		}
	}
	if hasSince && !res.Reset && len(res.Events) == 0 && wait > 0 {
		if !j.AcquireWaiter() {
			WriteRateLimited(w, r, time.Second, "Too many clients are waiting for changes. Try again shortly.")
			return
		}
		waitStarted := time.Now()
		timer := time.NewTimer(wait)
		wakeReason := "event"
		select {
		case <-res.Wake:
		case <-j.ShuttingDown(): // the server is stopping: answer now, the client asks again
			wakeReason = "shutdown"
		case <-timer.C:
			wakeReason = "timeout"
		case <-r.Context().Done(): // the client went away: nobody is left to answer
			timer.Stop()
			j.ReleaseWaiter()
			if diag.IsVerboseDebug() {
				diag.LogDebug("FS", "Change feed long-poll client disconnected after %s [request_id=%s]",
					time.Since(waitStarted).Round(time.Millisecond), RequestID(r))
			}
			return
		}
		timer.Stop()
		j.ReleaseWaiter()
		res = j.Read(since, epoch, limit)
		if diag.IsVerboseDebug() {
			diag.LogDebug("FS", "Change feed long-poll woke (%s, events=%d, waited=%s) [request_id=%s]",
				wakeReason, len(res.Events), time.Since(waitStarted).Round(time.Millisecond), RequestID(r))
		}
	}
	if res.Reset && diag.IsVerboseDebug() {
		diag.LogDebug("FS", "Change feed reset (since=%v, seq=%d) [request_id=%s]", hasSince, res.Seq, RequestID(r))
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(changesResponse{
		Epoch: res.Epoch, Seq: res.Seq, Events: res.Events, Reset: res.Reset, More: res.More,
	})
}
