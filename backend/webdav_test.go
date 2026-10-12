package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// setupDAV points the server at a temp storage + config and returns a test
// server for the full handler chain and the master password it accepts.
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
	if err := saveConfig(cfg); err != nil {
		t.Fatal(err)
	}

	// WebDAV takes the master password; there is no drive-only credential.
	const plain = "dav-master-password"
	oldMaster := masterPassword
	masterPassword = plain
	t.Cleanup(func() { masterPassword = oldMaster })
	clearFailedLogins() // a previous test's wrong passwords must not throttle this one
	t.Cleanup(clearFailedLogins)
	clearVaultSizeCache() // and a previous test's vault must not be measured for this one
	t.Cleanup(clearVaultSizeCache)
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

// clearVaultSizeCache forgets the measured vault size, so each test measures
// the storage folder it set up rather than the previous one's.
func clearVaultSizeCache() {
	vaultSizeMu.Lock()
	vaultSizeVal, vaultSizeAt = 0, time.Time{}
	vaultSizeMu.Unlock()
}

// clearFailedLogins empties the per-IP limiter shared with /api/login.
func clearFailedLogins() {
	failedLoginsMu.Lock()
	failedLogins = make(map[string][]time.Time)
	failedLoginsMu.Unlock()
}

func readBody(r *http.Response) string {
	b, _ := io.ReadAll(r.Body)
	return string(b)
}

func TestWebDAVAuth(t *testing.T) {
	srv, pass := setupDAV(t)
	propfind := map[string]string{"Depth": "1"}

	// An operating system only shows its password box when challenged.
	r := davDo(t, srv, "", "PROPFIND", "/dav/", "", propfind)
	if r.StatusCode != 401 || !strings.Contains(r.Header.Get("WWW-Authenticate"), `realm="CloudVault"`) {
		t.Fatalf("no credentials: %d %q", r.StatusCode, r.Header.Get("WWW-Authenticate"))
	}
	if !strings.Contains(readBody(r), "no_password") {
		t.Errorf("no credentials should say why: %s", readBody(r))
	}

	if r := davDo(t, srv, "wrong-password", "PROPFIND", "/dav/", "", propfind); r.StatusCode != 401 {
		t.Fatalf("wrong password: %d", r.StatusCode)
	}

	// The master password, as HTTP Basic with any user name: what Windows
	// "Map network drive", Finder and rclone's user/pass all send.
	if r := davDo(t, srv, pass, "PROPFIND", "/dav/", "", propfind); r.StatusCode != 207 {
		t.Fatalf("master password over Basic: %d", r.StatusCode)
	}

	// It is the master password exactly: unlike the app passwords this
	// replaced, case and punctuation are not normalised away.
	loose := strings.ToUpper(strings.ReplaceAll(pass, "-", ""))
	if r := davDo(t, srv, loose, "PROPFIND", "/dav/", "", propfind); r.StatusCode != 401 {
		t.Errorf("a near-miss password was accepted: %d", r.StatusCode)
	}
}

// TestWebDAVTokenAuth covers the clients that can send a token instead of
// filling in a password box.
func TestWebDAVTokenAuth(t *testing.T) {
	srv, pass := setupDAV(t)

	for _, tc := range []struct {
		name   string
		header map[string]string
		want   int
	}{
		{"bearer master password", map[string]string{"Authorization": "Bearer " + pass}, 207},
		{"bearer session token", map[string]string{"Authorization": "Bearer " + createSessionToken(time.Hour)}, 207},
		{"x-cloudvault-token", map[string]string{"X-CloudVault-Token": pass}, 207},
		{"bearer rubbish", map[string]string{"Authorization": "Bearer nonsense"}, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearFailedLogins()
			hdr := map[string]string{"Depth": "1"}
			for k, v := range tc.header {
				hdr[k] = v
			}
			if r := davDo(t, srv, "", "PROPFIND", "/dav/", "", hdr); r.StatusCode != tc.want {
				t.Fatalf("%s: got %d, want %d", tc.name, r.StatusCode, tc.want)
			}
		})
	}
}

// TestWebDAVThrottlesGuesses is the reason WebDAV may take the master
// password at all: guesses are capped the same way /api/login caps them.
func TestWebDAVThrottlesGuesses(t *testing.T) {
	srv, pass := setupDAV(t)
	propfind := map[string]string{"Depth": "1"}
	for i := 0; i < maxFailedLogins; i++ {
		if r := davDo(t, srv, "guess", "PROPFIND", "/dav/", "", propfind); r.StatusCode != 401 {
			t.Fatalf("guess %d: %d", i, r.StatusCode)
		}
	}
	r := davDo(t, srv, "guess", "PROPFIND", "/dav/", "", propfind)
	if r.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("after %d guesses: %d, want 429", maxFailedLogins, r.StatusCode)
	}
	if r.Header.Get("Retry-After") == "" {
		t.Error("429 must say how long to wait")
	}
	// Even the right password waits out the lockout.
	if r := davDo(t, srv, pass, "PROPFIND", "/dav/", "", propfind); r.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("locked out: %d, want 429", r.StatusCode)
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

