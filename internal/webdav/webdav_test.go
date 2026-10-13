package webdav_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/auth"
	"cloudvault/internal/storage"
	"cloudvault/internal/webdav"
)

func setupTestWebDAV(t *testing.T) (*httptest.Server, *auth.Manager, *storage.Storage, string) {
	t.Helper()
	tmp := t.TempDir()
	storeDir := filepath.Join(tmp, "vault")

	store, err := storage.New(storage.Options{
		RootDir:       storeDir,
		TrashDir:      filepath.Join(storeDir, ".trash"),
		MaxUploadMB:   5,
		DiskReserveMB: 0,
		TrashTTLDays:  30,
		IgnoreOSJunk:  true,
	})
	if err != nil {
		t.Fatalf("Failed to init storage: %v", err)
	}

	authMgr := auth.NewManager()
	if err := authMgr.Init(filepath.Join(tmp, "session.key")); err != nil {
		t.Fatalf("Failed to init auth manager: %v", err)
	}

	const masterPass = "dav-master-test-password"

	handler := webdav.NewHandler(webdav.Options{
		Prefix:      "/dav",
		Storage:     store,
		AuthManager: authMgr,
		GetMasterPassword: func() string {
			return masterPass
		},
		IsLocked: func() bool {
			return false
		},
	})

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	return srv, authMgr, store, masterPass
}

func davRequest(t *testing.T, srv *httptest.Server, pass, method, path, body string, headers map[string]string) *http.Response {
	t.Helper()
	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, srv.URL+path, bodyReader)
	if err != nil {
		t.Fatal(err)
	}
	if pass != "" {
		req.SetBasicAuth("user", pass)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func readBody(r *http.Response) string {
	b, _ := io.ReadAll(r.Body)
	return string(b)
}

func TestWebDAV_Auth(t *testing.T) {
	srv, _, _, pass := setupTestWebDAV(t)

	// 1. Missing credentials -> 401 with WWW-Authenticate Basic
	r := davRequest(t, srv, "", "PROPFIND", "/dav/", "", map[string]string{"Depth": "1"})
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("Expected 401 Unauthorized, got: %d", r.StatusCode)
	}
	if !strings.Contains(r.Header.Get("WWW-Authenticate"), `realm="CloudVault"`) {
		t.Errorf("Expected realm=CloudVault, got: %q", r.Header.Get("WWW-Authenticate"))
	}
	if !strings.Contains(readBody(r), "no_password") {
		t.Errorf("Expected error code no_password, got: %s", readBody(r))
	}

	// 2. Wrong credentials -> 401 bad_password
	r = davRequest(t, srv, "wrong-password", "PROPFIND", "/dav/", "", map[string]string{"Depth": "1"})
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("Expected 401, got: %d", r.StatusCode)
	}
	if !strings.Contains(readBody(r), "bad_password") {
		t.Errorf("Expected error code bad_password, got: %s", readBody(r))
	}

	// 3. Correct master password via Basic auth -> 207 Multi-Status
	r = davRequest(t, srv, pass, "PROPFIND", "/dav/", "", map[string]string{"Depth": "1"})
	if r.StatusCode != http.StatusMultiStatus {
		t.Fatalf("Expected 207 Multi-Status, got: %d", r.StatusCode)
	}
}

func TestWebDAV_TokenAuth(t *testing.T) {
	srv, authMgr, _, pass := setupTestWebDAV(t)

	token, _ := authMgr.CreateSessionToken(time.Hour)

	tests := []struct {
		name       string
		headers    map[string]string
		wantStatus int
	}{
		{"Bearer master password", map[string]string{"Authorization": "Bearer " + pass}, http.StatusMultiStatus},
		{"Bearer session token", map[string]string{"Authorization": "Bearer " + token}, http.StatusMultiStatus},
		{"X-CloudVault-Token", map[string]string{"X-CloudVault-Token": pass}, http.StatusMultiStatus},
		{"Invalid Bearer token", map[string]string{"Authorization": "Bearer invalid-garbage"}, http.StatusUnauthorized},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := map[string]string{"Depth": "1"}
			for k, v := range tt.headers {
				h[k] = v
			}
			r := davRequest(t, srv, "", "PROPFIND", "/dav/", "", h)
			if r.StatusCode != tt.wantStatus {
				t.Fatalf("%s: expected status %d, got %d", tt.name, tt.wantStatus, r.StatusCode)
			}
		})
	}
}

