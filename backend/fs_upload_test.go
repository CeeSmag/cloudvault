package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// newUploadTestRoot points the storage root at a temp dir for one test.
func newUploadTestRoot(t *testing.T) {
	t.Helper()
	oldRoot, oldTrash, oldMax := rootDir, trashDirPath, maxUploadMB
	t.Cleanup(func() { rootDir, trashDirPath, maxUploadMB = oldRoot, oldTrash, oldMax })
	rootDir = filepath.Join(t.TempDir(), "vault")
	trashDirPath = filepath.Join(rootDir, ".trash")
	maxUploadMB = 64
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := checkIsolated(); err != nil {
		t.Fatal(err)
	}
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
			entries, err := os.ReadDir(rootDir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("temp file left on disk: %v", entries[0].Name())
			}
		})
	}
}
