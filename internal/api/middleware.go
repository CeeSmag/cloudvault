package api

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cloudvault/internal/auth"
	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
)

type ctxKey int

const (
	requestIDKey ctxKey = iota
	authResultKey
	verifiedLocalPeerKey
)

// WithVerifiedLocalPeer marks a connection context as originating from a local
// Unix domain socket peer whose UID has been verified via SO_PEERCRED.
func WithVerifiedLocalPeer(ctx context.Context) context.Context {
	return context.WithValue(ctx, verifiedLocalPeerKey, true)
}

const (
	maxLoginBodyBytes   = 8 << 10  // 8 KiB
	maxJSONBodyBytes    = 64 << 10 // 64 KiB
	maxNewItemBodyBytes = 10 << 20 // 10 MiB (matches /api/fs/content)
	maxTotalFormBytes   = 4 << 20  // 4 MiB total non-file multipart form fields
	maxFormParts        = 64       // max non-file multipart parts per upload
)

func decodeJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	return json.NewDecoder(r.Body).Decode(dst)
}

func authResultFromContext(r *http.Request) (auth.Result, bool) {
	if r == nil {
		return auth.Result{}, false
	}
	res, ok := r.Context().Value(authResultKey).(auth.Result)
	return res, ok
}

func RequestID(r *http.Request) string {
	if r == nil {
		return ""
	}
	id, _ := r.Context().Value(requestIDKey).(string)
	return id
}

var (
	reqIDPrefixOnce sync.Once
	reqIDPrefix     [4]byte
	reqIDSeq        atomic.Uint32
)

func newRequestID() string {
	reqIDPrefixOnce.Do(func() {
		_, _ = rand.Read(reqIDPrefix[:])
	})
	var raw [8]byte
	copy(raw[:4], reqIDPrefix[:])
	binary.BigEndian.PutUint32(raw[4:], reqIDSeq.Add(1))
	var dst [16]byte
	hex.Encode(dst[:], raw[:])
	return string(dst[:])
}

type apiErrorBody struct {
	Error     string `json:"error"`
	Code      string `json:"code,omitempty"`
	RequestID string `json:"request_id"`
}

