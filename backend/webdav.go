package main

import (
	"context"
	"errors"
	"net"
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
			if maxUploadMB > 0 {
				limit := maxUploadMB * 1024 * 1024
				if r.ContentLength > limit {
					writeError(w, r, http.StatusRequestEntityTooLarge, "Upload exceeds the size limit")
					return
				}
				r.Body = http.MaxBytesReader(w, r.Body, limit)
			}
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
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || ip == "" {
			ip = r.RemoteAddr
		}
		_, pass, hasAuth := r.BasicAuth()
		if hasAuth && !checkLoginRateLimit(ip) {
			writeError(w, r, http.StatusTooManyRequests, "Too many failed sign-in attempts. Please wait 1 minute.")
			return
		}
		if !hasAuth {
			w.Header().Set("WWW-Authenticate", `Basic realm="CloudVault", charset="UTF-8"`)
			writeError(w, r, http.StatusUnauthorized, "Authentication required")
			return
		}
		if _, ok := checkAppPassword(pass); !ok {
			recordFailedLogin(ip)
			w.Header().Set("WWW-Authenticate", `Basic realm="CloudVault", charset="UTF-8"`)
			writeError(w, r, http.StatusUnauthorized, "Invalid app password")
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

// davFile hides the trash and cache folders from directory listings and
// applies the client's modification time when an upload is closed.
type davFile struct {
	*os.File
	full  string
	mtime time.Time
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
