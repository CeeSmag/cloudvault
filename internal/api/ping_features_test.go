package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/api"
	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/storage"
	"cloudvault/internal/tailscale"
)

// pingFeatures is what /api/ping must announce. Changing the list means
// changing this test and docs/client-api.md together.
var pingFeatures = []string{
	// older underscored names, kept for existing clients
	"resumable_uploads", "video_streaming", "trash_management", "extended_thumbnails",
	"directory_etags", "sha256_checksums",
	// documented dashed names
	"token-expired-code", "token-expiry", "not-found-codes", "resume-if-match",
	"upload-session-idle-expiry", "upload-session-persistent", "cut-no-overwrite",
	"dir-etag", "list-paging",
	// file integrity
	"upload-length", "upload-checksum", "download-digest", "checksum-endpoint",
	"durable-writes", "resume-multipart", "damage-detection",
	// a stalled upload request is cancelled by a newer one
	"upload-takeover",
	// writes stop at the owner's storage limit with 507 storage_full
	"storage-limit",
	// GET /api/fs/changes: what changed after a sequence number, long-pollable
	"changes-feed",
	// Idempotency-Key on create, rename, copy, move, trash and delete
	"idempotency-key",
	// cut with overwrite and copy over a file move the old file to the trash first (replaced_trash_id)
	"safe-replace",
	// POST /api/fs/trash/restore answers restored_path and renamed; unknown ids are 404
	"trash-restore-info",
	// POST /api/fs/batch: up to 500 mkdir/rename/cut/copy/trash operations in order, with per-operation keys
	"batch-ops",
	// feed events carry origin: the Idempotency-Key of the request that caused them
	"event-origin",
	// GET /api/fs/properties has dir_seq; trash, cut and rename accept If-Dir-Seq
	"dir-seq",
	// the answers of those requests are kept 24 h and survive a restart
	"idempotency-persistent",
	// GET /api/fs/tree (paged recursive listing) and POST /api/fs/stat (many paths at once)
	"tree-listing", "batch-stat",
}

// conditionalFeatures are documented flags that are announced only while the
// setting behind them is on, so they are not in the default list.
var conditionalFeatures = []string{"os-junk-filter", "item-ids", "item-ids-durable", "ops-by-id", "feed-catchup"}

func pingResponse(t *testing.T, c *integrityClient) map[string]any {
	t.Helper()
	return decode(t, c.do(http.MethodGet, "/api/ping", nil, nil))
}

func TestPingFeatureListIsPinned(t *testing.T) {
	res := pingResponse(t, newIntegrityClient(t))
	var got []string
	for _, f := range res["features"].([]any) {
		got = append(got, f.(string))
	}
	want := slices.Clone(pingFeatures)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("ping features changed.\n got: %v\nwant: %v\nUpdate pingFeatures here and the table in docs/client-api.md together.", got, want)
	}
	if res["auth_required"] != true {
		t.Fatalf("auth_required = %v, want true", res["auth_required"])
	}
}

// The feature table in docs/client-api.md and the list the server announces
// must not drift apart again.
func TestPingFeaturesMatchTheDocs(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "client-api.md"))
	if err != nil {
		t.Fatal(err)
	}
	section := string(doc)
	if i := strings.Index(section, "#### Feature Flags Reference"); i >= 0 {
		section = section[i:]
	} else {
		t.Fatal("docs/client-api.md has no 'Feature Flags Reference' section")
	}
	if i := strings.Index(section, "\n---"); i >= 0 {
		section = section[:i]
	}
	row := regexp.MustCompile("(?m)^\\| `([a-z0-9_-]+)`\\s*\\|")
	var documented []string
	for _, m := range row.FindAllStringSubmatch(section, -1) {
		documented = append(documented, m[1])
	}
	if len(documented) == 0 {
		t.Fatal("found no flags in the docs table")
	}

	announced := map[string]bool{}
	for _, f := range pingFeatures {
		announced[f] = true
	}
	for _, f := range documented {
		if !announced[f] && !slices.Contains(conditionalFeatures, f) {
			t.Errorf("docs list flag %q but /api/ping does not announce it", f)
		}
	}
	for _, f := range append(slices.Clone(pingFeatures), conditionalFeatures...) {
		// the underscored names are older and not in the table
		if strings.Contains(f, "_") {
			continue
		}
		if !slices.Contains(documented, f) {
			t.Errorf("/api/ping announces %q but docs/client-api.md does not document it", f)
		}
	}
}

