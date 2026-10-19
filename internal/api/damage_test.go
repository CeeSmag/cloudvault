package api_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The scenario the VaultDrive client reported: upload with a declared SHA-256,
// flip one byte on disk and put the modification time back, then ask the server.
func TestSilentDamageIsReportedAndNotHidden(t *testing.T) {
	c := newIntegrityClient(t)
	data := []byte("a file the client will verify later")
	good := sha(data)
	expectCode(t, c.upload([][2]string{{"path", "/docs"}}, "d.txt", data, map[string]string{"X-Checksum-Sha256": good}), http.StatusOK, "")

	stored := filepath.Join(c.root, "docs", "d.txt")
	if res := decode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/docs/d.txt", nil, nil)); res["cached"] != true {
		t.Skip("filesystem keeps no extended attributes, so no checksum is recorded")
	}
	info, _ := os.Stat(stored)
	damaged := append([]byte{data[0] ^ 0xff}, data[1:]...)
	if err := os.WriteFile(stored, damaged, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(stored, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	bad := sha(damaged)

	// Nothing has looked yet: the record still answers.
	res := decode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/docs/d.txt", nil, nil))
	if res["sha256"] != good || res["cached"] != true || res["damaged"] != false {
		t.Fatalf("before the refresh: %v", res)
	}

	// The refresh finds it: sha256 is what is on disk, previous_sha256 what was recorded.
	res = decode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/docs/d.txt&refresh=1", nil, nil))
	if res["sha256"] != bad || res["previous_sha256"] != good || res["changed"] != true ||
		res["damaged"] != true || res["cached"] != false || res["damaged_sha256"] != bad {
		t.Fatalf("refresh answer: %v", res)
	}
	if _, ok := res["damaged_at"].(float64); !ok {
		t.Fatalf("no damaged_at: %v", res)
	}

	// Later calls without refresh still vouch for the good bytes, and say it is damaged.
	res = decode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/docs/d.txt", nil, nil))
	if res["sha256"] != good || res["cached"] != true || res["damaged"] != true || res["damaged_sha256"] != bad {
		t.Fatalf("plain call after the damage was found: %v", res)
	}

	// Downloads keep carrying the GOOD digest, so a client's check fails, and flag the file.
	for _, tc := range []struct{ name, url string }{{"files", "/files/docs/d.txt"}, {"raw", "/api/fs/raw?path=/docs/d.txt"}} {
		rec := c.do(http.MethodGet, tc.url, nil, map[string]string{"Range": "bytes=1-4"})
		if rec.Code != http.StatusPartialContent {
			t.Fatalf("%s: HTTP %d", tc.name, rec.Code)
		}
		if got := rec.Header().Get("X-Checksum-Sha256"); got != good {
			t.Errorf("%s: X-Checksum-Sha256 = %q, want the good hash %q", tc.name, got, good)
		}
		if rec.Header().Get("X-CloudVault-Damaged") != "1" {
			t.Errorf("%s: no X-CloudVault-Damaged header on a damaged file", tc.name)
		}
	}

	// Properties report it too.
	if props := decode(t, c.do(http.MethodGet, "/api/fs/properties?path=/docs/d.txt", nil, nil)); props["damaged"] != true || props["sha256"] != good {
		t.Fatalf("properties: %v", props)
	}
	// A healthy file has no damaged field, and no header.
	healthy := []byte("healthy")
	expectCode(t, c.upload([][2]string{{"path", "/docs"}}, "ok.txt", healthy, map[string]string{"X-Checksum-Sha256": sha(healthy)}), http.StatusOK, "")
	if props := decode(t, c.do(http.MethodGet, "/api/fs/properties?path=/docs/ok.txt", nil, nil)); props["damaged"] != nil {
		t.Fatalf("healthy file reports damage: %v", props)
	}
	if c.do(http.MethodGet, "/files/docs/ok.txt", nil, nil).Header().Get("X-CloudVault-Damaged") != "" {
		t.Fatal("healthy file carries the damaged header")
	}

	// A new upload over the damaged file replaces it and the mark goes with the old inode.
	expectCode(t, c.upload([][2]string{{"path", "/docs"}, {"conflict", "overwrite"}}, "d.txt", data, map[string]string{"X-Checksum-Sha256": good}), http.StatusOK, "")
	res = decode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/docs/d.txt", nil, nil))
	if res["damaged"] != false || res["sha256"] != good {
		t.Fatalf("after replacing the file: %v", res)
	}
	if c.do(http.MethodGet, "/files/docs/d.txt", nil, nil).Header().Get("X-CloudVault-Damaged") != "" {
		t.Fatal("replaced file still flagged")
	}
}

func TestAcceptNeedsPostRefreshAndAnOptionalMatch(t *testing.T) {
	c := newIntegrityClient(t)
	data := []byte("keep the server copy")
	expectCode(t, c.upload([][2]string{{"path", "/"}}, "k.txt", data, map[string]string{"X-Checksum-Sha256": sha(data)}), http.StatusOK, "")
	stored := filepath.Join(c.root, "k.txt")
	if res := decode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/k.txt", nil, nil)); res["cached"] != true {
		t.Skip("filesystem keeps no extended attributes")
	}
	info, _ := os.Stat(stored)
	damaged := append([]byte{data[0] ^ 0xff}, data[1:]...)
	_ = os.WriteFile(stored, damaged, 0o644)
	_ = os.Chtimes(stored, info.ModTime(), info.ModTime())
	bad := sha(damaged)
	decode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/k.txt&refresh=1", nil, nil))

	// It must be a POST, with refresh, and cannot be done by a GET.
	expectCode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/k.txt&refresh=1&accept=1", nil, nil), http.StatusBadRequest, "accept_requires_post")
	expectCode(t, c.do(http.MethodPost, "/api/fs/checksum?path=/k.txt&accept=1", nil, nil), http.StatusBadRequest, "accept_requires_refresh")
	expectCode(t, c.do(http.MethodPost, "/api/fs/checksum?path=/k.txt&refresh=1", nil, nil), http.StatusBadRequest, "invalid_request")
	expectCode(t, c.do(http.MethodPost, "/api/fs/checksum?path=/k.txt&refresh=1&accept=1&sha256=zz", nil, nil), http.StatusBadRequest, "invalid_checksum")
	expectCode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/k.txt&sha256="+bad, nil, nil), http.StatusBadRequest, "invalid_request")
	// None of that changed anything.
	if res := decode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/k.txt", nil, nil)); res["sha256"] != sha(data) || res["damaged"] != true {
		t.Fatalf("a refused accept changed the record: %v", res)
	}

	// A hash the file does not have: 409 and nothing changes.
	expectCode(t, c.do(http.MethodPost, "/api/fs/checksum?path=/k.txt&refresh=1&accept=1&sha256="+sha([]byte("other")), nil, nil),
		http.StatusConflict, "accept_mismatch")

	rec := c.do(http.MethodPost, "/api/fs/checksum?path=/k.txt&refresh=1&accept=1&sha256="+strings.ToUpper(bad), nil, nil)
	expectCode(t, rec, http.StatusOK, "")
	res := decode(t, rec)
	if res["accepted"] != true || res["sha256"] != bad || res["previous_sha256"] != sha(data) || res["damaged"] != false {
		t.Fatalf("accept answer: %v", res)
	}
	// Now the server vouches for what it holds, and downloads agree with the bytes.
	res = decode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/k.txt", nil, nil))
	if res["sha256"] != bad || res["cached"] != true || res["damaged"] != false {
		t.Fatalf("after accept: %v", res)
	}
	dl := c.do(http.MethodGet, "/files/k.txt", nil, nil)
	if dl.Header().Get("X-Checksum-Sha256") != bad || dl.Header().Get("X-CloudVault-Damaged") != "" {
		t.Fatalf("download headers after accept: %v", dl.Header())
	}
	if res = decode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/k.txt&refresh=1", nil, nil)); res["changed"] != false || res["damaged"] != false {
		t.Fatalf("refresh after accept: %v", res)
	}
}

