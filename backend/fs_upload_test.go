package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// newUploadTestRoot points the storage root at a temp dir for one test.
func newUploadTestRoot(t *testing.T) {
	t.Helper()
	oldRoot, oldTrash, oldMax, oldReserve := rootDir, trashDirPath, maxUploadMB, diskReserveMB
	t.Cleanup(func() {
		rootDir, trashDirPath, maxUploadMB, diskReserveMB = oldRoot, oldTrash, oldMax, oldReserve
	})
	rootDir = filepath.Join(t.TempDir(), "vault")
	trashDirPath = filepath.Join(rootDir, ".trash")
	maxUploadMB = 64
	diskReserveMB = 0
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := checkIsolated(); err != nil {
		t.Fatal(err)
	}
}

// fakeDiskSpace makes the storage disk report total and free bytes for one
// test, so the free-space limits can be checked without filling a disk.
func fakeDiskSpace(t *testing.T, total, free uint64) {
	t.Helper()
	old := diskUsage
	t.Cleanup(func() { diskUsage = old })
	diskUsage = func(string) (uint64, uint64, error) { return total, free, nil }
}

// uploadRequest builds a POST /api/fs/upload multipart request for one file.
func uploadRequest(t *testing.T, name, content string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("path", "/"); err != nil {
		t.Fatal(err)
	}
	part, err := mw.CreateFormFile("files", name)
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

// listNames returns the file names GET /api/fs/list reports for the root.
func listNames(t *testing.T) []string {
	t.Helper()
	rec := httptest.NewRecorder()
	handleListDir(rec, httptest.NewRequest(http.MethodGet, "/api/fs/list?path=/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d", rec.Code)
	}
	var items []FileInfo
	if err := json.NewDecoder(rec.Body).Decode(&items); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(items))
	for _, it := range items {
		names = append(names, it.Name)
	}
	return names
}

