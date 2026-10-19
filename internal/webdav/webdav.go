package webdav

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"cloudvault/internal/auth"
	"cloudvault/internal/storage"
	"cloudvault/internal/storage/junk"
	xwebdav "golang.org/x/net/webdav"
)

const (
	DefaultPrefix  = "/dav"
	davChallenge   = `Basic realm="CloudVault", charset="UTF-8"`
	quotaAvailable = "quota-available-bytes"
	quotaUsed      = "quota-used-bytes"
)

type Options struct {
	Prefix            string
	Storage           *storage.Storage
	AuthManager       *auth.Manager
	GetMasterPassword func() string
	IsLocked          func() bool
	LogWarn           func(subsystem, format string, args ...any)
}

type Server struct {
	opts         Options
	prefix       string
	vaultSizeMu  sync.Mutex
	vaultSizeVal int64
	vaultSizeAt  time.Time
}

// IsDAVPath reports whether a request path targets the WebDAV endpoint.
func IsDAVPath(p string, prefix ...string) bool {
	pref := DefaultPrefix
	if len(prefix) > 0 && prefix[0] != "" {
		pref = prefix[0]
	}
	return p == pref || strings.HasPrefix(p, pref+"/")
}

func writeDAVJSON(w http.ResponseWriter, status int, msg, code string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	payload := map[string]string{"error": msg}
	if code != "" {
		payload["code"] = code
	}
	_ = json.NewEncoder(w).Encode(payload)
}

