package api_test

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"cloudvault/internal/storage"
)

const kib = 1024

// limitedClient talks to a server whose storage limit is 1 MB, on a disk
// with plenty of room (faked) and no reserve.
func limitedClient(t *testing.T) (*integrityClient, *storage.Storage) {
	t.Helper()
	fakeFreeSpace(t, 1<<40, nil)
	_, store, handler, pass, root := setupTestServerWith(t, storage.Options{StorageLimitMB: 1})
	store.RefreshUsage()
	return &integrityClient{t: t, handler: handler, token: loginAndGetToken(t, handler, pass), root: root}, store
}

func fakeFreeSpace(t *testing.T, free uint64, err error) {
	t.Helper()
	orig := storage.DiskUsage
	storage.DiskUsage = func(string) (uint64, uint64, error) { return 1 << 40, free, err }
	t.Cleanup(func() { storage.DiskUsage = orig })
}

func expectNoRoom(t *testing.T, rec interface {
	Result() *http.Response
}, code string) {
	t.Helper()
	res := rec.Result()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusInsufficientStorage || !strings.Contains(string(body), `"code":"`+code+`"`) {
		t.Fatalf("got %d %s, want 507 %s", res.StatusCode, body, code)
	}
}

func TestUploadPastTheStorageLimitIsRefused(t *testing.T) {
	c, store := limitedClient(t)
	expectCode(t, c.upload(nil, "a.bin", make([]byte, 600*kib), nil), http.StatusOK, "")

	// Declared: refused before a byte is read, with the limit named.
	rec := c.upload(nil, "b.bin", make([]byte, 600*kib), map[string]string{"Upload-Length": strconv.Itoa(600 * kib)})
	expectNoRoom(t, rec, "storage_full")
	if !strings.Contains(rec.Body.String(), "storage limit of 1 MB") {
		t.Errorf("the answer does not name the limit: %s", rec.Body)
	}

	// Not declared (no length at all): stopped as soon as it no longer fits,
	// and nothing is left behind.
	body, ctype := multipartUpload(t, nil, "c.bin", make([]byte, 600*kib))
	req := c.do(http.MethodPost, "/api/fs/upload", io.MultiReader(body), map[string]string{"Content-Type": ctype})
	expectNoRoom(t, req, "storage_full")
	if _, err := os.Stat(filepath.Join(c.root, "c.bin")); !os.IsNotExist(err) {
		t.Fatal("a refused upload was stored")
	}
	if used, _ := store.UsedBytes(); used != 600*kib {
		t.Fatalf("used = %d after the refused upload, want 600 KiB (its spool is gone)", used)
	}

	// What fits still goes in: there is no size limit of its own.
	expectCode(t, c.upload(nil, "d.bin", make([]byte, 400*kib), nil), http.StatusOK, "")
}

func TestResumableUploadPastTheLimitIsRefusedUpFront(t *testing.T) {
	c, _ := limitedClient(t)
	expectCode(t, c.upload(nil, "a.bin", make([]byte, 600*kib), nil), http.StatusOK, "")
	rec := c.upload(nil, "big.bin", make([]byte, 100*kib), map[string]string{
		"Upload-ID":     "limit-session-1",
		"Upload-Length": strconv.Itoa(900 * kib),
	})
	expectNoRoom(t, rec, "storage_full")
}

func TestCopyAndSavePastTheLimitAreRefused(t *testing.T) {
	c, _ := limitedClient(t)
	expectCode(t, c.upload(nil, "a.bin", make([]byte, 600*kib), nil), http.StatusOK, "")

	expectNoRoom(t, c.do(http.MethodPost, "/api/fs/copy", strings.NewReader(`{"src":"/a.bin","dest":"/b.bin"}`),
		map[string]string{"Content-Type": "application/json"}), "storage_full")

	big := `{"path":"/a.txt","content":"` + strings.Repeat("x", 500*kib) + `"}`
	expectNoRoom(t, c.do(http.MethodPost, "/api/fs/content", strings.NewReader(big),
		map[string]string{"Content-Type": "application/json"}), "storage_full")
	expectNoRoom(t, c.do(http.MethodPost, "/api/fs/new", strings.NewReader(`{"path":"/","name":"n.txt","content":"`+strings.Repeat("y", 500*kib)+`"}`),
		map[string]string{"Content-Type": "application/json"}), "storage_full")

	// Deleting and emptying the trash makes room again.
	expectCode(t, c.do(http.MethodPost, "/api/fs/trash", strings.NewReader(`{"path":"/a.bin"}`),
		map[string]string{"Content-Type": "application/json"}), http.StatusOK, "")
	expectCode(t, c.do(http.MethodDelete, "/api/fs/trash?all=true", nil, nil), http.StatusOK, "")
}

