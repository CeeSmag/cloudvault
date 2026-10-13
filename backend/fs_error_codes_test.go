package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestFSErrorCodes(t *testing.T) {
	newUploadTestRoot(t)

	// 1. Missing directory listing returns 404 with code "not_found"
	{
		req := httptest.NewRequest("GET", "/api/fs/list?path=/does-not-exist-dir", nil)
		rec := httptest.NewRecorder()
		handleListDir(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("list missing dir: expected 404 Not Found, got %d (body %s)", rec.Code, rec.Body.String())
		}
		var resp map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("list missing dir: invalid JSON response: %v", err)
		}
		if resp["code"] != "not_found" {
			t.Errorf("list missing dir: code = %q, want not_found", resp["code"])
		}
		if resp["error"] != "Failed to read directory" {
			t.Errorf("list missing dir: error message = %q, want 'Failed to read directory'", resp["error"])
		}
	}

	// 2. Trash missing path returns 404 with code "not_found"
	{
		reqBody := []byte(`{"path":"/does-not-exist.txt"}`)
		req := httptest.NewRequest("POST", "/api/fs/trash", bytes.NewReader(reqBody))
		rec := httptest.NewRecorder()
		handleTrashAPI(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("trash missing path: expected 404 Not Found, got %d (body %s)", rec.Code, rec.Body.String())
		}
		var resp map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("trash missing path: invalid JSON response: %v", err)
		}
		if resp["code"] != "not_found" {
			t.Errorf("trash missing path: code = %q, want not_found", resp["code"])
		}
	}

	// 3. Raw file access on missing path returns 404 with JSON envelope and code "not_found"
	{
		req := httptest.NewRequest("GET", "/api/fs/raw?path=/does-not-exist.bin", nil)
		rec := httptest.NewRecorder()
		handleRawFile(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("raw missing file: expected 404 Not Found, got %d (body %s)", rec.Code, rec.Body.String())
		}
		ct := rec.Header().Get("Content-Type")
		if ct != "application/json; charset=utf-8" {
			t.Errorf("raw missing file: Content-Type = %q, want JSON", ct)
		}
		var resp map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("raw missing file: expected JSON error, got %s", rec.Body.String())
		}
		if resp["code"] != "not_found" {
			t.Errorf("raw missing file: code = %q, want not_found", resp["code"])
		}
	}

	// 4. Raw file access on directory path returns 400 with code "is_directory"
	{
		dirPath := filepath.Join(rootDir, "testdir")
		if err := os.MkdirAll(dirPath, 0755); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("GET", "/api/fs/raw?path=/testdir", nil)
		rec := httptest.NewRecorder()
		handleRawFile(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("raw dir: expected 400 Bad Request, got %d", rec.Code)
		}
		var resp map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		if resp["code"] != "is_directory" {
			t.Errorf("raw dir: code = %q, want is_directory", resp["code"])
		}
	}

	// 5. Cut with missing source returns 404 with code "not_found"
	{
		reqBody := []byte(`{"src":"/does-not-exist.txt","dest":"/"}`)
		req := httptest.NewRequest("POST", "/api/fs/cut", bytes.NewReader(reqBody))
		rec := httptest.NewRecorder()
		handleCut(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("cut missing src: expected 404 Not Found, got %d (body %s)", rec.Code, rec.Body.String())
		}
		var resp map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("cut missing src: invalid JSON response: %v", err)
		}
		if resp["code"] != "not_found" {
			t.Errorf("cut missing src: code = %q, want not_found", resp["code"])
		}
	}
}
