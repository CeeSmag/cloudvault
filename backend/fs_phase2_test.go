package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestUploadIDValidation(t *testing.T) {
	newUploadTestRoot(t)

	invalidIDs := []string{
		"../../traversal",
		"../escape",
		"has space",
		"invalid/slash",
		"bad@char",
		"has;semicolon",
		strings.Repeat("a", 65), // > 64 chars
	}

	for _, badID := range invalidIDs {
		// 1. handleUpload with bad Upload-ID
		req := uploadRequest(t, "file.txt", "content")
		req.Header.Set("Upload-ID", badID)
		rec := httptest.NewRecorder()
		handleUpload(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("handleUpload with bad ID %q: got status %d, want 400", badID, rec.Code)
		}
		var errResp struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
		if errResp.Code != "invalid_upload_id" {
			t.Errorf("handleUpload code for %q: got %q, want invalid_upload_id", badID, errResp.Code)
		}

		// 2. handleUploadStatus with bad Upload-ID
		statReq := httptest.NewRequest(http.MethodGet, "/api/fs/upload/status?upload_id="+url.QueryEscape(badID), nil)
		statRec := httptest.NewRecorder()
		handleUploadStatus(statRec, statReq)
		if statRec.Code != http.StatusBadRequest {
			t.Errorf("handleUploadStatus with bad ID %q: got status %d, want 400", badID, statRec.Code)
		}

		// 3. handleUploadAbort with bad Upload-ID
		abortReq := httptest.NewRequest(http.MethodPost, "/api/fs/upload/abort?upload_id="+url.QueryEscape(badID), nil)
		abortRec := httptest.NewRecorder()
		handleUploadAbort(abortRec, abortReq)
		if abortRec.Code != http.StatusBadRequest {
			t.Errorf("handleUploadAbort with bad ID %q: got status %d, want 400", badID, abortRec.Code)
		}
	}
}

func TestResumableUploadRequiresDestination(t *testing.T) {
	newUploadTestRoot(t)

	// Create multipart request without path form field and without query param path
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("files", "file.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("some data"))
	mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/fs/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Upload-ID", "valid-session-id-1")

	rec := httptest.NewRecorder()
	handleUpload(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when destination missing, got %d (body %s)", rec.Code, rec.Body.String())
	}
	var errResp struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
	if errResp.Code != "destination_required" {
		t.Errorf("expected code destination_required, got %q", errResp.Code)
	}
}

func TestResumableUploadSingleWriterConcurrency(t *testing.T) {
	newUploadTestRoot(t)

	uploadID := "concurrent-test-sess"
	spoolDir, err := uploadSpoolDir()
	if err != nil {
		t.Fatal(err)
	}
	spoolPath := filepath.Join(spoolDir, uploadID+".tmp")
	if err := os.WriteFile(spoolPath, []byte("existing partial"), 0644); err != nil {
		t.Fatal(err)
	}

	session := &ActiveUpload{
		UploadID:     uploadID,
		TmpPath:      spoolPath,
		DestDir:      rootDir,
		Filename:     "target.txt",
		CreatedAt:    time.Now(),
		LastActivity: time.Now(),
		BytesRcvd:    16,
		InProgress:   1, // Simulate active in-flight writer
	}
	registerActiveUpload(session)
	defer removeActiveUpload(uploadID)

	// Second writer tries to resume
	resumeReq := httptest.NewRequest(http.MethodPost, "/api/fs/upload", strings.NewReader("more data"))
	resumeReq.Header.Set("Upload-ID", uploadID)
	resumeReq.Header.Set("Upload-Offset", "16")
	resumeReq.Header.Set("Content-Type", "application/octet-stream")

	rec := httptest.NewRecorder()
	handleUpload(rec, resumeReq)

	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict, got %d: %s", rec.Code, rec.Body.String())
	}
	var errResp struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
	if errResp.Code != "upload_in_progress" {
		t.Errorf("expected code upload_in_progress, got %q", errResp.Code)
	}

	// Release lock
	atomic.StoreInt32(&session.InProgress, 0)

	// Now resume should proceed
	rec2 := httptest.NewRecorder()
	resumeReq2 := httptest.NewRequest(http.MethodPost, "/api/fs/upload", strings.NewReader(" append"))
	resumeReq2.Header.Set("Upload-ID", uploadID)
	resumeReq2.Header.Set("Upload-Offset", "16")
	resumeReq2.Header.Set("Content-Type", "application/octet-stream")
	handleUpload(rec2, resumeReq2)

	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 OK after inProgress cleared, got %d: %s", rec2.Code, rec2.Body.String())
	}
}