// quotaPropfind is the request rclone's About() sends to find out how much
// room is left; without an answer it reports a petabyte and a drive mounted
// from this server shows a nonsense size.
const quotaPropfind = `<?xml version="1.0" ?>
<D:propfind xmlns:D="DAV:">
 <D:prop>
  <D:quota-available-bytes/>
  <D:quota-used-bytes/>
 </D:prop>
</D:propfind>`

func TestWebDAVQuota(t *testing.T) {
	srv, pass := setupDAV(t)

	// setupDAV's storage holds one file, "docs/a.txt".
	wantUsed, _, _ := vaultTotals()
	if wantUsed == 0 {
		t.Fatal("the test vault should not be empty")
	}
	_, wantAvailable := uploadLimit()

	r := davDo(t, srv, pass, "PROPFIND", "/dav/", quotaPropfind, map[string]string{"Depth": "0"})
	if r.StatusCode != http.StatusMultiStatus {
		t.Fatalf("quota PROPFIND: %d", r.StatusCode)
	}
	body := readBody(r)
	for _, want := range []string{
		fmt.Sprintf("<D:quota-used-bytes>%d</D:quota-used-bytes>", wantUsed),
		fmt.Sprintf("<D:quota-available-bytes>%d</D:quota-available-bytes>", wantAvailable),
		"<D:status>HTTP/1.1 200 OK</D:status>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s in:\n%s", want, body)
		}
	}
}

// TestWebDAVQuotaLeavesOtherPropfindsAlone guards the pass-through: answering
// the space question must not disturb the listings everything else depends on.
func TestWebDAVQuotaLeavesOtherPropfindsAlone(t *testing.T) {
	srv, pass := setupDAV(t)

	// The usual listing, sent with no body at all.
	r := davDo(t, srv, pass, "PROPFIND", "/dav/", "", map[string]string{"Depth": "1"})
	if r.StatusCode != http.StatusMultiStatus {
		t.Fatalf("plain PROPFIND: %d", r.StatusCode)
	}
	if body := readBody(r); !strings.Contains(body, "/dav/docs/") {
		t.Errorf("the listing lost its entries:\n%s", body)
	}

	// An ordinary property request still reaches the WebDAV library.
	ask := `<?xml version="1.0"?><D:propfind xmlns:D="DAV:"><D:prop><D:getcontentlength/></D:prop></D:propfind>`
	r = davDo(t, srv, pass, "PROPFIND", "/dav/docs/a.txt", ask, map[string]string{"Depth": "0"})
	if body := readBody(r); !strings.Contains(body, "<D:getcontentlength>5</D:getcontentlength>") {
		t.Errorf("ordinary properties stopped working:\n%s", body)
	}

	// Asking for space *and* something else is left to the library, which
	// reports both as "not found" the way it always did. What must not happen
	// is this code half-answering it.
	mixed := `<?xml version="1.0"?><D:propfind xmlns:D="DAV:"><D:prop><D:quota-used-bytes/><D:getcontentlength/></D:prop></D:propfind>`
	r = davDo(t, srv, pass, "PROPFIND", "/dav/", mixed, map[string]string{"Depth": "0"})
	body := readBody(r)
	if quotaWithValue.MatchString(body) {
		t.Errorf("a mixed request was answered here instead of by the library:\n%s", body)
	}
	if !strings.Contains(body, "404 Not Found") {
		t.Errorf("the library should have reported the properties as missing:\n%s", body)
	}
}

// TestVaultSizeIsCached keeps the drive from walking the whole vault every
// time a folder is opened.
// quotaWithValue matches a space property that was actually answered, as
// opposed to the empty element the library emits for one it does not know.
var quotaWithValue = regexp.MustCompile(`<D:quota-(used|available)-bytes>[0-9]`)

func TestVaultSizeIsCached(t *testing.T) {
	setupDAV(t)
	first := cachedVaultSize()

	// A new file is not seen until the answer goes stale.
	if err := os.WriteFile(filepath.Join(rootDir, "later.bin"), make([]byte, 4096), 0644); err != nil {
		t.Fatal(err)
	}
	if again := cachedVaultSize(); again != first {
		t.Errorf("the vault was measured again straight away: %d then %d", first, again)
	}
	clearVaultSizeCache()
	if fresh := cachedVaultSize(); fresh != first+4096 {
		t.Errorf("after the answer went stale: %d, want %d", fresh, first+4096)
	}
}