// NewHandler creates a WebDAV HTTP handler integrated with CloudVault storage, auth, and quota.
func NewHandler(opts Options) http.Handler {
	prefix := opts.Prefix
	if prefix == "" {
		prefix = DefaultPrefix
	}

	s := &Server{
		opts:   opts,
		prefix: prefix,
	}

	fs := vaultDAVFS{server: s}
	h := &xwebdav.Handler{
		Prefix:     prefix,
		FileSystem: fs,
		LockSystem: xwebdav.NewMemLS(),
		Logger: func(r *http.Request, err error) {
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				if s.opts.LogWarn != nil {
					s.opts.LogWarn("DAV", "%s %s: %v", r.Method, r.URL.Path, err)
				}
			}
		},
	}

	return s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PROPFIND" && s.serveQuota(w, r) {
			return
		}
		if r.Method == http.MethodPut {
			effective, available := s.opts.Storage.UploadLimit()
			if effective >= 0 {
				if r.ContentLength > effective {
					s.rejectOversizeUpload(w, r, available)
					return
				}
				r.Body = http.MaxBytesReader(w, r.Body, effective)
			}
			exhausted := false
			r = r.WithContext(context.WithValue(r.Context(), davReserveKey{}, &exhausted))
			w = &davSpaceWriter{ResponseWriter: w, exhausted: &exhausted}
			if v := r.Header.Get("X-OC-Mtime"); v != "" {
				if sec, err := strconv.ParseInt(v, 10, 64); err == nil && sec > 0 {
					r = r.WithContext(context.WithValue(r.Context(), davMtimeKey{}, time.Unix(sec, 0)))
					w.Header().Set("X-OC-Mtime", "accepted")
				}
			}
		}
		h.ServeHTTP(w, r)
	}))
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.opts.IsLocked != nil && s.opts.IsLocked() {
			writeDAVJSON(w, http.StatusServiceUnavailable, "The server is temporarily locked", "server_locked")
			return
		}

		_, pass, hasBasic := r.BasicAuth()
		hasHeaderCreds := auth.HeaderCredentials(r)

		if !hasBasic && !hasHeaderCreds {
			w.Header().Set("WWW-Authenticate", davChallenge)
			writeDAVJSON(w, http.StatusUnauthorized, "Authentication required", "no_password")
			return
		}

		ip := auth.ClientIP(r)
		if wait := s.opts.AuthManager.LoginRetryAfter(ip); wait > 0 {
			secs := int((wait + time.Second - 1) / time.Second)
			if secs < 1 {
				secs = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			writeDAVJSON(w, http.StatusTooManyRequests, "Too many failed sign-in attempts. Please wait 1 minute.", "rate_limited")
			return
		}

		mp := ""
		if s.opts.GetMasterPassword != nil {
			mp = s.opts.GetMasterPassword()
		}

		valid := false
		if hasBasic && s.opts.AuthManager.AuthenticateCandidate(pass, mp).Status == auth.StatusValid {
			valid = true
		} else if hasHeaderCreds {
			authHeader := r.Header.Get("Authorization")
			if strings.HasPrefix(authHeader, "Bearer ") {
				token := strings.TrimPrefix(authHeader, "Bearer ")
				if s.opts.AuthManager.AuthenticateCandidate(token, mp).Status == auth.StatusValid {
					valid = true
				}
			} else if t := r.Header.Get("X-CloudVault-Token"); t != "" {
				if s.opts.AuthManager.AuthenticateCandidate(t, mp).Status == auth.StatusValid {
					valid = true
				}
			} else if t := r.Header.Get("X-API-Key"); t != "" {
				if s.opts.AuthManager.AuthenticateCandidate(t, mp).Status == auth.StatusValid {
					valid = true
				}
			}
		}

		if !valid {
			s.opts.AuthManager.RecordFailedLogin(ip)
			w.Header().Set("WWW-Authenticate", davChallenge)
			writeDAVJSON(w, http.StatusUnauthorized, "Invalid password", "bad_password")
			return
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) rejectOversizeUpload(w http.ResponseWriter, r *http.Request, available int64) {
	configured := s.opts.Storage.ConfiguredUploadBytes()
	if configured > 0 && (available < 0 || configured <= available) {
		writeDAVJSON(w, http.StatusRequestEntityTooLarge, "Upload exceeds configured limit", "request_too_large")
		return
	}
	writeDAVJSON(w, http.StatusInsufficientStorage, "Not enough free space to store the upload", "insufficient_storage")
}

func (s *Server) cachedVaultSize() int64 {
	s.vaultSizeMu.Lock()
	defer s.vaultSizeMu.Unlock()
	if !s.vaultSizeAt.IsZero() && time.Since(s.vaultSizeAt) < time.Minute {
		return s.vaultSizeVal
	}
	s.vaultSizeVal, _, _ = s.opts.Storage.VaultTotals()
	s.vaultSizeAt = time.Now()
	return s.vaultSizeVal
}

func (s *Server) serveQuota(w http.ResponseWriter, r *http.Request) bool {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	_ = r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil || !asksOnlyForQuota(body) {
		return false
	}

	used := s.cachedVaultSize()
	_, available := s.opts.Storage.UploadLimit()
	if available < 0 {
		available = 0
	}

	var out bytes.Buffer
	out.WriteString(xml.Header)
	out.WriteString(`<D:multistatus xmlns:D="DAV:"><D:response><D:href>`)
	xml.EscapeText(&out, []byte(r.URL.EscapedPath()))
	out.WriteString(`</D:href><D:propstat><D:prop>`)
	fmt.Fprintf(&out, `<D:%s>%d</D:%s>`, quotaAvailable, available, quotaAvailable)
	fmt.Fprintf(&out, `<D:%s>%d</D:%s>`, quotaUsed, used, quotaUsed)
	out.WriteString(`</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`)

	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = w.Write(out.Bytes())
	return true
}

func asksOnlyForQuota(body []byte) bool {
	var req struct {
		XMLName xml.Name `xml:"DAV: propfind"`
		Prop    *struct {
			Names []xml.Name `xml:",any"`
		} `xml:"DAV: prop"`
	}
	if err := xml.Unmarshal(body, &req); err != nil || req.Prop == nil || len(req.Prop.Names) == 0 {
		return false
	}
	for _, n := range req.Prop.Names {
		if n.Space != "DAV:" || (n.Local != quotaAvailable && n.Local != quotaUsed) {
			return false
		}
	}
	return true
}

type davMtimeKey struct{}
type davReserveKey struct{}

type davSpaceWriter struct {
	http.ResponseWriter
	exhausted *bool
	written   bool
}

func (w *davSpaceWriter) WriteHeader(code int) {
	if !w.written {
		w.written = true
		if code >= 400 && w.exhausted != nil && *w.exhausted {
			code = http.StatusInsufficientStorage
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

type vaultDAVFS struct {
	server *Server
}

func (fs vaultDAVFS) resolve(name string) (string, error) {
	full, err := fs.server.opts.Storage.SafePath(name)
	if err != nil {
		return "", os.ErrPermission
	}
	if fs.isHiddenFromDAV(full) {
		return "", os.ErrNotExist
	}
	return full, nil
}

func (fs vaultDAVFS) isHiddenFromDAV(full string) bool {
	if junk.IsOSJunk(filepath.Base(full)) {
		return true
	}
	root := filepath.Clean(fs.server.opts.Storage.RootDir())
	trash := filepath.Clean(fs.server.opts.Storage.TrashDir())
	hidden := []string{filepath.Join(root, ".trash"), filepath.Join(root, ".cache"), trash}

	for _, h := range hidden {
		if storage.IsWithin(full, h) {
			return true
		}
	}
	return false
}

func (fs vaultDAVFS) Mkdir(_ context.Context, name string, _ os.FileMode) error {
	full, err := fs.resolve(name)
	if err != nil {
		return err
	}
	return os.Mkdir(full, 0755)
}

func (fs vaultDAVFS) OpenFile(ctx context.Context, name string, flag int, _ os.FileMode) (xwebdav.File, error) {
	full, err := fs.resolve(name)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(full, flag, 0644)
	if err != nil {
		return nil, err
	}
	df := &davFile{File: f, full: full, fs: fs}
	if flag&(os.O_WRONLY|os.O_RDWR) != 0 {
		if t, ok := ctx.Value(davMtimeKey{}).(time.Time); ok {
			df.mtime = t
		}
		df.guard = fs.server.opts.Storage.NewReserveGuard()
		if flagPtr, ok := ctx.Value(davReserveKey{}).(*bool); ok {
			df.exhausted = flagPtr
		}
	}
	return df, nil
}

func (fs vaultDAVFS) RemoveAll(_ context.Context, name string) error {
	clean := path.Clean("/" + name)
	if clean == "/" {
		return os.ErrPermission
	}
	_, err := fs.resolve(clean)
	if err != nil {
		return err
	}
	_, err = fs.server.opts.Storage.MoveToTrash(clean, "")
	return err
}

func (fs vaultDAVFS) Rename(_ context.Context, oldName, newName string) error {
	from, err := fs.resolve(oldName)
	if err != nil {
		return err
	}
	to, err := fs.resolve(newName)
	if err != nil {
		return err
	}
	if path.Clean("/"+oldName) == "/" {
		return os.ErrPermission
	}
	return os.Rename(from, to)
}

func (fs vaultDAVFS) Stat(_ context.Context, name string) (os.FileInfo, error) {
	full, err := fs.resolve(name)
	if err != nil {
		return nil, err
	}
	return os.Stat(full)
}

type davFile struct {
	*os.File
	full      string
	mtime     time.Time
	guard     *storage.ReserveGuard
	exhausted *bool
	fs        vaultDAVFS
	wrote     bool
}

func (f *davFile) Write(p []byte) (int, error) {
	f.wrote = true
	n, err := f.File.Write(p)
	if err != nil || f.guard == nil {
		return n, err
	}
	if err := f.guard.Track(n); err != nil {
		if f.exhausted != nil {
			*f.exhausted = true
		}
		return n, err
	}
	return n, nil
}

func (f *davFile) Readdir(count int) ([]os.FileInfo, error) {
	infos, err := f.File.Readdir(count)
	out := infos[:0]
	for _, fi := range infos {
		if !f.fs.isHiddenFromDAV(filepath.Join(f.full, fi.Name())) {
			out = append(out, fi)
		}
	}
	return out, err
}

func (f *davFile) Close() error {
	// A PUT is only acknowledged once its data is on disk, so a crash right
	// after the 201 cannot leave an empty or truncated file behind.
	var syncErr error
	if f.wrote {
		syncErr = f.File.Sync()
	}
	err := f.File.Close()
	if syncErr != nil {
		return syncErr
	}
	if err == nil && f.wrote {
		err = storage.SyncDir(filepath.Dir(f.full))
	}
	if err == nil && !f.mtime.IsZero() {
		_ = os.Chtimes(f.full, f.mtime, f.mtime)
	}
	return err
}