func TestResumableUploadSidecarPersistenceAndReaper(t *testing.T) {
	newUploadTestRoot(t)

	uploadID := "persist-sidecar-1"
	spoolDir, err := uploadSpoolDir()
	if err != nil {
		t.Fatal(err)
	}
	spoolPath := filepath.Join(spoolDir, uploadID+".tmp")
	if err := os.WriteFile(spoolPath, []byte("sidecar data"), 0644); err != nil {
		t.Fatal(err)
	}

	session := &ActiveUpload{
		UploadID:     uploadID,
		TmpPath:      spoolPath,
		DestDir:      rootDir,
		Filename:     "sidecar.txt",
		CreatedAt:    time.Now(),
		LastActivity: time.Now(),
		BytesRcvd:    12,
		Conflict:     "rename",
		Mtimes:       []string{"1583301967000"},
	}
	registerActiveUpload(session)

	// Verify sidecar was written to disk
	metaPath := uploadMetaPath(spoolDir, uploadID)
	if _, err := os.Stat(metaPath); err != nil {
		t.Fatalf("sidecar file %s should exist on disk: %v", metaPath, err)
	}

	// Clear memory map to simulate server restart
	activeUploadsMu.Lock()
	activeUploads = make(map[string]*ActiveUpload)
	activeUploadsMu.Unlock()

	// getActiveUpload should recover session from disk sidecar
	recovered := getActiveUpload(uploadID)
	if recovered == nil {
		t.Fatalf("expected getActiveUpload to restore session from sidecar")
	}
	if recovered.Filename != "sidecar.txt" || recovered.Conflict != "rename" {
		t.Errorf("recovered session has incorrect data: %+v", recovered)
	}
	if len(recovered.Mtimes) == 0 || recovered.Mtimes[0] != "1583301967000" {
		t.Errorf("recovered mtimes = %v, want [1583301967000]", recovered.Mtimes)
	}

	// Test 24h idle expiration: set LastActivity to 25 hours ago
	recovered.LastActivity = time.Now().Add(-25 * time.Hour)
	_ = saveUploadMeta(recovered)

	reapStaleUploadSpools()

	// Should be evicted from memory and disk
	if getActiveUpload(uploadID) != nil {
		t.Errorf("expired upload session should be evicted")
	}
	if _, err := os.Stat(spoolPath); !os.IsNotExist(err) {
		t.Errorf("expired spool %s should be deleted", spoolPath)
	}
	if _, err := os.Stat(metaPath); !os.IsNotExist(err) {
		t.Errorf("expired meta %s should be deleted", metaPath)
	}
}

