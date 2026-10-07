package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newSecTestServer builds the real router + middleware chain over a temp
// storage root and returns the handler and a valid session cookie.
func newSecTestServer(t *testing.T) (http.Handler, *http.Cookie) {
	t.Helper()
	oldRoot, oldTrash, oldPass, oldSecret := rootDir, trashDirPath, masterPassword, sessionSecret
	t.Cleanup(func() { rootDir, trashDirPath, masterPassword, sessionSecret = oldRoot, oldTrash, oldPass, oldSecret })

	rootDir = filepath.Join(t.TempDir(), "vault")
	trashDirPath = filepath.Join(rootDir, ".trash")
	if err := os.MkdirAll(trashDirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	masterPassword = "test-password"
	sessionSecret = []byte("0123456789abcdef0123456789abcdef")
	return newHTTPHandler(newRouter()), &http.Cookie{Name: "cv_session", Value: createSessionToken(3600e9)}
}

func do(h http.Handler, method, target string, cookie *http.Cookie, hdr map[string]string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.RemoteAddr = "192.0.2.50:40000"
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		if k == "RemoteAddr" {
			req.RemoteAddr = v
			continue
		}
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestStateChangingRoutesRejectGET(t *testing.T) {
	h, cookie := newSecTestServer(t)
	victim := filepath.Join(rootDir, "keep.txt")
	if err := os.WriteFile(victim, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A cross-site <a href> / top-level navigation carries the Lax cookie with GET.
	for _, p := range []string{"/api/fs/permanent?path=/keep.txt", "/api/fs/delete?path=/keep.txt",
		"/api/fs/abort-stream?stream_id=x", "/api/logout", "/api/login"} {
		if rec := do(h, http.MethodGet, p, cookie, nil, ""); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("GET %s = %d, want 405", p, rec.Code)
		}
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatal("a GET request deleted a file")
	}
}

func TestCrossSiteWritesBlocked(t *testing.T) {
	h, cookie := newSecTestServer(t)
	body := `{"path":"/","name":"x","type":"directory"}`
	cases := []struct {
		hdr  map[string]string
		want int
	}{
		{map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{map[string]string{"Origin": "https://attacker.example"}, http.StatusForbidden},
		{map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusOK},
		{nil, http.StatusOK}, // non-browser clients (no Origin/Sec-Fetch-*)
	}
	for i, c := range cases {
		b := strings.Replace(body, `"x"`, `"dir`+string(rune('a'+i))+`"`, 1)
		if rec := do(h, http.MethodPost, "/api/fs/mkdir", cookie, c.hdr, b); rec.Code != c.want {
			t.Errorf("case %d: POST mkdir = %d, want %d (%s)", i, rec.Code, c.want, rec.Body.String())
		}
	}
}

func TestSystemEndpointsAreLocalOnly(t *testing.T) {
	h, cookie := newSecTestServer(t)
	for _, p := range []string{"/api/system/health", "/api/system/debug", "/api/system/logs", "/api/system/tailscale"} {
		if rec := do(h, http.MethodGet, p, cookie, nil, ""); rec.Code != http.StatusNotFound {
			t.Errorf("remote GET %s = %d, want 404", p, rec.Code)
		}
		proxied := map[string]string{"RemoteAddr": "127.0.0.1:5000", "X-Forwarded-For": "192.0.2.9"}
		if rec := do(h, http.MethodGet, p, cookie, proxied, ""); rec.Code != http.StatusNotFound {
			t.Errorf("proxied GET %s = %d, want 404", p, rec.Code)
		}
		local := map[string]string{"RemoteAddr": "127.0.0.1:5000"}
		if rec := do(h, http.MethodGet, p, nil, local, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("local unauthenticated GET %s = %d, want 401", p, rec.Code)
		}
	}
	local := map[string]string{"RemoteAddr": "127.0.0.1:5000"}
	if rec := do(h, http.MethodGet, "/api/system/logs", cookie, local, ""); rec.Code != http.StatusOK {
		t.Errorf("local authenticated logs = %d, want 200", rec.Code)
	}
}

func TestEveryFileEndpointRequiresAuth(t *testing.T) {
	h, _ := newSecTestServer(t)
	for _, p := range []string{"/api/session", "/api/fs", "/api/fs/list?path=/", "/api/fs/raw?path=/x", "/api/fs/stats",
		"/api/fs/trash", "/api/fs/search?query=a", "/api/fs/properties?path=/", "/api/fs/download?paths=/x",
		"/api/fs/thumbnail?path=/x", "/api/fs/video/info?path=/x", "/files/x"} {
		if rec := do(h, http.MethodGet, p, nil, nil, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s without session = %d, want 401", p, rec.Code)
		}
	}
}

func TestErrorsAreGenericWithRequestID(t *testing.T) {
	h, cookie := newSecTestServer(t)
	for _, p := range []string{"/api/fs/list?path=/missing", "/api/fs/properties?path=/../../etc/passwd",
		"/api/fs/raw?path=/nope", "/api/nope", "/api/fs/video/info?path=/nope.mp4", "/api/fs/content?path=/nope"} {
		rec := do(h, http.MethodGet, p, cookie, nil, "")
		if rec.Code < 400 {
			continue
		}
		body := rec.Body.String()
		if strings.Contains(body, rootDir) || strings.Contains(body, "/tmp") || strings.Contains(body, "no such file") {
			t.Errorf("GET %s leaks host details: %s", p, body)
		}
		var e struct {
			Error     string `json:"error"`
			RequestID string `json:"request_id"`
		}
		if json.Unmarshal(rec.Body.Bytes(), &e) != nil || e.Error == "" || e.RequestID == "" {
			if !strings.HasPrefix(p, "/api/fs/raw") { // raw may use the stdlib file server's 404
				t.Errorf("GET %s: want JSON error with request_id, got %q", p, body)
			}
		}
		if rec.Header().Get("X-Request-ID") == "" {
			t.Errorf("GET %s: missing X-Request-ID", p)
		}
	}
}

func TestResponsesNeverContainHostPaths(t *testing.T) {
	h, cookie := newSecTestServer(t)
	_ = os.MkdirAll(filepath.Join(rootDir, "docs"), 0o755)
	_ = os.WriteFile(filepath.Join(rootDir, "docs", "a,b.txt"), []byte("hello"), 0o644)
	do(h, http.MethodPost, "/api/fs/trash", cookie, nil, `{"path":"/docs/a,b.txt"}`)
	for _, p := range []string{"/api/fs/list?path=/", "/api/fs/list?path=/docs", "/api/fs/stats", "/api/fs/trash",
		"/api/fs/properties?path=/docs", "/api/fs/search?query=a", "/"} {
		rec := do(h, http.MethodGet, p, cookie, nil, "")
		if strings.Contains(rec.Body.String(), rootDir) {
			t.Errorf("GET %s exposes the storage root path", p)
		}
	}
}

func TestNoDirectoryListingAndSPAFallback(t *testing.T) {
	h, _ := newSecTestServer(t)
	for _, p := range []string{"/assets/", "/assets", "/ui/", "/fallback/"} {
		rec := do(h, http.MethodGet, p, nil, nil, "")
		if strings.Contains(rec.Body.String(), "<pre>") && strings.Contains(rec.Body.String(), "href=") {
			t.Errorf("GET %s returned a directory listing", p)
		}
	}
	if rec := do(h, http.MethodGet, "/trash", nil, nil, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<html") {
		t.Errorf("SPA deep link /trash = %d", rec.Code)
	}
	if rec := do(h, http.MethodGet, "/assets/missing.js", nil, nil, ""); rec.Code != http.StatusNotFound {
		t.Errorf("missing asset = %d, want 404", rec.Code)
	}
	rec := do(h, http.MethodGet, "/", nil, nil, "")
	if rec.Header().Get("Server") != "" || rec.Header().Get("X-Powered-By") != "" {
		t.Error("server-identifying header sent")
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "'unsafe-eval'") || strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
		t.Errorf("CSP must allow only own scripts (no JS eval/inline), got %q", csp)
	}
}

func TestSafePathBlocksSymlinkEscapes(t *testing.T) {
	_, _ = newSecTestServer(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(rootDir, "link")); err != nil {
		t.Skip("symlinks unsupported")
	}
	for _, p := range []string{"/link", "/link/existing", "/link/new-file.txt", "/link/new/dir/file"} {
		if _, err := safePath(p); err == nil {
			t.Errorf("safePath(%q) allowed a path outside the root", p)
		}
	}
	if _, err := safePath("/fine/new-file.txt"); err != nil {
		t.Errorf("safePath rejected a normal new path: %v", err)
	}
}

func TestArchiveDownloadHandlesCommasInNames(t *testing.T) {
	h, cookie := newSecTestServer(t)
	_ = os.WriteFile(filepath.Join(rootDir, "a,b.txt"), []byte("comma"), 0o644)
	_ = os.WriteFile(filepath.Join(rootDir, "c.txt"), []byte("c"), 0o644)

	rec := do(h, http.MethodGet, "/api/fs/download?paths="+url.QueryEscape("/a,b.txt"), cookie, nil, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "comma" {
		t.Errorf("single comma name: %d %q", rec.Code, rec.Body.String())
	}
	q := "paths=" + url.QueryEscape("/a,b.txt") + "&paths=" + url.QueryEscape("/c.txt")
	rec = do(h, http.MethodGet, "/api/fs/download?"+q, cookie, nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Disposition"), ".zip") {
		t.Errorf("multi download: %d %v", rec.Code, rec.Header())
	}
}

func TestRawUserFilesAreSandboxed(t *testing.T) {
	h, cookie := newSecTestServer(t)
	_ = os.WriteFile(filepath.Join(rootDir, "evil.html"), []byte("<script>alert(1)</script>"), 0o644)
	_ = os.WriteFile(filepath.Join(rootDir, "doc.pdf"), []byte("%PDF-1.4"), 0o644)
	for _, p := range []string{"/api/fs/raw?path=/evil.html", "/files/evil.html"} {
		rec := do(h, http.MethodGet, p, cookie, nil, "")
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.HasPrefix(csp, "sandbox") {
			t.Errorf("GET %s: user HTML served without sandbox CSP (%q)", p, csp)
		}
	}
	rec := do(h, http.MethodGet, "/api/fs/raw?path=/doc.pdf", cookie, nil, "")
	if strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Error("PDFs must not be sandboxed (breaks the browser PDF viewer)")
	}
	if xfo := rec.Header().Get("X-Frame-Options"); xfo != "SAMEORIGIN" {
		t.Errorf("PDF preview iframe needs SAMEORIGIN framing, got %q", xfo)
	}
}

func TestSessionProbe(t *testing.T) {
	h, cookie := newSecTestServer(t)
	if rec := do(h, http.MethodGet, "/api/session", cookie, nil, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"authenticated":true`) {
		t.Fatalf("valid session: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(h, http.MethodGet, "/api/session", nil, nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no session: %d", rec.Code)
	}
}

func TestCancelledVideoStreamIsNotAnError(t *testing.T) {
	_, _ = newSecTestServer(t)
	_ = os.WriteFile(filepath.Join(rootDir, "clip.mkv"), []byte("not really a video"), 0o644)
	before := len(GlobalLogBuffer.GetErrors(1000))

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the browser dropped the request before ffmpeg started
	req := httptest.NewRequest(http.MethodGet, "/api/fs/video/stream?path=/clip.mkv", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	handleVideoStream(rec, req)

	if rec.Code == http.StatusInternalServerError {
		t.Fatalf("cancelled request answered with 500")
	}
	if after := len(GlobalLogBuffer.GetErrors(1000)); after != before {
		t.Fatalf("cancelled request logged %d error(s)", after-before)
	}
}

func TestArchiveDownloadCanForceZipForOneFile(t *testing.T) {
	h, cookie := newSecTestServer(t)
	_ = os.WriteFile(filepath.Join(rootDir, "one.txt"), []byte("hello"), 0o644)
	rec := do(h, http.MethodGet, "/api/fs/download?paths=%2Fone.txt", cookie, nil, "")
	if rec.Body.String() != "hello" {
		t.Fatalf("plain single-file download changed: %q", rec.Body.String())
	}
	rec = do(h, http.MethodGet, "/api/fs/download?paths=%2Fone.txt&zip=1", cookie, nil, "")
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "one.txt.zip") || !strings.HasPrefix(rec.Body.String(), "PK") {
		t.Fatalf("zip=1 must return a zip archive, got %v", rec.Header())
	}
}
