package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"time"

	"cloudvault/internal/storage"
)

// Idempotency-Key support (`idempotency-key` in /api/ping): a client that did
// not see the answer of a create, rename, copy, move or delete can send the
// same request again with the same key and get the stored answer instead of
// having it done twice.
const (
	idemHeader     = "Idempotency-Key"
	idemMaxKeyLen  = 128
	idemTTL        = 24 * time.Hour
	idemMaxEntries = 20000
	// idemMaxBodyBytes bounds the answer bodies kept in the store (memory and file).
	idemMaxBodyBytes = 64 << 20
	// idemMaxBody bounds the request bodies of the routes it covers (small JSON).
	idemMaxBody = 1 << 20
	// idemMaxStored is the largest answer that is kept; a bigger one is sent but
	// not stored, so a repeat runs the request again.
	idemMaxStored = 1 << 20
	// idemWait is how long a repeat waits for the request still running.
	idemWait = 30 * time.Second
)

// validIdemKey accepts visible ASCII (no space, no control characters), 1 to
// 128 characters.
func validIdemKey(key string) bool {
	if key == "" || len(key) > idemMaxKeyLen {
		return false
	}
	for i := 0; i < len(key); i++ {
		if key[i] < 0x21 || key[i] > 0x7e {
			return false
		}
	}
	return true
}

// idemFingerprint identifies a request: method, path with query, If-Match and
// the body. The same key must always come with the same request.
func idemFingerprint(r *http.Request, body []byte) string {
	h := sha256.New()
	h.Write([]byte(r.Method + "\n" + r.URL.Path + "?" + r.URL.RawQuery + "\n" + r.Header.Get("If-Match") + "\n"))
	if v := r.Header.Get(headerIfDirSeq); v != "" { // only when sent, so older stored fingerprints stay valid
		h.Write([]byte(v + "\n" + r.Header.Get(headerIfDirEpoch) + "\n"))
	}
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

// captureWriter collects what a handler answers so that it can be replayed.
type captureWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (c *captureWriter) Header() http.Header { return c.header }

func (c *captureWriter) WriteHeader(code int) {
	if c.status == 0 {
		c.status = code
	}
}

func (c *captureWriter) Write(p []byte) (int, error) {
	c.WriteHeader(http.StatusOK)
	return c.body.Write(p)
}

func (c *captureWriter) relay(w http.ResponseWriter) {
	for k, v := range c.header {
		w.Header()[k] = v
	}
	status := c.status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = w.Write(c.body.Bytes())
}

func writeReplay(w http.ResponseWriter, resp *idemResponse) {
	for k, v := range resp.header {
		w.Header()[k] = v
	}
	w.Header().Set("Idempotent-Replayed", "true")
	w.WriteHeader(resp.status)
	_, _ = w.Write(resp.body)
}

// idempotent makes next honour the Idempotency-Key header. Requests without
// the header (and GET/HEAD) pass through untouched.
//
//   - first request with a key: runs, and its answer is kept for 24 hours, also
//     across a restart (not a 5xx answer: the work may not have happened, so a
//     repeat runs it)
//   - same key, same request: the stored answer is returned, nothing runs again;
//     while the first is still running the repeat waits for it
//   - same key, different request: 422 idempotency_key_reuse
func (s *Server) idempotent(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get(idemHeader)
		if key == "" || isSafeMethod(r.Method) {
			next(w, r)
			return
		}
		if !validIdemKey(key) {
			WriteErrorCode(w, r, http.StatusBadRequest,
				"Idempotency-Key must be 1 to 128 visible ASCII characters", "invalid_idempotency_key")
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, idemMaxBody))
		if err != nil {
			WriteErrorCode(w, r, http.StatusRequestEntityTooLarge, "Request body is too large", "request_too_large")
			return
		}
		fp := idemFingerprint(r, body)

		for range 3 { // a run that fails hands its waiters a new turn
			e, state := s.idem.begin(key, fp)
			switch state {
			case idemMismatch:
				WriteErrorCode(w, r, http.StatusUnprocessableEntity,
					"This Idempotency-Key was already used for a different request", "idempotency_key_reuse")
				return
			case idemReplay:
				writeReplay(w, e.resp)
				return
			case idemFull:
				WriteRateLimited(w, r, time.Second, "Too many requests are in progress. Try again shortly.")
				return
			case idemRunning:
				timer := time.NewTimer(idemWait)
				select {
				case <-e.done:
					timer.Stop()
					continue // replay it, or take over if the run failed
				case <-timer.C:
					w.Header().Set("Retry-After", "1")
					WriteErrorCode(w, r, http.StatusConflict,
						"A request with this Idempotency-Key is still running", "in_progress")
					return
				case <-r.Context().Done():
					timer.Stop()
					return
				}
			}

			// idemStarted: run the request and keep its answer. The key is the
			// origin of the journal events the request causes.
			r.Body = io.NopCloser(bytes.NewReader(body))
			r = r.WithContext(storage.WithOrigin(r.Context(), key))
			cw := &captureWriter{header: make(http.Header)}
			var kept *idemResponse
			func() {
				defer func() { s.idem.finish(key, e, kept) }() // also when next panics
				if s.idemBeforeRun != nil {
					s.idemBeforeRun()
				}
				next(cw, r)
				if cw.status < 500 && cw.body.Len() <= idemMaxStored {
					status := cw.status
					if status == 0 {
						status = http.StatusOK
					}
					kept = &idemResponse{status: status, header: cw.header, body: bytes.Clone(cw.body.Bytes())}
				}
			}()
			cw.relay(w)
			return
		}
		WriteErrorCode(w, r, http.StatusConflict, "A request with this Idempotency-Key is still running", "in_progress")
	}
}