func TestTouchDoesNotHideDamage(t *testing.T) {
	c := newIntegrityClient(t)
	data := []byte("touched after damage")
	expectCode(t, c.upload([][2]string{{"path", "/"}}, "t.txt", data, map[string]string{"X-Checksum-Sha256": sha(data)}), http.StatusOK, "")
	stored := filepath.Join(c.root, "t.txt")
	if res := decode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/t.txt", nil, nil)); res["cached"] != true {
		t.Skip("filesystem keeps no extended attributes")
	}
	info, _ := os.Stat(stored)
	_ = os.WriteFile(stored, append([]byte{data[0] ^ 0xff}, data[1:]...), 0o644)
	_ = os.Chtimes(stored, info.ModTime(), info.ModTime())
	decode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/t.txt&refresh=1", nil, nil))

	rec := c.do(http.MethodPost, "/api/fs/touch", strings.NewReader(`{"path":"/t.txt","mtime_ms":1600000000000}`),
		map[string]string{"Content-Type": "application/json"})
	expectCode(t, rec, http.StatusOK, "")
	res := decode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/t.txt", nil, nil))
	if res["sha256"] != sha(data) || res["damaged"] != true || res["cached"] != true {
		t.Fatalf("a touch hid the damage: %v", res)
	}
}

func TestStatsAndDashboardEndpointCountDamagedFiles(t *testing.T) {
	c := newIntegrityClient(t)
	data := []byte("counted when damaged")
	expectCode(t, c.upload([][2]string{{"path", "/"}}, "n.txt", data, map[string]string{"X-Checksum-Sha256": sha(data)}), http.StatusOK, "")
	stored := filepath.Join(c.root, "n.txt")
	if res := decode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/n.txt", nil, nil)); res["cached"] != true {
		t.Skip("filesystem keeps no extended attributes")
	}
	if stats := decode(t, c.do(http.MethodGet, "/api/fs/stats", nil, nil)); stats["damaged_count"] != float64(0) {
		t.Fatalf("stats before any damage: %v", stats)
	}

	local := func() map[string]any {
		req := httptest.NewRequest(http.MethodGet, "/api/system/integrity", nil)
		req.RemoteAddr = "127.0.0.1:50000"
		req.Header.Set("Authorization", "Bearer "+c.token)
		rec := httptest.NewRecorder()
		c.handler.ServeHTTP(rec, req)
		expectCode(t, rec, http.StatusOK, "")
		return decode(t, rec)
	}
	if files, ok := local()["damaged_files"].([]any); !ok || len(files) != 0 {
		t.Fatalf("with nothing damaged damaged_files must be an empty list, got %v", local()["damaged_files"])
	}

	info, _ := os.Stat(stored)
	_ = os.WriteFile(stored, append([]byte{data[0] ^ 0xff}, data[1:]...), 0o644)
	_ = os.Chtimes(stored, info.ModTime(), info.ModTime())
	decode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/n.txt&refresh=1", nil, nil))

	stats := decode(t, c.do(http.MethodGet, "/api/fs/stats", nil, nil))
	if stats["damaged_count"] != float64(1) {
		t.Fatalf("stats after the damage was found: %v", stats)
	}
	for _, field := range []string{"integrity_scrub", "integrity_last_pass"} {
		if _, ok := stats[field]; !ok {
			t.Errorf("/api/fs/stats lost %q", field)
		}
	}

	// The dashboard's endpoint: local only, and it names the file by its vault path.
	remote := c.do(http.MethodGet, "/api/system/integrity", nil, nil)
	if remote.Code != http.StatusNotFound {
		t.Fatalf("a remote request reached /api/system/integrity: HTTP %d", remote.Code)
	}
	res := local()
	files, _ := res["damaged_files"].([]any)
	if res["damaged"] != float64(1) || len(files) != 1 || files[0] != "/n.txt" {
		t.Fatalf("integrity status: %v", res)
	}

	// Accepting clears it from the count.
	expectCode(t, c.do(http.MethodPost, "/api/fs/checksum?path=/n.txt&refresh=1&accept=1", nil, nil), http.StatusOK, "")
	if stats = decode(t, c.do(http.MethodGet, "/api/fs/stats", nil, nil)); stats["damaged_count"] != float64(0) {
		t.Fatalf("stats after accept: %v", stats)
	}
}
