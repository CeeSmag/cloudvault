package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// errorAfterWriter writes n bytes then returns an error.
type errorAfterReader struct {
	data   []byte
	n      int
	err    error
	offset int
}

func (r *errorAfterReader) Read(p []byte) (int, error) {
	if r.offset >= r.n {
		return 0, r.err
	}
	remaining := r.n - r.offset
	toRead := len(p)
	if toRead > remaining {
		toRead = remaining
	}
	copy(p, r.data[r.offset:r.offset+toRead])
	r.offset += toRead
	if r.offset >= r.n {
		return toRead, r.err
	}
	return toRead, nil
}

func TestResumableUploadNormalCompletion(t *testing.T) {
	newUploadTestRoot(t)

	uploadID := "test-uuid-normal-1"
	req := uploadRequest(t, "complete.txt", "complete payload content")
	req.Header.Set("Upload-ID", uploadID)

	rec := httptest.NewRecorder()
	handleUpload(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}

	if active := getActiveUpload(uploadID); active != nil {
		t.Errorf("active upload session should be removed upon normal completion")
	}

	destFile := filepath.Join(rootDir, "complete.txt")
	content, err := os.ReadFile(destFile)
	if err != nil {
		t.Fatalf("failed to read destination file: %v", err)
	}
	if string(content) != "complete payload content" {
		t.Errorf("got content %q, want %q", string(content), "complete payload content")
	}
}