func TestFullDiskAnswersInsufficientStorage(t *testing.T) {
	fakeFreeSpace(t, 1<<40, nil)
	_, store, handler, pass, root := setupTestServerWith(t, storage.Options{DiskReserveMB: 500})
	store.RefreshUsage()
	c := &integrityClient{t: t, handler: handler, token: loginAndGetToken(t, handler, pass), root: root}

	fakeFreeSpace(t, 500<<20, nil) // down to the reserve
	expectNoRoom(t, c.upload(nil, "a.bin", []byte("hello"), nil), "insufficient_storage")

	fakeFreeSpace(t, 0, errors.New("statfs: no such device"))
	rec := c.upload(nil, "a.bin", []byte("hello"), nil)
	expectNoRoom(t, rec, "insufficient_storage")
	if strings.Contains(rec.Body.String(), "statfs") || strings.Contains(rec.Body.String(), root) {
		t.Fatalf("the answer reveals host details: %s", rec.Body)
	}
}

func TestStatsDescribeTheStorageLimit(t *testing.T) {
	c, store := limitedClient(t)
	expectCode(t, c.upload(nil, "a.bin", make([]byte, 256*kib), nil), http.StatusOK, "")
	store.RefreshUsage()
	stats := decode(t, c.do(http.MethodGet, "/api/fs/stats", nil, nil))
	want := map[string]any{
		"storage_mode":           "limit",
		"storage_limit_bytes":    float64(1 << 20),
		"storage_used_bytes":     float64(256 * kib),
		"upload_available_bytes": float64(768 * kib),
	}
	for k, v := range want {
		if stats[k] != v {
			t.Errorf("%s = %v, want %v", k, stats[k], v)
		}
	}
}

// A big file is accepted while it fits: no size of its own is refused.
func TestNoPerFileSizeLimit(t *testing.T) {
	fakeFreeSpace(t, 1<<40, nil)
	_, store, handler, pass, root := setupTestServerWith(t, storage.Options{})
	store.RefreshUsage()
	c := &integrityClient{t: t, handler: handler, token: loginAndGetToken(t, handler, pass), root: root}
	data := bytes.Repeat([]byte{7}, 8<<20)
	expectCode(t, c.upload(nil, "big.bin", data, map[string]string{"Upload-Length": strconv.Itoa(len(data))}), http.StatusOK, "")
}

// On a disk down to its reserve no video is prepared (507), and a picture's
// thumbnail is still shown but not written to the cache.
func TestCacheRespectsTheReserve(t *testing.T) {
	fakeFreeSpace(t, 1<<40, nil)
	_, store, handler, pass, root := setupTestServerWith(t, storage.Options{DiskReserveMB: 500})
	store.RefreshUsage()
	c := &integrityClient{t: t, handler: handler, token: loginAndGetToken(t, handler, pass), root: root}
	if err := os.WriteFile(filepath.Join(root, "movie.mkv"), []byte("not really a video"), 0644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pic.png"), buf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}

	fakeFreeSpace(t, 500<<20, nil) // down to the reserve
	expectNoRoom(t, c.do(http.MethodGet, "/api/fs/video/hls/segment?path=/movie.mkv&seg=0", nil, nil), "insufficient_storage")

	rec := c.do(http.MethodGet, "/api/fs/thumbnail?path=/pic.png", nil, nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("thumbnail without room: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	entries, _ := os.ReadDir(filepath.Join(root, ".cache", "thumbnails"))
	if len(entries) != 0 {
		t.Fatalf("a thumbnail was cached on a full disk: %v", entries)
	}
}
