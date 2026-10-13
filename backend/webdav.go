package main

import (
	"bytes"
	"context"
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

	"golang.org/x/net/webdav"
)

// WebDAV access to the storage at /dav/, used by the VaultDrive apps
// (rclone + WinFsp on Windows) and by any WebDAV client (Windows "Map network
// drive", macOS Finder, Linux file managers). Paths go through the same
// sandbox as the web API, the trash and cache folders are hidden, and deleting
// moves items to the CloudVault trash instead of erasing them.
//
// Sign-in uses the master password: there is no separate drive credential.
// Clients that can send a token use the same headers as the JSON API
// (Authorization: Bearer, X-CloudVault-Token, X-API-Key); clients that can
// only show a password box -- Windows "Map network drive", Finder, rclone's
// user/pass -- send it as HTTP Basic, with any user name. Both go through the
// per-IP limit on failed sign-ins that protects /api/login.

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
		if r.Method == "PROPFIND" && serveQuota(w, r) {
			return
		}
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

// davChallenge asks a WebDAV client for the master password. Windows and
// macOS only show their password box when they get this header.
const davChallenge = `Basic realm="CloudVault", charset="UTF-8"`

// davAuth requires the master password, sent either the way the JSON API
// takes it (Authorization: Bearer and friends) or as HTTP Basic, which is all
// an operating system's "map a network drive" dialog can send. Failed
// attempts count against the same per-IP limit as /api/login, so the master
// password cannot be brute-forced through WebDAV either.
func davAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serverLocked.Load() {
			writeError(w, r, http.StatusServiceUnavailable, lockedMessage)
			return
		}
		// A credential has to be sent on purpose. A browser session cookie is
		// deliberately not enough, even though the JSON API takes one: no
		// drive client uses cookies, and leaving them out means no page in a
		// browser can reach the files through this endpoint.
		_, pass, hasBasic := r.BasicAuth()
		if !hasBasic && !headerCredentials(r) {
			w.Header().Set("WWW-Authenticate", davChallenge)
			writeErrorCode(w, r, http.StatusUnauthorized, "Authentication required", "no_password")
			return
		}

		// Every guess counts, including from this machine: unlike the terminal
		// dashboard, no WebDAV client needs an exemption here.
		ip := clientIP(r)
		if wait := loginRetryAfter(ip); wait > 0 {
			writeRateLimited(w, r, wait, "Too many failed sign-in attempts. Please wait 1 minute.")
			return
		}
		if !hasValidSession(r) && !(hasBasic && masterPasswordMatches(pass)) {
			recordFailedLogin(ip)
			w.Header().Set("WWW-Authenticate", davChallenge)
			writeErrorCode(w, r, http.StatusUnauthorized, "Invalid password", "bad_password")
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
	if isOSJunk(filepath.Base(full)) {
		return true
	}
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

// How much room is left is a WebDAV property (RFC 4331), and it is the only
// way a mounted drive can show anything but a made-up size: rclone asks for
// these two and falls back to reporting a petabyte when they are missing.
// golang.org/x/net/webdav serves a fixed set of properties and these are not
// among them, so the request is answered here instead.

const (
	quotaAvailable = "quota-available-bytes"
	quotaUsed      = "quota-used-bytes"
)

// serveQuota answers a PROPFIND that asks only about space. It reports
// whether it handled the request; anything else is left to the WebDAV
// library, where these properties come back "not found" as before.
func serveQuota(w http.ResponseWriter, r *http.Request) bool {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	r.Body.Close()
	// The body is put back either way: not handling it here must leave the
	// request exactly as it arrived.
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil || !asksOnlyForQuota(body) {
		return false
	}

	used := cachedVaultSize()
	_, available := uploadLimit()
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

// asksOnlyForQuota reports whether a PROPFIND body asks for the space
// properties and nothing else. A request that also wants other properties is
// left alone, so this never has to reproduce what the library already serves.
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

// A mounted drive asks how full it is every time the folder is opened or the
// drive's properties are shown, and measuring the vault means walking all of
// it. The answer is kept for a short while so that stays cheap; being a
// minute out of date in a properties window costs nothing.
var (
	vaultSizeMu  sync.Mutex
	vaultSizeVal int64
	vaultSizeAt  time.Time
	vaultSizeTTL = time.Minute
)

func cachedVaultSize() int64 {
	vaultSizeMu.Lock()
	defer vaultSizeMu.Unlock()
	if !vaultSizeAt.IsZero() && time.Since(vaultSizeAt) < vaultSizeTTL {
		return vaultSizeVal
	}
	vaultSizeVal, _, _ = vaultTotals()
	vaultSizeAt = time.Now()
	return vaultSizeVal
}
