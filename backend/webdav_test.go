package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// setupDAV points the server at a temp storage + config and returns a test
// server for the full handler chain and a valid app password.
func setupDAV(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	_ = os.MkdirAll(filepath.Join(home, ".config"), 0755)

	store := filepath.Join(home, "vault")
	oldRoot, oldTrash, oldMax, oldReserve := rootDir, trashDirPath, maxUploadMB, diskReserveMB
	rootDir, trashDirPath, maxUploadMB, diskReserveMB = store, filepath.Join(store, ".trash"), 5, 0
	t.Cleanup(func() {
		rootDir, trashDirPath, maxUploadMB, diskReserveMB = oldRoot, oldTrash, oldMax, oldReserve
	})
	_ = os.MkdirAll(filepath.Join(store, "docs"), 0755)
	_ = os.MkdirAll(trashDirPath, 0755)
	_ = os.MkdirAll(filepath.Join(store, ".cache"), 0755)
	_ = os.WriteFile(filepath.Join(store, "docs", "a.txt"), []byte("hello"), 0644)

	cfg := defaultConfig()
	cfg.StorageDir = store
	plain, _ := newAppPassword(cfg, "test laptop")
	if err := saveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "couldvault-config.json")); err != nil {
		t.Fatalf("config not written where expected: %v", err)
	}

	srv := httptest.NewServer(newHTTPHandler(newRouter()))
	t.Cleanup(srv.Close)
	return srv, plain
}