func TestNotFoundCarriesCodeOnEveryFileEndpoint(t *testing.T) {
	c := newIntegrityClient(t)
	json := map[string]string{"Content-Type": "application/json"}
	for _, tc := range []struct{ method, url, body string }{
		{"GET", "/api/fs/list?path=/nope", ""},
		{"GET", "/api/fs/properties?path=/nope", ""},
		{"GET", "/api/fs/content?path=/nope", ""},
		{"GET", "/api/fs/raw?path=/nope", ""},
		{"GET", "/files/nope.txt", ""},
		{"GET", "/api/fs/thumbnail?path=/nope.jpg", ""},
		{"GET", "/api/fs/video/info?path=/nope.mp4", ""},
		{"GET", "/api/fs/checksum?path=/nope", ""},
		{"POST", "/api/fs/cut", `{"src":"/nope","dest":"/"}`},
		{"POST", "/api/fs/rename", `{"src":"/nope","dest":"/x"}`},
		{"POST", "/api/fs/copy", `{"src":"/nope","dest":"/x"}`},
		{"POST", "/api/fs/trash", `{"path":"/nope"}`},
		{"POST", "/api/fs/touch", `{"path":"/nope","mtime_ms":1}`},
	} {
		var body *strings.Reader
		var headers map[string]string
		if tc.body != "" {
			body, headers = strings.NewReader(tc.body), json
		} else {
			body = strings.NewReader("")
		}
		rec := c.do(tc.method, tc.url, body, headers)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s: HTTP %d, want 404", tc.method, tc.url, rec.Code)
			continue
		}
		if code := decode(t, rec)["code"]; code != "not_found" {
			t.Errorf("%s %s: code %v, want not_found", tc.method, tc.url, code)
		}
	}
}

