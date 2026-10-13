package main

// HTTP hardening: request IDs, generic error responses, panic recovery,
// security headers, cross-site write protection, local-only system endpoints
// and a static file handler that never lists directories.
//
// Rule: clients only ever see a short generic message plus a request ID.
// Details (errors, paths, stack traces) are logged server-side under that ID.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type ctxKey int

const requestIDKey ctxKey = iota

// requestID returns the correlation ID assigned to r (empty outside the middleware).
func requestID(r *http.Request) string {
	if r == nil {
		return ""
	}
	id, _ := r.Context().Value(requestIDKey).(string)
	return id
}

func newRequestID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// writeError sends {"error": msg, "request_id": id} with the given status.
// msg must be a fixed, user-facing message - never an error string or path.
func writeError(w http.ResponseWriter, r *http.Request, status int, msg string) {
	id := requestID(r)
	if status >= 500 && r != nil {
		LogError("HTTP", nil, "%s %s -> %d %q [request_id=%s]", r.Method, r.URL.Path, status, msg, id)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg, "request_id": id})
}

// writeErrorCode is writeError plus a machine-readable "code" (for example
// "no_password", "bad_password", "rate_limited") that clients can act on.
func writeErrorCode(w http.ResponseWriter, r *http.Request, status int, msg, code string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg, "code": code, "request_id": requestID(r)})
}

// writeFSError maps filesystem errors to structured HTTP responses:
// 404 with code "not_found" for missing files/directories,
// 403 with code "permission_denied" for permission errors,
// and status 500 with code "internal_error" for unexpected errors.
// defaultMsg is preserved in the "error" field for human-readable compatibility.
func writeFSError(w http.ResponseWriter, r *http.Request, err error, defaultMsg string) {
	switch {
	case errors.Is(err, fs.ErrNotExist) || os.IsNotExist(err):
		writeErrorCode(w, r, http.StatusNotFound, defaultMsg, "not_found")
	case errors.Is(err, fs.ErrPermission) || os.IsPermission(err):
		writeErrorCode(w, r, http.StatusForbidden, "Permission denied", "permission_denied")
	default:
		writeErrorCode(w, r, http.StatusInternalServerError, defaultMsg, "internal_error")
	}
}

// writeRateLimited answers 429 with Retry-After (whole seconds, at least 1).
func writeRateLimited(w http.ResponseWriter, r *http.Request, wait time.Duration, msg string) {
	secs := int((wait + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeErrorCode(w, r, http.StatusTooManyRequests, msg, "rate_limited")
}

// serverError logs err with the request ID and sends a generic 500.
func serverError(w http.ResponseWriter, r *http.Request, msg string, err error) {
	LogError("HTTP", err, "%s %s: %s [request_id=%s]", r.Method, r.URL.Path, msg, requestID(r))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusInternalServerError)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg, "request_id": requestID(r)})
}

// requestIDMiddleware assigns every request a correlation ID (X-Request-ID).
func requestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := newRequestID()
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey, id)))
	})
}

// recoverMiddleware turns a handler panic into a generic 500; the panic value
// and stack are logged server-side only.
func recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				buf := make([]byte, 4096)
				n := runtime.Stack(buf, false)
				LogError("PANIC", fmt.Errorf("%v", v), "%s %s [request_id=%s]\n%s", r.Method, r.URL.Path, requestID(r), buf[:n])
				writeError(w, r, http.StatusInternalServerError, "Something went wrong. Please try again.")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// contentSecurityPolicy only allows the app's own scripts and connections.
// Inline styles are allowed because Vue/Tailwind set style attributes.
// 'wasm-unsafe-eval' lets the PDF reader compile its bundled WebAssembly
// image decoders (scanned PDFs); it does not allow JavaScript eval.
const contentSecurityPolicy = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; media-src 'self' blob:; font-src 'self' data:; connect-src 'self'; " +
	"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'"

// rawFileCSP is sent with user files served inline (/api/fs/raw, /files/).
// `sandbox` gives an uploaded HTML/SVG file an opaque origin with scripts
// disabled, so a stored file can never run code as the CloudVault app.
const rawFileCSP = "sandbox; default-src 'none'; img-src 'self' data: blob:; media-src 'self' blob:; " +
	"style-src 'unsafe-inline'; frame-ancestors 'self'"

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN") // PDFs are previewed in a same-origin iframe
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if r.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/files/") || isDAVPath(r.URL.Path) {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// isSafeMethod reports methods that must not change state.
func isSafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// sameOriginWritesMiddleware rejects state-changing requests initiated by
// another site (CSRF defence in depth on top of SameSite cookies). Browsers
// send Sec-Fetch-Site and/or Origin; non-browser clients send neither.
func sameOriginWritesMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isSafeMethod(r.Method) && isCrossSite(r) {
			writeError(w, r, http.StatusForbidden, "Cross-site request blocked")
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
		u, err := url.Parse(origin)
		return err != nil || !strings.EqualFold(u.Host, r.Host)
	}
	return false
}

// localOnly serves a handler only to requests made directly from this machine
// (the terminal dashboard and local monitoring). Requests that arrive through
// Tailscale, a reverse proxy or the network get 404, so the endpoints are not
// even discoverable remotely.
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isDirectLocalRequest(r) {
			writeError(w, r, http.StatusNotFound, "Not found")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isDirectLocalRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return false
	}
	// Loopback but forwarded by a local proxy (e.g. `tailscale serve`): not local.
	for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Host", "Forwarded", "X-Real-Ip", "Tailscale-User-Login"} {
		if r.Header.Get(h) != "" {
			return false
		}
	}
	return true
}

// allowMethods wraps a handler so only the listed methods reach it.
func allowMethods(h http.HandlerFunc, methods ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		for _, m := range methods {
			if r.Method == m {
				h(w, r)
				return
			}
		}
		w.Header().Set("Allow", strings.Join(methods, ", "))
		writeError(w, r, http.StatusMethodNotAllowed, "Method not allowed")
	}
}

// spaHandler serves the embedded single-page app: real files are served as
// is, everything else (including directories) gets index.html. It never
// produces a directory listing.
func spaHandler(root fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isSafeMethod(r.Method) {
			writeError(w, r, http.StatusMethodNotAllowed, "Method not allowed")
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name != "" {
			if st, err := fs.Stat(root, name); err == nil && !st.IsDir() {
				if strings.HasPrefix(name, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				http.ServeFileFS(w, r, root, name)
				return
			}
			if strings.HasPrefix(name, "assets/") || path.Ext(name) != "" {
				writeError(w, r, http.StatusNotFound, "Not found")
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, root, "index.html")
	})
}