func TestResumableUploadPreservePartialSpoolOnDrop(t *testing.T) {
	newUploadTestRoot(t)

	uploadID := "test-uuid-drop-1"
	fullData := "part1-data-here-part2-data-here"
	partialBytes := 16

	// Create custom multipart request that drops mid-stream with io.ErrUnexpectedEOF
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("path", "/"); err != nil {
		t.Fatal(err)
	}
	h := make(map[string][]string)
	h["Content-Disposition"] = []string{`form-data; name="files"; filename="drop.bin"`}
	part, err := mw.CreatePart(h)
	if err != nil {
		t.Fatal(err)
	}

	// Write first half
	if _, err := part.Write([]byte(fullData[:partialBytes])); err != nil {
		t.Fatal(err)
	}

	// Multipart stream with error after partialBytes
	errReader := &errorAfterReader{
		data: buf.Bytes(),
		n:    buf.Len(),
		err:  io.ErrUnexpectedEOF,
	}

	req := httptest.NewRequest(http.MethodPost, "/api/fs/upload", errReader)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Upload-ID", uploadID)

	rec := httptest.NewRecorder()
	handleUpload(rec, req)

	// Session should be in active map
	active := getActiveUpload(uploadID)
	if active == nil {
		t.Fatalf("active upload should be preserved on network drop")
	}
	if active.UploadID != uploadID {
		t.Errorf("got upload ID %s, want %s", active.UploadID, uploadID)
	}
	if active.Filename != "drop.bin" {
		t.Errorf("got filename %s, want drop.bin", active.Filename)
	}

	// Check spool file exists and has partialBytes
	fi, err := os.Stat(active.TmpPath)
	if err != nil {
		t.Fatalf("partial spool file missing from disk: %v", err)
	}
	if fi.Size() != int64(partialBytes) {
		t.Errorf("partial spool size = %d, want %d", fi.Size(), partialBytes)
	}

	// 2. Test Probe endpoint GET /api/fs/upload/status?upload_id=<id>
	statusReq := httptest.NewRequest(http.MethodGet, "/api/fs/upload/status?upload_id="+uploadID, nil)
	statusRec := httptest.NewRecorder()
	dispatchFSAPI(statusRec, statusReq)

	if statusRec.Code != http.StatusOK {
		t.Fatalf("status probe code = %d, body = %s", statusRec.Code, statusRec.Body.String())
	}
	var statusResp struct {
		UploadID      string `json:"upload_id"`
		ReceivedBytes int64  `json:"received_bytes"`
	}
	if err := json.NewDecoder(statusRec.Body).Decode(&statusResp); err != nil {
		t.Fatal(err)
	}
	if statusResp.UploadID != uploadID {
		t.Errorf("probe upload_id = %s, want %s", statusResp.UploadID, uploadID)
	}
	if statusResp.ReceivedBytes != int64(partialBytes) {
		t.Errorf("probe received_bytes = %d, want %d", statusResp.ReceivedBytes, partialBytes)
	}
	if gotOffset := statusRec.Header().Get("Upload-Offset"); gotOffset != fmt.Sprintf("%d", partialBytes) {
		t.Errorf("probe Upload-Offset header = %s, want %d", gotOffset, partialBytes)
	}

	// Also test HEAD /api/fs/upload with Upload-ID header
	headReq := httptest.NewRequest(http.MethodHead, "/api/fs/upload", nil)
	headReq.Header.Set("Upload-ID", uploadID)
	headRec := httptest.NewRecorder()
	dispatchFSAPI(headRec, headReq)
	if headRec.Code != http.StatusOK {
		t.Fatalf("HEAD probe code = %d", headRec.Code)
	}
	if gotOffset := headRec.Header().Get("Upload-Offset"); gotOffset != fmt.Sprintf("%d", partialBytes) {
		t.Errorf("HEAD Upload-Offset header = %s, want %d", gotOffset, partialBytes)
	}

	// 3. Test Resume from offset: send remaining bytes
	remainingData := fullData[partialBytes:]
	var resumeBuf bytes.Buffer
	rmw := multipart.NewWriter(&resumeBuf)
	if err := rmw.WriteField("path", "/"); err != nil {
		t.Fatal(err)
	}
	rpart, err := rmw.CreateFormFile("files", "drop.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rpart.Write([]byte(remainingData)); err != nil {
		t.Fatal(err)
	}
	if err := rmw.Close(); err != nil {
		t.Fatal(err)
	}

	resumeReq := httptest.NewRequest(http.MethodPost, "/api/fs/upload", &resumeBuf)
	resumeReq.Header.Set("Content-Type", rmw.FormDataContentType())
	resumeReq.Header.Set("Upload-ID", uploadID)
	resumeReq.Header.Set("Upload-Offset", fmt.Sprintf("%d", partialBytes))

	resumeRec := httptest.NewRecorder()
	dispatchFSAPI(resumeRec, resumeReq)

	if resumeRec.Code != http.StatusOK {
		t.Fatalf("resume request status = %d, body = %s", resumeRec.Code, resumeRec.Body.String())
	}

	// Verify session was removed from active map
	if active := getActiveUpload(uploadID); active != nil {
		t.Errorf("active session should be removed after successful resume")
	}

	// Verify final file on disk has full data
	destFile := filepath.Join(rootDir, "drop.bin")
	saved, err := os.ReadFile(destFile)
	if err != nil {
		t.Fatalf("failed to read resumed destination file: %v", err)
	}
	if string(saved) != fullData {
		t.Errorf("resumed file content = %q, want %q", string(saved), fullData)
	}
}

func TestResumableUploadOffsetMismatch(t *testing.T) {
	newUploadTestRoot(t)

	uploadID := "test-uuid-mismatch"
	spoolDir, _ := uploadSpoolDir()
	spoolFile, _ := os.CreateTemp(spoolDir, uploadTempPrefix+"*")
	_, _ = spoolFile.WriteString("1234567890") // 10 bytes
	spoolFile.Close()

	registerActiveUpload(&ActiveUpload{
		UploadID:  uploadID,
		TmpPath:   spoolFile.Name(),
		DestDir:   rootDir,
		Filename:  "test.txt",
		CreatedAt: time.Now(),
		BytesRcvd: 10,
	})
	defer removeActiveUpload(uploadID)

	// Send resume request with wrong offset (e.g. 5 instead of 10)
	req := httptest.NewRequest(http.MethodPost, "/api/fs/upload", strings.NewReader("tail"))
	req.Header.Set("Upload-ID", uploadID)
	req.Header.Set("Upload-Offset", "5")

	rec := httptest.NewRecorder()
	dispatchFSAPI(rec, req)

	if rec.Code != http.StatusConflict {
		t.Errorf("status = %d, want %d (Conflict)", rec.Code, http.StatusConflict)
	}
}