// serverWithAuth is setupTestServer, keeping hold of the auth manager so a test
// can mint tokens.
func serverWithAuth(t *testing.T) (http.Handler, *auth.Manager, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := storage.New(storage.Options{RootDir: filepath.Join(dir, "vault"), TrashDir: filepath.Join(dir, "trash")})
	if err != nil {
		t.Fatal(err)
	}
	mgr := auth.NewManager()
	cfg := config.DefaultConfig()
	cfg.MasterPassword = "correct-master-password"
	srv, err := api.NewServer(api.ServerOptions{
		Storage: store, AuthManager: mgr, Config: cfg,
		Tailscale: tailscale.NewManager(tailscale.ManagerOptions{StateDir: filepath.Join(dir, "tsnet")}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return srv.Routes(), mgr, cfg.MasterPassword
}

func TestExpiredSessionTokenAnswersTokenExpired(t *testing.T) {
	handler, mgr, pass := serverWithAuth(t)
	expired, _ := mgr.CreateSessionToken(-time.Hour, pass)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	req.Header.Set("Authorization", "Bearer "+expired)
	handler.ServeHTTP(rec, req)
	expectCode(t, rec, http.StatusUnauthorized, "token_expired")

	// A token that was never valid is a different answer.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/session", nil)
	req.Header.Set("Authorization", "Bearer not-a-token")
	handler.ServeHTTP(rec, req)
	expectCode(t, rec, http.StatusUnauthorized, "bad_password")
}

func TestLoginAndSessionReportExpiry(t *testing.T) {
	handler, _, pass := serverWithAuth(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"`+pass+`"}`))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, req)
	login := decode(t, rec)
	exp, ok := login["expires_at"].(float64)
	if !ok || exp < float64(time.Now().Add(time.Hour).UnixMilli()) {
		t.Fatalf("login expires_at = %v, want a future Unix millisecond time", login["expires_at"])
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/session", nil)
	req.Header.Set("Authorization", "Bearer "+login["token"].(string))
	handler.ServeHTTP(rec, req)
	if got := decode(t, rec)["expires_at"]; got != exp {
		t.Fatalf("session expires_at = %v, want %v", got, exp)
	}
}

func TestCutRefusesToOverwriteUnlessAsked(t *testing.T) {
	c := newIntegrityClient(t)
	_ = os.WriteFile(filepath.Join(c.root, "a.txt"), []byte("aaa"), 0644)
	_ = os.WriteFile(filepath.Join(c.root, "b.txt"), []byte("bbb"), 0644)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	rec := c.do(http.MethodPost, "/api/fs/cut", strings.NewReader(`{"src":"/a.txt","dest":"/b.txt"}`), jsonHdr)
	expectCode(t, rec, http.StatusConflict, "destination_exists")
	c.mustContain("b.txt", []byte("bbb"))
	c.mustContain("a.txt", []byte("aaa"))

	rec = c.do(http.MethodPost, "/api/fs/cut", strings.NewReader(`{"src":"/a.txt","dest":"/b.txt","overwrite":true}`), jsonHdr)
	expectCode(t, rec, http.StatusOK, "")
	c.mustContain("b.txt", []byte("aaa"))
	c.mustNotExist("a.txt")
}

func TestListingETagAndPaging(t *testing.T) {
	c := newIntegrityClient(t)
	if err := os.MkdirAll(filepath.Join(c.root, "dir", "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	names := []string{"a.txt", "b.txt", "c.txt", "d.txt", "e.txt"}
	for _, n := range names {
		_ = os.WriteFile(filepath.Join(c.root, "dir", n), []byte("x"), 0644)
	}

	rec := c.do(http.MethodGet, "/api/fs/list?path=/dir", nil, nil)
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("listing carries no ETag")
	}
	if !strings.Contains(rec.Body.String(), `"dir_etag"`) {
		t.Fatalf("a child directory carries no dir_etag: %s", rec.Body.String())
	}
	rec = c.do(http.MethodGet, "/api/fs/list?path=/dir", nil, map[string]string{"If-None-Match": etag})
	if rec.Code != http.StatusNotModified {
		t.Fatalf("matching If-None-Match: HTTP %d, want 304", rec.Code)
	}
	_ = os.WriteFile(filepath.Join(c.root, "dir", "f.txt"), []byte("x"), 0644)
	rec = c.do(http.MethodGet, "/api/fs/list?path=/dir", nil, map[string]string{"If-None-Match": etag})
	if rec.Code != http.StatusOK {
		t.Fatalf("after a change: HTTP %d, want 200", rec.Code)
	}

	// Walk the listing two entries at a time: every entry exactly once.
	var seen []string
	cursor := ""
	for page := 0; page < 10; page++ {
		url := "/api/fs/list?path=/dir&limit=2"
		if cursor != "" {
			url += "&cursor=" + cursor
		}
		rec = c.do(http.MethodGet, url, nil, nil)
		var items []map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &items); err != nil {
			t.Fatal(err)
		}
		if len(items) > 2 {
			t.Fatalf("page of %d entries with limit=2", len(items))
		}
		for _, it := range items {
			seen = append(seen, it["name"].(string))
		}
		cursor = rec.Header().Get("X-Next-Cursor")
		if cursor == "" {
			break
		}
	}
	want := []string{"a.txt", "b.txt", "c.txt", "d.txt", "e.txt", "f.txt", "sub"}
	slices.Sort(seen)
	if !slices.Equal(seen, want) {
		t.Fatalf("paged listing = %v, want %v", seen, want)
	}
}

func TestResumeChecksIfMatchBeforeAcceptingData(t *testing.T) {
	c := newIntegrityClient(t)
	if err := os.MkdirAll(filepath.Join(c.root, "big"), 0755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(c.root, "big", "blob.bin")
	_ = os.WriteFile(target, []byte("old"), 0644)
	etag := decode(t, c.do(http.MethodGet, "/api/fs/properties?path=/big/blob.bin", nil, nil))["etag"].(string)

	id := "ifmatch-1"
	rec := c.upload([][2]string{{"path", "/big"}}, "blob.bin", []byte("0123"), map[string]string{
		"Upload-ID": id, "Upload-Length": "10", "If-Match": etag,
	})
	expectCode(t, rec, http.StatusAccepted, "")

	// Someone changes the target meanwhile.
	_ = os.WriteFile(target, []byte("changed behind the upload's back"), 0644)

	expectCode(t, c.chunk(id, 4, []byte("456789"), nil), http.StatusPreconditionFailed, "etag_mismatch")
	c.mustContain("big/blob.bin", []byte("changed behind the upload's back"))
	c.spoolEmpty()
	expectCode(t, c.do(http.MethodGet, "/api/fs/upload/status?upload_id="+id, nil, nil), http.StatusNotFound, "upload_not_found")
}

func TestResumeWithMatchingIfMatchCompletes(t *testing.T) {
	c := newIntegrityClient(t)
	_ = os.MkdirAll(filepath.Join(c.root, "big"), 0755)
	_ = os.WriteFile(filepath.Join(c.root, "big", "blob.bin"), []byte("old"), 0644)
	etag := decode(t, c.do(http.MethodGet, "/api/fs/properties?path=/big/blob.bin", nil, nil))["etag"].(string)

	id := "ifmatch-2"
	expectCode(t, c.upload([][2]string{{"path", "/big"}}, "blob.bin", []byte("0123"), map[string]string{
		"Upload-ID": id, "Upload-Length": "10", "If-Match": etag,
	}), http.StatusAccepted, "")
	expectCode(t, c.chunk(id, 4, []byte("456789"), nil), http.StatusOK, "")
	c.mustContain("big/blob.bin", []byte("0123456789"))
}

// Answers the VaultDrive session asked for: repeating the same declaration is
// fine, a different one is not.
func TestRepeatingTheSameDeclarationIsAccepted(t *testing.T) {
	c := newIntegrityClient(t)
	full := []byte("0123456789abcdef")
	id := "repeat-1"
	declared := map[string]string{"Upload-ID": id, "Upload-Length": "16", "X-Checksum-Sha256": sha(full)}

	expectCode(t, c.upload([][2]string{{"path", "/big"}}, "blob.bin", full[:6], declared), http.StatusAccepted, "")
	expectCode(t, c.chunk(id, 6, full[6:10], map[string]string{"Upload-Length": "16"}), http.StatusAccepted, "")
	expectCode(t, c.chunk(id, 10, full[10:], map[string]string{"Upload-Length": "16", "X-Checksum-Sha256": sha(full)}), http.StatusOK, "")
	c.mustContain("big/blob.bin", full)
}

// Both ways to cancel stay supported, and the status keeps both field names.
func TestAbortAndStatusShapes(t *testing.T) {
	c := newIntegrityClient(t)
	for i, abort := range []func(id string) *httptest.ResponseRecorder{
		func(id string) *httptest.ResponseRecorder {
			return c.do(http.MethodDelete, "/api/fs/upload?upload_id="+id, nil, nil)
		},
		func(id string) *httptest.ResponseRecorder {
			return c.do(http.MethodPost, "/api/fs/upload/abort?upload_id="+id, nil, nil)
		},
	} {
		id := "abort-" + string(rune('a'+i))
		expectCode(t, c.upload([][2]string{{"path", "/big"}}, "blob.bin", []byte("0123"), map[string]string{
			"Upload-ID": id, "Upload-Length": "10",
		}), http.StatusAccepted, "")

		status := decode(t, c.do(http.MethodGet, "/api/fs/upload/status?upload_id="+id, nil, nil))
		if status["offset"] != float64(4) || status["received_bytes"] != float64(4) {
			t.Fatalf("status = %v, want offset and received_bytes 4", status)
		}
		head := c.do(http.MethodHead, "/api/fs/upload?upload_id="+id, nil, nil)
		if head.Header().Get("Upload-Offset") != "4" {
			t.Fatalf("HEAD Upload-Offset = %q, want 4", head.Header().Get("Upload-Offset"))
		}

		rec := abort(id)
		expectCode(t, rec, http.StatusOK, "")
		if decode(t, rec)["aborted"] != true {
			t.Fatalf("abort answer: %s", rec.Body.String())
		}
		expectCode(t, c.do(http.MethodGet, "/api/fs/upload/status?upload_id="+id, nil, nil), http.StatusNotFound, "upload_not_found")
	}
	c.spoolEmpty()
}
