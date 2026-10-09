package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// uploadRequestField builds an upload whose file part uses the given form field
// name, so a client that sends something other than "files" can be checked.
func uploadRequestField(t *testing.T, field, name, content string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("path", "/"); err != nil {
		t.Fatal(err)
	}
	part, err := mw.CreateFormFile(field, name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/fs/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.RemoteAddr = "192.0.2.50:40000"
	return req
}

// uploadOnce runs one upload and returns the recorder plus the ETag the
// response reported for the stored file.
func uploadOnce(t *testing.T, name, content, ifMatch string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	req := uploadRequest(t, name, content)
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	rec := httptest.NewRecorder()
	handleUpload(rec, req)
	var resp struct {
		ETag string `json:"etag"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	return rec, resp.ETag
}

func TestUploadRejectsUnknownFilePart(t *testing.T) {
	newUploadTestRoot(t)

	rec := httptest.NewRecorder()
	handleUpload(rec, uploadRequestField(t, "files[]", "note.txt", "hello"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(rootDir, "note.txt")); !os.IsNotExist(err) {
		t.Fatalf("the file was stored anyway: %v", err)
	}
}

func TestUploadHonorsIfMatchAndReportsETag(t *testing.T) {
	newUploadTestRoot(t)

	rec, tag := uploadOnce(t, "note.txt", "hello", "")
	if rec.Code != http.StatusOK || tag == "" {
		t.Fatalf("first upload: status %d, etag %q, body %s", rec.Code, tag, rec.Body.String())
	}
	if got := rec.Header().Get("ETag"); got != tag {
		t.Errorf("ETag header = %q, want %q", got, tag)
	}

	// The tag the client holds still matches, so the overwrite goes through and
	// answers the new tag.
	rec, newTag := uploadOnce(t, "note.txt", "hello again", tag)
	if rec.Code != http.StatusOK {
		t.Fatalf("matching If-Match: status %d, body %s", rec.Code, rec.Body.String())
	}
	if newTag == "" || newTag == tag {
		t.Errorf("new etag = %q, old tag %q", newTag, tag)
	}

	// The stale tag is refused and the stored file is left alone.
	rec, _ = uploadOnce(t, "note.txt", "clobbered", tag)
	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale If-Match: status %d, body %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "etag_mismatch") {
		t.Errorf("412 body = %s, want the etag_mismatch code", rec.Body.String())
	}
	data, err := os.ReadFile(filepath.Join(rootDir, "note.txt"))
	if err != nil || string(data) != "hello again" {
		t.Fatalf("stored file = %q, err %v", data, err)
	}
}

func TestCutHonorsIfMatch(t *testing.T) {
	newUploadTestRoot(t)

	full := filepath.Join(rootDir, "note.txt")
	if err := os.WriteFile(full, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(full)
	if err != nil {
		t.Fatal(err)
	}
	tag := fileETag(info)

	cut := func(body, ifMatch string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/fs/cut", strings.NewReader(body))
		if ifMatch != "" {
			req.Header.Set("If-Match", ifMatch)
		}
		rec := httptest.NewRecorder()
		handleCut(rec, req)
		return rec
	}

	if rec := cut(`{"src":"/note.txt","dest":"/moved.txt"}`, `"0-0"`); rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale If-Match: status %d, body %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(full); err != nil {
		t.Fatalf("the source was moved despite 412: %v", err)
	}

	rec := cut(`{"src":"/note.txt","dest":"/moved.txt"}`, tag)
	if rec.Code != http.StatusOK {
		t.Fatalf("matching If-Match: status %d, body %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("ETag") != tag {
		t.Errorf("ETag header = %q, want the unchanged %q", rec.Header().Get("ETag"), tag)
	}
	if _, err := os.Stat(filepath.Join(rootDir, "moved.txt")); err != nil {
		t.Fatalf("the file was not moved: %v", err)
	}
}

func TestTrashIfMatchAndPermanentDelete(t *testing.T) {
	newUploadTestRoot(t)
	if err := os.MkdirAll(trashDirPath, 0o755); err != nil {
		t.Fatal(err)
	}

	write := func(name, content string) string {
		t.Helper()
		full := filepath.Join(rootDir, name)
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(full)
		if err != nil {
			t.Fatal(err)
		}
		return fileETag(info)
	}

	trash := func(body, ifMatch string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/fs/trash", strings.NewReader(body))
		if ifMatch != "" {
			req.Header.Set("If-Match", ifMatch)
		}
		rec := httptest.NewRecorder()
		handleTrashAPI(rec, req)
		return rec
	}

	tag := write("a.txt", "one")
	if rec := trash(`{"path":"/a.txt"}`, `"0-0"`); rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale If-Match: status %d, body %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(rootDir, "a.txt")); err != nil {
		t.Fatalf("the item was trashed despite 412: %v", err)
	}
	if rec := trash(`{"path":"/a.txt"}`, tag); rec.Code != http.StatusOK {
		t.Fatalf("matching If-Match: status %d, body %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(rootDir, "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("the item is still in place: %v", err)
	}
	items, err := listTrashItems()
	if err != nil || len(items) != 1 {
		t.Fatalf("trash items = %d, err %v", len(items), err)
	}

	// permanent: true frees the space right away, so nothing lands in .trash.
	write("b.txt", "two")
	if rec := trash(`{"path":"/b.txt","permanent":true}`, ""); rec.Code != http.StatusOK {
		t.Fatalf("permanent delete: status %d, body %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(rootDir, "b.txt")); !os.IsNotExist(err) {
		t.Fatalf("the item survived the permanent delete: %v", err)
	}
	if items, _ := listTrashItems(); len(items) != 1 {
		t.Fatalf("trash items = %d, want the one from before", len(items))
	}
}

func TestStatsReportsTrashBytesAndSkipsUploadTemps(t *testing.T) {
	newUploadTestRoot(t)
	if err := os.MkdirAll(trashDirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeDiskSpace(t, 1<<40, 1<<30)

	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(rootDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 5 visible bytes, 10 bytes in a leftover upload temp that listings hide,
	// and 7 bytes that end up in the trash.
	write("kept.txt", "12345")
	write(uploadTempPrefix+"stale", "0123456789")
	write("gone.txt", "abcdefg")
	if _, err := moveToTrash("/gone.txt"); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	handleStats(rec, httptest.NewRequest(http.MethodGet, "/api/fs/stats", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	var stats struct {
		VaultBytes int64 `json:"vault_bytes"`
		FileCount  int   `json:"file_count"`
		TrashCount int   `json:"trash_count"`
		TrashBytes int64 `json:"trash_bytes"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&stats); err != nil {
		t.Fatal(err)
	}
	if stats.VaultBytes != 5 || stats.FileCount != 1 {
		t.Errorf("vault_bytes/file_count = %d/%d, want 5/1 (temps and trash excluded)", stats.VaultBytes, stats.FileCount)
	}
	if stats.TrashCount != 1 || stats.TrashBytes != 7 {
		t.Errorf("trash_count/trash_bytes = %d/%d, want 1/7", stats.TrashCount, stats.TrashBytes)
	}
}

func TestSetTimesSetsModificationTime(t *testing.T) {
	newUploadTestRoot(t)

	full := filepath.Join(rootDir, "note.txt")
	if err := os.WriteFile(full, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(full)
	if err != nil {
		t.Fatal(err)
	}
	tag := fileETag(info)

	when := time.Date(2020, 3, 4, 5, 6, 7, 0, time.UTC)
	body := fmt.Sprintf(`{"path":"/note.txt","mtime_ms":%d}`, when.UnixMilli())

	touch := func(ifMatch string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/fs/touch", strings.NewReader(body))
		if ifMatch != "" {
			req.Header.Set("If-Match", ifMatch)
		}
		rec := httptest.NewRecorder()
		handleSetTimes(rec, req)
		return rec
	}

	rec := touch(tag)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		ModifiedAt int64  `json:"modified_at"`
		ETag       string `json:"etag"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.ModifiedAt != when.UnixMilli() {
		t.Errorf("modified_at = %d, want %d", resp.ModifiedAt, when.UnixMilli())
	}
	if resp.ETag == "" || resp.ETag == tag {
		t.Errorf("etag = %q, want a new tag (old %q)", resp.ETag, tag)
	}
	after, err := os.Stat(full)
	if err != nil {
		t.Fatal(err)
	}
	if after.ModTime().UnixMilli() != when.UnixMilli() {
		t.Errorf("stored mtime = %d, want %d", after.ModTime().UnixMilli(), when.UnixMilli())
	}
	if after.Size() != 5 {
		t.Errorf("file size = %d, the content must not change", after.Size())
	}

	// The tag the caller held is stale now, because the mtime is part of it.
	if rec := touch(tag); rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale If-Match: status %d, body %s", rec.Code, rec.Body.String())
	}
}