func TestWebDAV_CRUDOperations(t *testing.T) {
	srv, _, store, pass := setupTestWebDAV(t)

	// 1. MKCOL /dav/docs
	r := davRequest(t, srv, pass, "MKCOL", "/dav/docs", "", nil)
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("MKCOL /dav/docs expected 201 Created, got: %d", r.StatusCode)
	}
	if !store.ItemExists("/docs") {
		t.Fatalf("Expected /docs directory to exist in store")
	}

	// 2. PUT /dav/docs/test.txt
	content := "webdav file content"
	r = davRequest(t, srv, pass, "PUT", "/dav/docs/test.txt", content, nil)
	if r.StatusCode != http.StatusCreated && r.StatusCode != http.StatusNoContent {
		t.Fatalf("PUT /dav/docs/test.txt expected 201 or 204, got: %d", r.StatusCode)
	}
	if !store.ItemExists("/docs/test.txt") {
		t.Fatalf("Expected /docs/test.txt to exist in store")
	}

	// 3. GET /dav/docs/test.txt
	r = davRequest(t, srv, pass, "GET", "/dav/docs/test.txt", "", nil)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("GET expected 200, got: %d", r.StatusCode)
	}
	body := readBody(r)
	if body != content {
		t.Fatalf("GET body mismatch: expected %q, got %q", content, body)
	}

	// 4. MOVE /dav/docs/test.txt to /dav/docs/renamed.txt
	r = davRequest(t, srv, pass, "MOVE", "/dav/docs/test.txt", "", map[string]string{
		"Destination": srv.URL + "/dav/docs/renamed.txt",
	})
	if r.StatusCode != http.StatusCreated && r.StatusCode != http.StatusNoContent {
		t.Fatalf("MOVE expected 201 or 204, got: %d", r.StatusCode)
	}
	if store.ItemExists("/docs/test.txt") || !store.ItemExists("/docs/renamed.txt") {
		t.Fatalf("MOVE state inconsistent")
	}

	// 5. DELETE /dav/docs/renamed.txt (should move to .trash)
	r = davRequest(t, srv, pass, "DELETE", "/dav/docs/renamed.txt", "", nil)
	if r.StatusCode != http.StatusOK && r.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE expected 200 or 204, got: %d", r.StatusCode)
	}
	if store.ItemExists("/docs/renamed.txt") {
		t.Fatalf("Expected item to be removed from /docs")
	}
	trash, err := store.ListTrash()
	if err != nil || len(trash) != 1 {
		t.Fatalf("Expected 1 item in trash after WebDAV DELETE, got: %+v (err=%v)", trash, err)
	}
}

func TestWebDAV_QuotaPropfind(t *testing.T) {
	srv, _, _, pass := setupTestWebDAV(t)

	// RFC 4331 quota request
	propfindBody := `<?xml version="1.0" encoding="utf-8" ?>
<D:propfind xmlns:D="DAV:">
  <D:prop>
    <D:quota-available-bytes/>
    <D:quota-used-bytes/>
  </D:prop>
</D:propfind>`

	r := davRequest(t, srv, pass, "PROPFIND", "/dav/", propfindBody, map[string]string{
		"Depth":        "0",
		"Content-Type": "application/xml",
	})
	if r.StatusCode != http.StatusMultiStatus {
		t.Fatalf("Expected 207 Multi-Status for quota, got: %d", r.StatusCode)
	}
	respXML := readBody(r)
	if !strings.Contains(respXML, "quota-available-bytes") || !strings.Contains(respXML, "quota-used-bytes") {
		t.Fatalf("Quota response does not contain expected RFC 4331 properties: %s", respXML)
	}
}
