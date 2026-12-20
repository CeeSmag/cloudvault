package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"path/filepath"
	"time"

	"cloudvault/internal/idempotency"
	"cloudvault/internal/storage"
)

const (
	idemHeader  = "Idempotency-Key"
	idemMaxBody = 1 << 20
	idemWait    = 30 * time.Second
)

var idemFileRel = filepath.Join(".cache", "idempotency", "answers.log")

// OpenIdempotency makes the answers of requests with an Idempotency-Key
// survive a restart in <storage>/.cache/idempotency/.
func (s *Server) OpenIdempotency() error {
	return s.idem.Open(filepath.Join(s.storage.RootDir(), idemFileRel))
}

// CloseIdempotency flushes queued idempotency answers and closes the backing file.
func (s *Server) CloseIdempotency() error {
	return s.idem.Close()
}

func idemFingerprint(r *http.Request, body []byte) string {
	return idemFingerprintParts(
		r.Method, r.URL.Path, r.URL.RawQuery,
		r.Header.Get("If-Match"),
		r.Header.Get(headerIfDirSeq),
		r.Header.Get(headerIfDirEpoch),
		body,
	)
}

func idemFingerprintParts(method, path, rawQuery, ifMatch, ifDirSeq, ifDirEpoch string, body []byte) string {
	h := sha256.New()
	h.Write([]byte(method + "\n" + path + "?" + rawQuery + "\n" + ifMatch + "\n"))
	if ifDirSeq != "" {
		h.Write([]byte(ifDirSeq + "\n" + ifDirEpoch + "\n"))
	}
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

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
		w.Header()[k] = append([]string(nil), v...)
	}
	status := c.status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = w.Write(c.body.Bytes()) // best effort HTTP response relay
}

func writeReplay(w http.ResponseWriter, resp *idempotency.Response) {
	for k, v := range resp.Header {
		w.Header()[k] = append([]string(nil), v...)
	}
	w.Header().Set("Idempotent-Replayed", "true")
	w.WriteHeader(resp.Status)
	_, _ = w.Write(resp.Body) // best effort HTTP replay write
}

func (s *Server) idempotent(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get(idemHeader)
		if key == "" || isSafeMethod(r.Method) {
			next(w, r)
			return
		}
		if !idempotency.ValidKey(key) {
			WriteErrorCode(w, r, http.StatusBadRequest,
				"Idempotency-Key must be 1 to 128 visible ASCII characters", "invalid_idempotency_key")
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, idemMaxBody))
		if err != nil {
			WriteErrorCode(w, r, http.StatusRequestEntityTooLarge, "Request body is too large", "request_too_large")
			return
		}
		s.serveIdempotent(w, r, next, key, idemFingerprint(r, body), body)
	}
}

func (s *Server) serveIdempotent(w http.ResponseWriter, r *http.Request, next http.HandlerFunc, key, fp string, body []byte) {
	for range 3 {
		e, state := s.idem.Begin(key, fp)
		switch state {
		case idempotency.StateMismatch:
			WriteErrorCode(w, r, http.StatusUnprocessableEntity,
				"This Idempotency-Key was already used for a different request", "idempotency_key_reuse")
			return
		case idempotency.StateReplay:
			writeReplay(w, e.Response())
			return
		case idempotency.StateFull:
			WriteRateLimited(w, r, time.Second, "Too many requests are in progress. Try again shortly.")
			return
		case idempotency.StateRunning:
			if !waitHTTPIdem(w, r, e) {
				return
			}
			continue
		}
		s.runAndStoreIdem(w, r, next, key, e, body)
		return
	}
	WriteErrorCode(w, r, http.StatusConflict, "A request with this Idempotency-Key is still running", "in_progress")
}

func waitHTTPIdem(w http.ResponseWriter, r *http.Request, e *idempotency.Entry) bool {
	timer := time.NewTimer(idemWait)
	defer timer.Stop()
	select {
	case <-e.Done():
		return true
	case <-timer.C:
		w.Header().Set("Retry-After", "1")
		WriteErrorCode(w, r, http.StatusConflict,
			"A request with this Idempotency-Key is still running", "in_progress")
		return false
	case <-r.Context().Done():
		return false
	}
}

func (s *Server) runAndStoreIdem(w http.ResponseWriter, r *http.Request, next http.HandlerFunc, key string, e *idempotency.Entry, body []byte) {
	r.Body = io.NopCloser(bytes.NewReader(body))
	r = r.WithContext(storage.WithOrigin(r.Context(), key))
	cw := &captureWriter{header: make(http.Header)}
	var kept *idempotency.Response
	func() {
		defer func() { s.idem.Finish(key, e, kept) }()
		if s.idemBeforeRun != nil {
			s.idemBeforeRun()
		}
		next(cw, r)
		if cw.status < 500 && cw.body.Len() <= idempotency.MaxStoredBody {
			status := cw.status
			if status == 0 {
				status = http.StatusOK
			}
			kept = &idempotency.Response{Status: status, Header: cw.header.Clone(), Body: bytes.Clone(cw.body.Bytes())}
		}
	}()
	cw.relay(w)
}