func TestUploadIsAtomic(t *testing.T) {
	newUploadTestRoot(t)

	rec := httptest.NewRecorder()
	handleUpload(rec, uploadRequest(t, "note.txt", "hello"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Success  bool     `json:"success"`
		Uploaded []string `json:"uploaded"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Success || len(resp.Uploaded) != 1 || resp.Uploaded[0] != "note.txt" {
		t.Fatalf("response = %+v", resp)
	}

	data, err := os.ReadFile(filepath.Join(rootDir, "note.txt"))
	if err != nil || string(data) != "hello" {
		t.Fatalf("stored file = %q, err %v", data, err)
	}
	if names := listNames(t); len(names) != 1 || names[0] != "note.txt" {
		t.Fatalf("listing = %v", names)
	}
}

func TestUploadWriteFailureLeavesNothingBehind(t *testing.T) {
	cases := []struct {
		name     string
		copyErr  error
		wantCode int
		wantBody string
	}{
		{"generic", io.ErrUnexpectedEOF, http.StatusInternalServerError, ""},
		{"enospc", &os.PathError{Op: "write", Path: "upload", Err: syscall.ENOSPC}, http.StatusInsufficientStorage, "insufficient_storage"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			newUploadTestRoot(t)
			old := uploadCopy
			t.Cleanup(func() { uploadCopy = old })
			uploadCopy = func(dst io.Writer, src io.Reader) (int64, error) {
				// Write a partial body first, as an interrupted transfer would.
				n, _ := dst.Write([]byte("partial"))
				return int64(n), tc.copyErr
			}

			rec := httptest.NewRecorder()
			handleUpload(rec, uploadRequest(t, "big.bin", "0123456789"))
			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tc.wantCode, rec.Body.String())
			}
			var errResp struct {
				Error string `json:"error"`
				Code  string `json:"code"`
			}
			if err := json.NewDecoder(rec.Body).Decode(&errResp); err != nil {
				t.Fatal(err)
			}
			if errResp.Error == "" {
				t.Error("error body has no message")
			}
			if errResp.Code != tc.wantBody {
				t.Fatalf("code = %q, want %q", errResp.Code, tc.wantBody)
			}

			if names := listNames(t); len(names) != 0 {
				t.Fatalf("partial upload is visible in the listing: %v", names)
			}
			if left := leftoverUploadFiles(t); len(left) != 0 {
				t.Fatalf("temp file left on disk: %v", left)
			}
		})
	}
}

// leftoverUploadFiles lists every file still under the storage root, so a
// test can prove a failed upload left nothing behind. The empty .cache
// folder uploads spool through is not a leftover.
func leftoverUploadFiles(t *testing.T) []string {
	t.Helper()
	var left []string
	err := filepath.Walk(rootDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			rel, _ := filepath.Rel(rootDir, path)
			left = append(left, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return left
}

// uploadResponseCode reads the error code of a rejected upload.
func uploadResponseCode(t *testing.T, body *bytes.Buffer) (string, string) {
	t.Helper()
	var resp struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.NewDecoder(body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	return resp.Error, resp.Code
}

func TestUploadUnlimitedUsesFreeSpace(t *testing.T) {
	newUploadTestRoot(t)
	maxUploadMB = 0 // unlimited
	diskReserveMB = 10 * 1024
	fakeDiskSpace(t, 1<<40, 500<<30) // 500 GB free, far above the reserve

	rec := httptest.NewRecorder()
	handleUpload(rec, uploadRequest(t, "movie.bin", "0123456789"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	data, err := os.ReadFile(filepath.Join(rootDir, "movie.bin"))
	if err != nil || string(data) != "0123456789" {
		t.Fatalf("stored file = %q, err %v", data, err)
	}
}

func TestUploadLimitsAndSpace(t *testing.T) {
	cases := []struct {
		name          string
		maxUploadMB   int64
		reserveMB     int64
		freeBytes     uint64
		contentLength int64 // -1 hides the size, as a chunked upload does
		wantStatus    int
		wantCode      string
	}{
		{"configured limit", 1, 0, 500 << 30, 0, http.StatusRequestEntityTooLarge, ""},
		{"no space left", 0, 0, 100, 0, http.StatusInsufficientStorage, "insufficient_storage"},
		{"inside the reserve", 0, 10 * 1024, 5 << 30, 0, http.StatusInsufficientStorage, "insufficient_storage"},
		{"configured limit, chunked", 1, 0, 500 << 30, -1, http.StatusRequestEntityTooLarge, ""},
		{"no space left, chunked", 0, 0, 100, -1, http.StatusInsufficientStorage, "insufficient_storage"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			newUploadTestRoot(t)
			maxUploadMB = tc.maxUploadMB
			diskReserveMB = tc.reserveMB
			fakeDiskSpace(t, 1<<40, tc.freeBytes)

			req := uploadRequest(t, "big.bin", strings.Repeat("x", 2<<20))
			if tc.contentLength < 0 {
				req.ContentLength = -1
			}
			rec := httptest.NewRecorder()
			handleUpload(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			msg, code := uploadResponseCode(t, rec.Body)
			if msg == "" {
				t.Error("error body has no message")
			}
			if code != tc.wantCode {
				t.Fatalf("code = %q, want %q", code, tc.wantCode)
			}
			if left := leftoverUploadFiles(t); len(left) != 0 {
				t.Fatalf("rejected upload left files behind: %v", left)
			}
		})
	}
}

func TestUploadReserveMessageNamesTheReserve(t *testing.T) {
	newUploadTestRoot(t)
	maxUploadMB = 0
	diskReserveMB = 10 * 1024
	fakeDiskSpace(t, 1<<40, 1<<30) // 1 GB free, all of it reserved

	rec := httptest.NewRecorder()
	handleUpload(rec, uploadRequest(t, "note.txt", "hello"))
	if rec.Code != http.StatusInsufficientStorage {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	msg, _ := uploadResponseCode(t, rec.Body)
	if !strings.Contains(msg, "10 GB") {
		t.Fatalf("message does not name the reserve: %q", msg)
	}
}

func TestUploadFormOrderDoesNotMatter(t *testing.T) {
	newUploadTestRoot(t)

	// A client that sends the destination after the file must still land in
	// the right folder: parts are spooled and only placed at the end.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("files", "late.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("late")); err != nil {
		t.Fatal(err)
	}
	if err := mw.WriteField("path", "/docs"); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/fs/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.RemoteAddr = "192.0.2.50:40000"

	rec := httptest.NewRecorder()
	handleUpload(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	if data, err := os.ReadFile(filepath.Join(rootDir, "docs", "late.txt")); err != nil || string(data) != "late" {
		t.Fatalf("stored file = %q, err %v", data, err)
	}
}

func TestReserveGuardStopsAFillingDisk(t *testing.T) {
	newUploadTestRoot(t)
	diskReserveMB = 10 * 1024

	fakeDiskSpace(t, 1<<40, 500<<30)
	g := newReserveGuard()
	if err := g.track(reserveGuardInterval); err != nil {
		t.Fatalf("guard stopped a write with space to spare: %v", err)
	}

	// The disk fills up while the upload runs.
	fakeDiskSpace(t, 1<<40, 1<<30)
	if err := g.track(reserveGuardInterval); !errors.Is(err, errReserveExhausted) {
		t.Fatalf("guard error = %v, want errReserveExhausted", err)
	}

	// Writes in between two checks still go through untouched.
	var sink bytes.Buffer
	fakeDiskSpace(t, 1<<40, 500<<30)
	gw := guardedWriter{w: &sink, g: newReserveGuard()}
	if n, err := gw.Write([]byte("payload")); n != 7 || err != nil {
		t.Fatalf("guarded write = %d, %v", n, err)
	}
	if sink.String() != "payload" {
		t.Fatalf("guarded writer changed the data: %q", sink.String())
	}
}

func TestStatsReportsUploadRoom(t *testing.T) {
	newUploadTestRoot(t)
	maxUploadMB = 0
	diskReserveMB = 10 * 1024
	fakeDiskSpace(t, 100<<30, 50<<30)

	rec := httptest.NewRecorder()
	handleStats(rec, httptest.NewRequest(http.MethodGet, "/api/fs/stats", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	var stats struct {
		DiskFree    int64 `json:"disk_free_bytes"`
		Reserve     int64 `json:"disk_reserve_bytes"`
		Available   int64 `json:"upload_available_bytes"`
		MaxUpload   int64 `json:"max_upload_bytes"`
		MaxUploadMB int64 `json:"max_upload_mb"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&stats); err != nil {
		t.Fatal(err)
	}
	if stats.DiskFree != 50<<30 {
		t.Errorf("disk_free_bytes = %d, want the plain statfs value %d", stats.DiskFree, int64(50<<30))
	}
	if stats.Reserve != 10<<30 {
		t.Errorf("disk_reserve_bytes = %d, want %d", stats.Reserve, int64(10<<30))
	}
	if want := int64(40 << 30); stats.Available != want || stats.MaxUpload != want {
		t.Errorf("upload room = %d / %d, want %d", stats.Available, stats.MaxUpload, want)
	}
	if stats.MaxUploadMB != 0 {
		t.Errorf("max_upload_mb = %d, want 0 (unlimited)", stats.MaxUploadMB)
	}

	// With a configured limit below the free space, that limit wins.
	maxUploadMB = 100
	rec = httptest.NewRecorder()
	handleStats(rec, httptest.NewRequest(http.MethodGet, "/api/fs/stats", nil))
	if err := json.NewDecoder(rec.Body).Decode(&stats); err != nil {
		t.Fatal(err)
	}
	if want := int64(100 * 1024 * 1024); stats.MaxUpload != want {
		t.Errorf("max_upload_bytes = %d, want the configured %d", stats.MaxUpload, want)
	}
}