func TestDoubleIfMatchValidationOnResume(t *testing.T) {
	newUploadTestRoot(t)

	// Create initial destination file
	targetPath := filepath.Join(rootDir, "guarded.txt")
	if err := os.WriteFile(targetPath, []byte("v1 content"), 0644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	initialETag := fileETag(info)

	uploadID := "ifmatch-sess-1"
	spoolDir, err := uploadSpoolDir()
	if err != nil {
		t.Fatal(err)
	}
	spoolPath := filepath.Join(spoolDir, uploadID+".tmp")
	if err := os.WriteFile(spoolPath, []byte("chunk1-"), 0644); err != nil {
		t.Fatal(err)
	}

	session := &ActiveUpload{
		UploadID:     uploadID,
		TmpPath:      spoolPath,
		DestDir:      rootDir,
		Filename:     "guarded.txt",
		CreatedAt:    time.Now(),
		LastActivity: time.Now(),
		BytesRcvd:    7,
		IfMatch:      initialETag,
	}
	registerActiveUpload(session)

	// Modify destination file before resume starts
	if err := os.WriteFile(targetPath, []byte("v2 changed meanwhile"), 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Resume request should fail-fast at start with 412 etag_mismatch
	resumeReq := httptest.NewRequest(http.MethodPost, "/api/fs/upload", strings.NewReader("chunk2"))
	resumeReq.Header.Set("Upload-ID", uploadID)
	resumeReq.Header.Set("Upload-Offset", "7")
	resumeReq.Header.Set("Content-Type", "application/octet-stream")

	rec := httptest.NewRecorder()
	handleUpload(rec, resumeReq)

	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("expected 412 Precondition Failed, got %d: %s", rec.Code, rec.Body.String())
	}
	var errResp struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
	if errResp.Code != "etag_mismatch" {
		t.Errorf("expected code etag_mismatch, got %q", errResp.Code)
	}

	// Verify spool file was deleted on mismatch
	if _, err := os.Stat(spoolPath); !os.IsNotExist(err) {
		t.Errorf("spool file should have been deleted on mismatch")
	}
}

func TestCutDestinationOverwriteProtection(t *testing.T) {
	newUploadTestRoot(t)

	// Create src file and dest file
	srcFile := filepath.Join(rootDir, "source.txt")
	destFile := filepath.Join(rootDir, "dest.txt")
	if err := os.WriteFile(srcFile, []byte("source data"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destFile, []byte("dest data"), 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Cut without overwrite should return 409 destination_exists
	cutPayload := `{"src":"/source.txt","dest":"/dest.txt"}`
	req := httptest.NewRequest(http.MethodPost, "/api/fs/cut", strings.NewReader(cutPayload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handleCut(rec, req)

	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict, got %d: %s", rec.Code, rec.Body.String())
	}
	var errResp struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
	if errResp.Code != "destination_exists" {
		t.Errorf("expected code destination_exists, got %q", errResp.Code)
	}

	// Dest file content should remain intact
	destContent, _ := os.ReadFile(destFile)
	if string(destContent) != "dest data" {
		t.Errorf("dest content altered on failed cut: %q", string(destContent))
	}

	// 2. Cut with overwrite: true should succeed
	cutOverwritePayload := `{"src":"/source.txt","dest":"/dest.txt","overwrite":true}`
	req2 := httptest.NewRequest(http.MethodPost, "/api/fs/cut", strings.NewReader(cutOverwritePayload))
	req2.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	handleCut(rec2, req2)

	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 OK with overwrite: true, got %d: %s", rec2.Code, rec2.Body.String())
	}
	var okResp struct {
		Success bool     `json:"success"`
		Moved   []string `json:"moved"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &okResp)
	if !okResp.Success || len(okResp.Moved) == 0 {
		t.Errorf("unexpected cut response: %+v", okResp)
	}
	newDestContent, _ := os.ReadFile(destFile)
	if string(newDestContent) != "source data" {
		t.Errorf("dest content after overwrite = %q, want source data", string(newDestContent))
	}
}

func TestCutBatchPerPathResults(t *testing.T) {
	newUploadTestRoot(t)

	// Setup folder structure
	targetDir := filepath.Join(rootDir, "target_folder")
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		t.Fatal(err)
	}

	f1 := filepath.Join(rootDir, "f1.txt")
	f2 := filepath.Join(rootDir, "f2.txt")
	fColliding := filepath.Join(targetDir, "f1.txt")

	_ = os.WriteFile(f1, []byte("f1"), 0644)
	_ = os.WriteFile(f2, []byte("f2"), 0644)
	_ = os.WriteFile(fColliding, []byte("existing in target"), 0644)

	// Batch move f1, f2, and missing f3 to /target_folder without overwrite
	batchPayload := `{"paths":["/f1.txt","/f2.txt","/f3_missing.txt"],"dest":"/target_folder"}`
	req := httptest.NewRequest(http.MethodPost, "/api/fs/cut", strings.NewReader(batchPayload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handleCut(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("batch cut should return 200 with per-path results, got %d: %s", rec.Code, rec.Body.String())
	}
	var res struct {
		Success bool     `json:"success"`
		Moved   []string `json:"moved"`
		Failed  []struct {
			Path  string `json:"path"`
			Error string `json:"error"`
			Code  string `json:"code"`
		} `json:"failed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}

	if res.Success {
		t.Errorf("batch cut success should be false due to failures")
	}
	if len(res.Moved) != 1 || res.Moved[0] != "/f2.txt" {
		t.Errorf("moved = %v, want [/f2.txt]", res.Moved)
	}
	if len(res.Failed) != 2 {
		t.Fatalf("failed count = %d, want 2", len(res.Failed))
	}

	failedCodes := make(map[string]string)
	for _, f := range res.Failed {
		failedCodes[f.Path] = f.Code
	}
	if failedCodes["/f1.txt"] != "destination_exists" {
		t.Errorf("expected destination_exists for /f1.txt, got %q", failedCodes["/f1.txt"])
	}
	if failedCodes["/f3_missing.txt"] != "not_found" {
		t.Errorf("expected not_found for /f3_missing.txt, got %q", failedCodes["/f3_missing.txt"])
	}
}

func TestIfMatchOnRenameCopyContent(t *testing.T) {
	newUploadTestRoot(t)

	file := filepath.Join(rootDir, "test.txt")
	_ = os.WriteFile(file, []byte("hello world"), 0644)
	info, _ := os.Stat(file)
	tag := fileETag(info)

	// 1. Rename with stale tag -> 412
	renameReq := httptest.NewRequest(http.MethodPost, "/api/fs/rename", strings.NewReader(`{"src":"/test.txt","dest":"/renamed.txt"}`))
	renameReq.Header.Set("If-Match", `"stale-tag"`)
	rec := httptest.NewRecorder()
	handleRename(rec, renameReq)
	if rec.Code != http.StatusPreconditionFailed {
		t.Errorf("rename with stale tag: got %d, want 412", rec.Code)
	}

	// 2. Copy with stale tag -> 412
	copyReq := httptest.NewRequest(http.MethodPost, "/api/fs/copy", strings.NewReader(`{"src":"/test.txt","dest":"/copied.txt"}`))
	copyReq.Header.Set("If-Match", `"stale-tag"`)
	rec = httptest.NewRecorder()
	handleCopy(rec, copyReq)
	if rec.Code != http.StatusPreconditionFailed {
		t.Errorf("copy with stale tag: got %d, want 412", rec.Code)
	}

	// 3. Content write with stale tag -> 412
	contentReq := httptest.NewRequest(http.MethodPost, "/api/fs/content", strings.NewReader(`{"path":"/test.txt","content":"new content"}`))
	contentReq.Header.Set("If-Match", `"stale-tag"`)
	rec = httptest.NewRecorder()
	handleFileContent(rec, contentReq)
	if rec.Code != http.StatusPreconditionFailed {
		t.Errorf("content write with stale tag: got %d, want 412", rec.Code)
	}

	// 4. Content write with matching tag -> 200 with new ETag
	contentReq2 := httptest.NewRequest(http.MethodPost, "/api/fs/content", strings.NewReader(`{"path":"/test.txt","content":"new content"}`))
	contentReq2.Header.Set("If-Match", tag)
	rec = httptest.NewRecorder()
	handleFileContent(rec, contentReq2)
	if rec.Code != http.StatusOK {
		t.Fatalf("content write with matching tag: got %d, want 200", rec.Code)
	}
	var cResp struct {
		ETag string `json:"etag"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &cResp)
	if cResp.ETag == "" || cResp.ETag == tag {
		t.Errorf("new ETag = %q, old was %q", cResp.ETag, tag)
	}
}
