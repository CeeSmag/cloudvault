package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/webdav"
)

// WebDAV access to the storage at /dav/, used by the Windows drive app
// (rclone + WinFsp) and by any WebDAV client (Windows "Map network drive",
// macOS Finder, Linux file managers). Sign-in is HTTP Basic with an app
// password (any user name). Paths go through the same sandbox as the web
// API, the trash and cache folders are hidden, and deleting moves items to
// the CloudVault trash instead of erasing them.

const davPrefix = "/dav"

func newDAVHandler() http.Handler {
	h := &webdav.Handler{
		Prefix:     davPrefix,
		FileSystem: vaultDAVFS{},
		LockSystem: webdav.NewMemLS(),
		Logger: func(r *http.Request, err error) {
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				LogWarn("DAV", "%s %s: %v", r.Method, r.URL.Path, err)
			}
		},
	}
	return davAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			// Same bounds as the web API: max_upload_mb (0 = unlimited) and
			// always the free space left above the system reserve.
			effective, available := uploadLimit()
			if effective >= 0 {
				if r.ContentLength > effective {
					rejectOversizeUpload(w, r, available)
					return
				}
				r.Body = http.MaxBytesReader(w, r.Body, effective)
			}
			// The reserve is re-checked while the file is written, because a
			// chunked PUT sends no Content-Length.
			exhausted := false
			r = r.WithContext(context.WithValue(r.Context(), davReserveKey{}, &exhausted))
			w = &davSpaceWriter{ResponseWriter: w, exhausted: &exhausted}
			// rclone sends the file's modification time; it is applied when the
			// upload finishes so copies keep their original dates.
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

// davAuth requires a valid app password, with the same per-client limit on
// failed attempts as the web login.
func davAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serverLocked.Load() {
			writeError(w, r, http.StatusServiceUnavailable, lockedMessage)
			return
		}
		ip := clientIP(r)
		_, pass, hasAuth := r.BasicAuth()
		if hasAuth {
			if wait := loginRetryAfter(ip); wait > 0 {
				writeRateLimited(w, r, wait, "Too many failed sign-in attempts. Please wait 1 minute.")
				return
			}
		}
		if !hasAuth {
			w.Header().Set("WWW-Authenticate", `Basic realm="CloudVault", charset="UTF-8"`)
			writeErrorCode(w, r, http.StatusUnauthorized, "Authentication required", "no_password")
			return
		}
		if _, ok := checkAppPassword(pass); !ok {
			recordFailedLogin(ip)
			w.Header().Set("WWW-Authenticate", `Basic realm="CloudVault", charset="UTF-8"`)
			writeErrorCode(w, r, http.StatusUnauthorized, "Invalid app password", "bad_password")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type davMtimeKey struct{}

// vaultDAVFS is a webdav.FileSystem rooted at the storage directory.
type vaultDAVFS struct{}

// resolve maps a WebDAV path to a sandboxed host path; the trash and the
// thumbnail cache do not exist as far as WebDAV is concerned.
func (vaultDAVFS) resolve(name string) (string, error) {
	full, err := safePath(name)
	if err != nil {
		return "", os.ErrPermission
	}
	if isHiddenFromDAV(full) {
		return "", os.ErrNotExist
	}
	return full, nil
}

func isHiddenFromDAV(full string) bool {
	root := filepath.Clean(rootDir)
	hidden := []string{filepath.Join(root, ".trash"), filepath.Join(root, ".cache")}
	if trashDirPath != "" {
		hidden = append(hidden, filepath.Clean(trashDirPath))
	}
	for _, h := range hidden {
		if isWithin(full, h) {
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

func (fs vaultDAVFS) OpenFile(ctx context.Context, name string, flag int, _ os.FileMode) (webdav.File, error) {
	full, err := fs.resolve(name)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(full, flag, 0644)
	if err != nil {
		return nil, err
	}
	df := &davFile{File: f, full: full}
	if flag&(os.O_WRONLY|os.O_RDWR) != 0 {
		if t, ok := ctx.Value(davMtimeKey{}).(time.Time); ok {
			df.mtime = t
		}
		df.guard = newReserveGuard()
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
	full, err := fs.resolve(clean)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(full); err != nil {
		return err
	}
	// Deleting from the drive goes to the CloudVault trash (restorable for
	// the retention period), like deleting in the web app.
	_, err = moveToTrash(clean)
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

// davReserveKey carries the flag a PUT sets when the free-space reserve
// stopped the write, so the answer can be 507 instead of a generic error.
type davReserveKey struct{}

// davSpaceWriter turns the error status of a PUT into 507 Insufficient
// Storage when the reserve guard stopped the upload: x/net/webdav picks the
// status itself and offers no hook for it.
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

// davFile hides the trash and cache folders from directory listings, keeps
// the free-space reserve while a file is written, and applies the client's
// modification time when an upload is closed.
type davFile struct {
	*os.File
	full      string
	mtime     time.Time
	guard     *reserveGuard
	exhausted *bool
}

// Write keeps the system reserve intact: a PUT that would fill the disk past
// it stops here, and the handler answers 507.
func (f *davFile) Write(p []byte) (int, error) {
	n, err := f.File.Write(p)
	if err != nil || f.guard == nil {
		return n, err
	}
	if err := f.guard.track(n); err != nil {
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
		if !isHiddenFromDAV(filepath.Join(f.full, fi.Name())) {
			out = append(out, fi)
		}
	}
	return out, err
}

func (f *davFile) Close() error {
	err := f.File.Close()
	if err == nil && !f.mtime.IsZero() {
		_ = os.Chtimes(f.full, f.mtime, f.mtime)
	}
	return err
}

// isDAVPath reports requests for the WebDAV endpoint.
func isDAVPath(p string) bool {
	return p == davPrefix || strings.HasPrefix(p, davPrefix+"/")
}