func TestSpoolReaper(t *testing.T) {
	newUploadTestRoot(t)

	spoolDir, err := uploadSpoolDir()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Stale active upload older than 24 hours
	staleUploadID := "test-stale-upload"
	staleFile, err := os.CreateTemp(spoolDir, uploadTempPrefix+"*")
	if err != nil {
		t.Fatal(err)
	}
	stalePath := staleFile.Name()
	staleFile.Close()

	registerActiveUpload(&ActiveUpload{
		UploadID:     staleUploadID,
		TmpPath:      stalePath,
		DestDir:      rootDir,
		Filename:     "stale.txt",
		CreatedAt:    time.Now().Add(-25 * time.Hour),
		LastActivity: time.Now().Add(-25 * time.Hour),
		BytesRcvd:    0,
	})

	// 2. Fresh active upload
	freshUploadID := "test-fresh-upload"
	freshFile, err := os.CreateTemp(spoolDir, uploadTempPrefix+"*")
	if err != nil {
		t.Fatal(err)
	}
	freshPath := freshFile.Name()
	freshFile.Close()

	registerActiveUpload(&ActiveUpload{
		UploadID:  freshUploadID,
		TmpPath:   freshPath,
		DestDir:   rootDir,
		Filename:  "fresh.txt",
		CreatedAt: time.Now(),
		BytesRcvd: 0,
	})

	// 3. Orphaned file older than 30 minutes
	orphanFile, err := os.CreateTemp(spoolDir, uploadTempPrefix+"*")
	if err != nil {
		t.Fatal(err)
	}
	orphanPath := orphanFile.Name()
	orphanFile.Close()
	// Set modtime to 40 minutes ago
	oldTime := time.Now().Add(-40 * time.Minute)
	if err := os.Chtimes(orphanPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	// Run reaper
	reapStaleUploadSpools()

	// Verify stale active upload was evicted and file removed
	if getActiveUpload(staleUploadID) != nil {
		t.Errorf("stale active upload should have been evicted")
	}
	if _, err := os.Stat(stalePath); !os.IsNotExist(err) {
		t.Errorf("stale spool file should have been deleted")
	}

	// Verify fresh active upload remains
	if getActiveUpload(freshUploadID) == nil {
		t.Errorf("fresh active upload should remain")
	}
	if _, err := os.Stat(freshPath); err != nil {
		t.Errorf("fresh spool file should exist: %v", err)
	}
	removeActiveUpload(freshUploadID)
	_ = os.Remove(freshPath)

	// Verify orphaned file older than 30 minutes was deleted
	if _, err := os.Stat(orphanPath); !os.IsNotExist(err) {
		t.Errorf("orphaned spool file should have been reaped: %v", err)
	}
}

func TestDownloadStreamResilience(t *testing.T) {
	newUploadTestRoot(t)

	// Create test file
	testFile := filepath.Join(rootDir, "stream.txt")
	content := "0123456789abcdefghijklmnopqrstuvwxyz"
	if err := os.WriteFile(testFile, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Full GET request
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/fs/raw?path=/stream.txt", nil)
	handleRawFile(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("full GET status = %d", rec.Code)
	}
	if acceptRanges := rec.Header().Get("Accept-Ranges"); acceptRanges != "bytes" {
		t.Errorf("Accept-Ranges = %q, want \"bytes\"", acceptRanges)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Errorf("ETag header should not be empty")
	}

	// 2. Range request
	rangeRec := httptest.NewRecorder()
	rangeReq := httptest.NewRequest(http.MethodGet, "/api/fs/raw?path=/stream.txt", nil)
	rangeReq.Header.Set("Range", "bytes=0-9")
	handleRawFile(rangeRec, rangeReq)

	if rangeRec.Code != http.StatusPartialContent {
		t.Fatalf("range GET status = %d, want 206", rangeRec.Code)
	}
	if rangeRec.Body.String() != "0123456789" {
		t.Errorf("range body = %q, want \"0123456789\"", rangeRec.Body.String())
	}
	if acceptRanges := rangeRec.Header().Get("Accept-Ranges"); acceptRanges != "bytes" {
		t.Errorf("range Accept-Ranges = %q, want \"bytes\"", acceptRanges)
	}
	if rangeRec.Header().Get("ETag") != etag {
		t.Errorf("range ETag = %q, want %q", rangeRec.Header().Get("ETag"), etag)
	}
}

func TestKeepAliveListener(t *testing.T) {
	baseLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer baseLn.Close()

	wrapped := newKeepAliveListener(baseLn, 15*time.Second)
	defer wrapped.Close()

	if wrapped.Addr().String() != baseLn.Addr().String() {
		t.Errorf("wrapped Addr() = %s, want %s", wrapped.Addr(), baseLn.Addr())
	}
}

func TestDownloadTransientDisruptionResilience(t *testing.T) {
	newUploadTestRoot(t)

	// 1. Test Setup:
	// Seed a test file in rootDir (256 KB of deterministic data)
	const totalSize = 256 * 1024   // 262144 bytes
	const phase1Cutoff = 64 * 1024 // 65536 bytes
	originalData := make([]byte, totalSize)
	for i := range originalData {
		originalData[i] = byte((i * 31) ^ (i >> 8))
	}

	testFileName := "testfile.bin"
	filePath := filepath.Join(rootDir, testFileName)
	if err := os.WriteFile(filePath, originalData, 0644); err != nil {
		t.Fatalf("failed to seed test file: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(handleRawFile))
	defer srv.Close()

	// Initial probe to get ETag
	probeReq, err := http.NewRequest(http.MethodGet, srv.URL+"?path=/"+testFileName, nil)
	if err != nil {
		t.Fatalf("failed to create probe request: %v", err)
	}
	probeResp, err := srv.Client().Do(probeReq)
	if err != nil {
		t.Fatalf("probe request failed: %v", err)
	}
	initialETag := probeResp.Header.Get("ETag")
	probeResp.Body.Close()
	if initialETag == "" {
		t.Fatalf("initial ETag is empty")
	}

	// 2. Phase 1: Abrupt Client Disconnection Mid-Download
	tr := &http.Transport{
		DisableKeepAlives: true,
	}
	client := &http.Client{Transport: tr}

	req1, err := http.NewRequest(http.MethodGet, srv.URL+"?path=/"+testFileName, nil)
	if err != nil {
		t.Fatalf("failed to create phase 1 request: %v", err)
	}
	resp1, err := client.Do(req1)
	if err != nil {
		t.Fatalf("phase 1 request failed: %v", err)
	}
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("phase 1 status = %d, want 200", resp1.StatusCode)
	}

	chunk1 := make([]byte, phase1Cutoff)
	n, err := io.ReadFull(resp1.Body, chunk1)
	if err != nil {
		t.Fatalf("failed to read first %d bytes: %v", phase1Cutoff, err)
	}
	if n != phase1Cutoff {
		t.Fatalf("read %d bytes, want %d", n, phase1Cutoff)
	}

	// Abruptly terminate the TCP connection mid-stream
	_ = resp1.Body.Close()
	tr.CloseIdleConnections()

	// 3. Phase 2: Transient Disconnect & Reconnect with Range + ETag
	time.Sleep(50 * time.Millisecond)

	resumeClient := srv.Client()
	resumeReq, err := http.NewRequest(http.MethodGet, srv.URL+"?path=/"+testFileName, nil)
	if err != nil {
		t.Fatalf("failed to create resume request: %v", err)
	}
	rangeHeaderVal := fmt.Sprintf("bytes=%d-", phase1Cutoff)
	resumeReq.Header.Set("Range", rangeHeaderVal)
	resumeReq.Header.Set("If-Match", initialETag)

	resumeResp, err := resumeClient.Do(resumeReq)
	if err != nil {
		t.Fatalf("resume request failed: %v", err)
	}
	defer resumeResp.Body.Close()

	if resumeResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("resume status = %d, want 206 Partial Content", resumeResp.StatusCode)
	}

	expectedContentRange := fmt.Sprintf("bytes %d-%d/%d", phase1Cutoff, totalSize-1, totalSize)
	if gotCR := resumeResp.Header.Get("Content-Range"); gotCR != expectedContentRange {
		t.Errorf("Content-Range = %q, want %q", gotCR, expectedContentRange)
	}

	if gotETag := resumeResp.Header.Get("ETag"); gotETag != initialETag {
		t.Errorf("ETag = %q, want %q", gotETag, initialETag)
	}

	if acceptRanges := resumeResp.Header.Get("Accept-Ranges"); acceptRanges != "bytes" {
		t.Errorf("Accept-Ranges = %q, want \"bytes\"", acceptRanges)
	}

	chunk2, err := io.ReadAll(resumeResp.Body)
	if err != nil {
		t.Fatalf("failed to read remaining bytes: %v", err)
	}
	expectedRemaining := totalSize - phase1Cutoff
	if len(chunk2) != expectedRemaining {
		t.Fatalf("len(chunk2) = %d, want %d", len(chunk2), expectedRemaining)
	}

	// 4. Phase 3: Data Integrity Verification
	combined := append(chunk1, chunk2...)
	if len(combined) != totalSize {
		t.Fatalf("combined size = %d, want %d", len(combined), totalSize)
	}
	if !bytes.Equal(combined, originalData) {
		t.Fatalf("combined data does not match original data")
	}

	// 5. Phase 4: Conditional Precondition Guard (ETag Mismatch)
	// 5a. Stale ETag in header
	mismatchReq, err := http.NewRequest(http.MethodGet, srv.URL+"?path=/"+testFileName, nil)
	if err != nil {
		t.Fatal(err)
	}
	mismatchReq.Header.Set("Range", rangeHeaderVal)
	mismatchReq.Header.Set("If-Match", "\"stale-etag-12345\"")

	mismatchResp, err := srv.Client().Do(mismatchReq)
	if err != nil {
		t.Fatalf("mismatch request failed: %v", err)
	}
	mismatchResp.Body.Close()
	if mismatchResp.StatusCode != http.StatusPreconditionFailed {
		t.Errorf("mismatch ETag status = %d, want 412 Precondition Failed", mismatchResp.StatusCode)
	}

	// 5b. Modified file content on disk with original ETag
	modifiedData := append([]byte("mutated-data-prefix"), originalData[20:]...)
	if err := os.WriteFile(filePath, modifiedData, 0644); err != nil {
		t.Fatalf("failed to modify file: %v", err)
	}
	// Give mtime a slight nudge to guarantee strong ETag change
	newMtime := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(filePath, newMtime, newMtime)

	modifiedReq, err := http.NewRequest(http.MethodGet, srv.URL+"?path=/"+testFileName, nil)
	if err != nil {
		t.Fatal(err)
	}
	modifiedReq.Header.Set("Range", rangeHeaderVal)
	modifiedReq.Header.Set("If-Match", initialETag)

	modifiedResp, err := srv.Client().Do(modifiedReq)
	if err != nil {
		t.Fatalf("modified file request failed: %v", err)
	}
	modifiedResp.Body.Close()
	if modifiedResp.StatusCode != http.StatusPreconditionFailed {
		t.Errorf("modified file with stale ETag status = %d, want 412 Precondition Failed", modifiedResp.StatusCode)
	}
}

func TestUploadAbortEndpoint(t *testing.T) {
	newUploadTestRoot(t)

	// 1. Start a resumable upload with 5 MB of data and interrupt midway
	uploadID := "test-abort-uuid-5mb"
	totalSize := 5 * 1024 * 1024       // 5 MB
	interruptCutoff := 1 * 1024 * 1024 // 1 MB

	data := make([]byte, totalSize)
	for i := range data {
		data[i] = byte(i % 251)
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("path", "/"); err != nil {
		t.Fatal(err)
	}
	part, err := mw.CreateFormFile("files", "large-payload.bin")
	if err != nil {
		t.Fatal(err)
	}
	// Write the initial portion
	if _, err := part.Write(data[:interruptCutoff]); err != nil {
		t.Fatal(err)
	}

	errReader := &errorAfterReader{
		data: buf.Bytes(),
		n:    buf.Len(),
		err:  io.ErrUnexpectedEOF,
	}

	req := httptest.NewRequest(http.MethodPost, "/api/fs/upload", errReader)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Upload-ID", uploadID)

	rec := httptest.NewRecorder()
	handleUpload(rec, req)

	// Verify active upload session exists and spool file is present on disk
	active := getActiveUpload(uploadID)
	if active == nil {
		t.Fatalf("expected active upload session to exist after interrupted upload")
	}
	spoolPath := active.TmpPath
	if _, err := os.Stat(spoolPath); err != nil {
		t.Fatalf("expected spool file %s to exist on disk: %v", spoolPath, err)
	}

	// 2. Call DELETE /api/fs/upload?upload_id=<id>
	abortReq := httptest.NewRequest(http.MethodDelete, "/api/fs/upload?upload_id="+uploadID, nil)
	abortRec := httptest.NewRecorder()
	dispatchFSAPI(abortRec, abortReq)

	if abortRec.Code != http.StatusOK {
		t.Fatalf("abort request status = %d, want 200, body: %s", abortRec.Code, abortRec.Body.String())
	}

	var abortResp struct {
		Aborted  bool   `json:"aborted"`
		UploadID string `json:"upload_id"`
	}
	if err := json.NewDecoder(abortRec.Body).Decode(&abortResp); err != nil {
		t.Fatalf("failed to decode abort response: %v", err)
	}
	if !abortResp.Aborted || abortResp.UploadID != uploadID {
		t.Errorf("unexpected abort response: %+v", abortResp)
	}

	// 3. Verify session removed from activeUploads map
	if getActiveUpload(uploadID) != nil {
		t.Errorf("active upload session should be removed after abort")
	}

	// 4. Verify spool file was deleted from disk
	if _, err := os.Stat(spoolPath); !os.IsNotExist(err) {
		t.Errorf("spool file %s should have been removed from disk", spoolPath)
	}

	// 5. Test missing upload_id returns 400 Bad Request
	badReq := httptest.NewRequest(http.MethodDelete, "/api/fs/upload", nil)
	badRec := httptest.NewRecorder()
	dispatchFSAPI(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Errorf("missing upload_id status = %d, want 400", badRec.Code)
	}

	// 6. Test idempotent POST /api/fs/upload/abort?upload_id=<id> returns 200 even if already removed
	idempReq := httptest.NewRequest(http.MethodPost, "/api/fs/upload/abort?upload_id="+uploadID, nil)
	idempRec := httptest.NewRecorder()
	dispatchFSAPI(idempRec, idempReq)
	if idempRec.Code != http.StatusOK {
		t.Errorf("idempotent abort status = %d, want 200", idempRec.Code)
	}

	// 7. Test defensive removal of orphaned .cache/uploads/<id>.tmp
	spoolDir, err := uploadSpoolDir()
	if err != nil {
		t.Fatal(err)
	}
	defensiveID := "test-defensive-orphan"
	defensivePath := filepath.Join(spoolDir, defensiveID+".tmp")
	if err := os.WriteFile(defensivePath, []byte("orphan"), 0644); err != nil {
		t.Fatal(err)
	}
	defReq := httptest.NewRequest(http.MethodDelete, "/api/fs/upload?upload_id="+defensiveID, nil)
	defRec := httptest.NewRecorder()
	dispatchFSAPI(defRec, defReq)
	if defRec.Code != http.StatusOK {
		t.Errorf("defensive abort status = %d, want 200", defRec.Code)
	}
	if _, err := os.Stat(defensivePath); !os.IsNotExist(err) {
		t.Errorf("defensive orphan file should have been deleted from disk")
	}
}