func davDo(t *testing.T, srv *httptest.Server, pass, method, path, body string, hdr map[string]string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if pass != "" {
		req.SetBasicAuth("anyone", pass)
	}
	for k, v := range hdr {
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

func TestWebDAVAuth(t *testing.T) {
	srv, pass := setupDAV(t)
	if r := davDo(t, srv, "", "PROPFIND", "/dav/", "", map[string]string{"Depth": "1"}); r.StatusCode != 401 || r.Header.Get("WWW-Authenticate") == "" {
		t.Fatalf("no credentials: %d %q", r.StatusCode, r.Header.Get("WWW-Authenticate"))
	}
	if r := davDo(t, srv, "wrong-password", "PROPFIND", "/dav/", "", map[string]string{"Depth": "1"}); r.StatusCode != 401 {
		t.Fatalf("wrong password: %d", r.StatusCode)
	}
	// Dashes and case in the app password do not matter.
	loose := strings.ToUpper(strings.ReplaceAll(pass, "-", ""))
	if r := davDo(t, srv, loose, "PROPFIND", "/dav/", "", map[string]string{"Depth": "1"}); r.StatusCode != 207 {
		t.Fatalf("valid password: %d", r.StatusCode)
	}
	// The master password is not accepted for WebDAV.
	if r := davDo(t, srv, loadConfig().MasterPassword, "PROPFIND", "/dav/", "", nil); r.StatusCode != 401 {
		t.Fatalf("master password should not work for WebDAV: %d", r.StatusCode)
	}
}

func TestWebDAVFiles(t *testing.T) {
	srv, pass := setupDAV(t)

	r := davDo(t, srv, pass, "PROPFIND", "/dav/", "", map[string]string{"Depth": "1"})
	listing := readBody(r)
	if r.StatusCode != 207 || !strings.Contains(listing, "/dav/docs/") {
		t.Fatalf("listing: %d %s", r.StatusCode, listing)
	}
	if strings.Contains(listing, ".trash") || strings.Contains(listing, ".cache") {
		t.Fatalf("trash/cache must be hidden: %s", listing)
	}
	if r := davDo(t, srv, pass, "PROPFIND", "/dav/.trash/", "", map[string]string{"Depth": "1"}); r.StatusCode != 404 {
		t.Fatalf("trash must not be reachable: %d", r.StatusCode)
	}

	// Upload keeps the client's modification time.
	mtime := time.Date(2020, 5, 6, 7, 8, 9, 0, time.UTC)
	r = davDo(t, srv, pass, "PUT", "/dav/docs/new.txt", "fresh", map[string]string{"X-OC-Mtime": "1588748889"})
	if r.StatusCode != 201 {
		t.Fatalf("put: %d %s", r.StatusCode, readBody(r))
	}
	st, err := os.Stat(filepath.Join(rootDir, "docs", "new.txt"))
	if err != nil || !st.ModTime().Equal(mtime) {
		t.Fatalf("mtime not applied: %v %v", st.ModTime(), err)
	}

	// Ranged read (used for video seeking through the drive).
	r = davDo(t, srv, pass, "GET", "/dav/docs/a.txt", "", map[string]string{"Range": "bytes=1-3"})
	if r.StatusCode != 206 || readBody(r) != "ell" {
		t.Fatalf("range read: %d", r.StatusCode)
	}

	// Rename / move.
	r = davDo(t, srv, pass, "MOVE", "/dav/docs/new.txt", "", map[string]string{"Destination": srv.URL + "/dav/docs/renamed.txt"})
	if r.StatusCode != 201 {
		t.Fatalf("move: %d", r.StatusCode)
	}

	// Delete goes to the CloudVault trash.
	r = davDo(t, srv, pass, "DELETE", "/dav/docs/renamed.txt", "", nil)
	if r.StatusCode != 204 {
		t.Fatalf("delete: %d", r.StatusCode)
	}
	items, _ := listTrashItems()
	if len(items) != 1 || items[0].OriginalPath != "/docs/renamed.txt" {
		t.Fatalf("deleted file should be in the trash: %+v", items)
	}

	// The storage root itself cannot be deleted.
	if r := davDo(t, srv, pass, "DELETE", "/dav/", "", nil); r.StatusCode < 400 {
		t.Fatalf("deleting the root must fail: %d", r.StatusCode)
	}

	// Uploads over the size limit are refused.
	big := strings.Repeat("x", 6*1024*1024)
	if r := davDo(t, srv, pass, "PUT", "/dav/big.bin", big, nil); r.StatusCode != 413 {
		t.Fatalf("oversized upload: %d", r.StatusCode)
	}
}

func TestWebDAVSandbox(t *testing.T) {
	srv, pass := setupDAV(t)
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0644)
	if err := os.Symlink(outside, filepath.Join(rootDir, "escape")); err != nil {
		t.Skip("symlinks unsupported")
	}
	if r := davDo(t, srv, pass, "GET", "/dav/escape/secret.txt", "", nil); r.StatusCode == 200 {
		t.Fatal("symlink escape must be blocked")
	}
	if r := davDo(t, srv, pass, "PUT", "/dav/escape/new.txt", "x", nil); r.StatusCode < 400 {
		t.Fatalf("write through symlink must be blocked: %d", r.StatusCode)
	}
	if r := davDo(t, srv, pass, "GET", "/dav/%2e%2e/%2e%2e/etc/passwd", "", nil); r.StatusCode == 200 {
		t.Fatal("path traversal must be blocked")
	}
}

func TestWebDAVFreeSpaceLimits(t *testing.T) {
	srv, pass := setupDAV(t)
	maxUploadMB = 0 // unlimited: only the free space bounds a PUT
	diskReserveMB = 10 * 1024

	// Everything that is left is reserved for the system.
	fakeDiskSpace(t, 1<<40, 5<<30)
	body := strings.Repeat("x", 1024)
	if r := davDo(t, srv, pass, "PUT", "/dav/reserved.bin", body, nil); r.StatusCode != http.StatusInsufficientStorage {
		t.Fatalf("PUT inside the reserve: %d, want 507", r.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(rootDir, "reserved.bin")); !os.IsNotExist(err) {
		t.Fatalf("refused PUT left a file behind: %v", err)
	}

	// With room above the reserve the same PUT goes through.
	fakeDiskSpace(t, 1<<40, 500<<30)
	if r := davDo(t, srv, pass, "PUT", "/dav/fits.bin", body, nil); r.StatusCode >= 400 {
		t.Fatalf("PUT with free space: %d", r.StatusCode)
	}
	if data, err := os.ReadFile(filepath.Join(rootDir, "fits.bin")); err != nil || len(data) != len(body) {
		t.Fatalf("stored %d bytes, err %v", len(data), err)
	}
}