func WriteError(w http.ResponseWriter, r *http.Request, status int, msg string) {
	id := RequestID(r)
	if status >= 500 && r != nil {
		diag.LogError("HTTP", nil, "%s %s -> %d %q [request_id=%s]", r.Method, r.URL.Path, status, msg, id)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(apiErrorBody{Error: msg, RequestID: id})
}

func WriteErrorCode(w http.ResponseWriter, r *http.Request, status int, msg, code string) {
	WriteErrorCodeErr(w, r, status, msg, code, nil)
}

func WriteErrorCodeErr(w http.ResponseWriter, r *http.Request, status int, msg, code string, err error) {
	id := RequestID(r)
	if status >= 500 && r != nil {
		diag.LogError("HTTP", err, "%s %s -> %d (%s) %q [request_id=%s]", r.Method, r.URL.Path, status, code, msg, id)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(apiErrorBody{Error: msg, Code: code, RequestID: id})
}

func WriteFSError(w http.ResponseWriter, r *http.Request, err error, defaultMsg string) {
	if writeIDError(w, r, err) {
		return
	}
	switch {
	case errors.Is(err, storage.ErrNotFound) || errors.Is(err, fs.ErrNotExist) || os.IsNotExist(err):
		WriteErrorCode(w, r, http.StatusNotFound, defaultMsg, "not_found")
	case errors.Is(err, storage.ErrPermission) || errors.Is(err, fs.ErrPermission) || os.IsPermission(err):
		WriteErrorCode(w, r, http.StatusForbidden, "Permission denied", "permission_denied")
	case errors.Is(err, storage.ErrInvalidPath):
		WriteErrorCode(w, r, http.StatusBadRequest, "Invalid path or name", "invalid_path")
	case errors.Is(err, storage.ErrDestinationExists):
		WriteErrorCode(w, r, http.StatusConflict, "Destination item already exists", "destination_exists")
	case errors.Is(err, storage.ErrETagMismatch):
		WriteETagMismatch(w, r)
	case errors.Is(err, storage.ErrDirChanged):
		WriteErrorCode(w, r, http.StatusPreconditionFailed,
			"Something inside the folder changed since the sequence number you sent", "dir_changed")
	case errors.Is(err, storage.ErrStorageFull):
		WriteErrorCodeErr(w, r, http.StatusInsufficientStorage, "Storage is full: the storage limit is reached", "storage_full", err)
	case errors.Is(err, storage.ErrReserveExhausted):
		WriteErrorCodeErr(w, r, http.StatusInsufficientStorage, "Not enough free disk space on the server", "insufficient_storage", err)
	default:
		WriteErrorCodeErr(w, r, http.StatusInternalServerError, defaultMsg, "internal_error", err)
	}
}

func isNotFound(err error) bool {
	return errors.Is(err, storage.ErrNotFound) || errors.Is(err, fs.ErrNotExist) || os.IsNotExist(err)
}

func isPermission(err error) bool {
	return errors.Is(err, storage.ErrPermission) || errors.Is(err, fs.ErrPermission) || os.IsPermission(err)
}

// writeFSError is WriteFSError that also names the storage limit when a
// write did not fit under it.
func (s *Server) writeFSError(w http.ResponseWriter, r *http.Request, err error, defaultMsg string) {
	if s.writeNoRoom(w, r, err) {
		return
	}
	WriteFSError(w, r, err, defaultMsg)
}

func WriteETagMismatch(w http.ResponseWriter, r *http.Request) {
	WriteErrorCode(w, r, http.StatusPreconditionFailed,
		"The item changed on the server since its tag was read", "etag_mismatch")
}

func WriteRateLimited(w http.ResponseWriter, r *http.Request, wait time.Duration, msg string) {
	secs := int((wait + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	WriteErrorCode(w, r, http.StatusTooManyRequests, msg, "rate_limited")
}

func ServerError(w http.ResponseWriter, r *http.Request, msg string, err error) {
	id := RequestID(r)
	if r != nil {
		diag.LogError("HTTP", err, "%s %s: %s [request_id=%s]", r.Method, r.URL.Path, msg, id)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusInternalServerError)
	_ = json.NewEncoder(w).Encode(apiErrorBody{Error: msg, RequestID: id})
}

func RequestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := newRequestID()
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey, id)))
	})
}

func RecoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				buf := make([]byte, 4096)
				n := runtime.Stack(buf, false)
				diag.LogError("PANIC", fmt.Errorf("%v", v), "%s %s [request_id=%s]\n%s", r.Method, r.URL.Path, RequestID(r), buf[:n])
				WriteError(w, r, http.StatusInternalServerError, "Something went wrong. Please try again.")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

const (
	ContentSecurityPolicy = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data: blob:; media-src 'self' blob:; font-src 'self' data:; connect-src 'self'; " +
		"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'"

	RawFileCSP = "sandbox; default-src 'none'; img-src 'self' data: blob:; media-src 'self' blob:; " +
		"style-src 'unsafe-inline'; frame-ancestors 'self'"
)

func SecurityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", ContentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if r.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/files/") || r.URL.Path == "/dav" || strings.HasPrefix(r.URL.Path, "/dav/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func isSafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

func SameOriginWritesMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isSafeMethod(r.Method) && isCrossSite(r) {
			WriteError(w, r, http.StatusForbidden, "Cross-site request blocked")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isCrossSite(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "cross-site", "same-site":
		return true
	case "same-origin", "none":
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		if r.Host == "" {
			return true
		}
		u, err := url.Parse(origin)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			return true
		}
		if r.TLS != nil && !strings.EqualFold(u.Scheme, "https") {
			return true
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return true
		}
		return false
	}
	return false
}

type responseRecorder struct {
	http.ResponseWriter
	statusCode int
}

// Unwrap lets http.ResponseController reach the real writer.
func (r *responseRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *responseRecorder) WriteHeader(code int) {
	r.statusCode = code
	r.ResponseWriter.WriteHeader(code)
}

var responseRecorderPool = sync.Pool{
	New: func() any { return &responseRecorder{} },
}

func DebugLoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := responseRecorderPool.Get().(*responseRecorder)
		rec.ResponseWriter = w
		rec.statusCode = http.StatusOK

		defer func() {
			statusCode := rec.statusCode
			rec.ResponseWriter = nil
			responseRecorderPool.Put(rec)

			verbose := diag.IsVerboseDebug()
			if statusCode < 400 && !verbose {
				return
			}
			latency := time.Since(start).Milliseconds()
			clientIP := auth.ClientIP(r)

			level := diag.LevelDebug
			if statusCode >= 500 {
				level = diag.LevelError
			} else if statusCode >= 400 {
				level = diag.LevelWarn
			}

			category := "HTTP"
			if strings.HasPrefix(r.URL.Path, "/api/fs/video") {
				category = "VIDEO"
			} else if strings.HasPrefix(r.URL.Path, "/api/fs/trash") {
				category = "TRASH"
			} else if strings.HasPrefix(r.URL.Path, "/api/fs") {
				category = "FS"
			} else if strings.HasPrefix(r.URL.Path, "/api/login") || strings.HasPrefix(r.URL.Path, "/api/logout") {
				category = "AUTH"
			}

			diag.RecordHTTP(diag.LogEntry{
				Level:      level,
				Category:   category,
				Message:    r.Method + " " + r.URL.Path,
				RequestID:  RequestID(r),
				StatusCode: statusCode,
				LatencyMs:  latency,
				ClientIP:   clientIP,
				Method:     r.Method,
				Path:       r.URL.Path,
			})
		}()

		next.ServeHTTP(rec, r)
	})
}

func (s *Server) LocalOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isDirectLocalRequest(r) {
			WriteError(w, r, http.StatusNotFound, "Not found")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isDirectLocalRequest(r *http.Request) bool {
	if hasProxyHeaders(r) {
		return false
	}
	if v, _ := r.Context().Value(verifiedLocalPeerKey).(bool); v {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func hasProxyHeaders(r *http.Request) bool {
	for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded", "Via", "X-Real-Ip", "Tailscale-User-Login", "Tailscale-User-Name"} {
		if _, exists := r.Header[http.CanonicalHeaderKey(h)]; exists {
			return true
		}
	}
	return false
}

func (s *Server) AuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.isLocked() {
			WriteError(w, r, http.StatusServiceUnavailable, "CloudVault was reset. Set it up again in the dashboard, then restart the service.")
			return
		}

		ip := auth.ClientIP(r)
		throttled := auth.HasHeaderCredentials(r) && !isDirectLocalRequest(r)
		if throttled {
			if wait := s.authMgr.LoginRetryAfter(ip); wait > 0 {
				if diag.IsVerboseDebug() {
					diag.LogDebug("AUTH", "Rate-limited %s %s from %s (retry in %s) [request_id=%s]", r.Method, r.URL.Path, ip, wait.Round(time.Second), RequestID(r))
				}
				WriteRateLimited(w, r, wait, "Too many failed sign-in attempts. Please wait before retrying.")
				return
			}
		}

		masterPass := s.masterPassword()
		authRes := s.authMgr.AuthenticateRequestContext(r.Context(), r, masterPass)
		if authRes.Status == auth.StatusValid {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), authResultKey, authRes)))
			return
		}

		if authRes.Status == auth.StatusExpired {
			if diag.IsVerboseDebug() {
				diag.LogDebug("AUTH", "Expired session token on %s %s from %s [request_id=%s]", r.Method, r.URL.Path, ip, RequestID(r))
			}
			WriteErrorCode(w, r, http.StatusUnauthorized, "Session token expired", "token_expired")
			return
		}

		code := "bad_password"
		if authRes.Status == auth.StatusNoPassword {
			code = "no_password"
		} else if throttled {
			s.authMgr.RecordFailedAuth(ip, auth.ExtractHeaderCredential(r))
		}
		if diag.IsVerboseDebug() {
			diag.LogDebug("AUTH", "Unauthorized %s %s from %s (code=%s) [request_id=%s]", r.Method, r.URL.Path, ip, code, RequestID(r))
		}
		WriteErrorCode(w, r, http.StatusUnauthorized, "Unauthorized: authentication required", code)
	})
}

func AllowMethods(h http.HandlerFunc, methods ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		for _, m := range methods {
			if r.Method == m {
				h(w, r)
				return
			}
		}
		w.Header().Set("Allow", strings.Join(methods, ", "))
		WriteError(w, r, http.StatusMethodNotAllowed, "Method not allowed")
	}
}
