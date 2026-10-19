package api_test

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// A client that gave up on a stalled upload request asks again with the same
// Upload-ID. The request that is still waiting for bytes must be cancelled,
// not left to hold the session until its dead connection times out.
func TestNewRequestTakesOverStalledUpload(t *testing.T) {
	c := newIntegrityClient(t)
	srv := httptest.NewServer(c.handler)
	defer srv.Close()

	full := bytes.Repeat([]byte("0123456789"), 2000)
	id := "stalled-1"

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	stall := make(chan struct{})
	go func() {
		defer pw.Close()
		_ = mw.WriteField("path", "/big")
		part, err := mw.CreateFormFile("files", "blob.bin")
		if err != nil {
			return
		}
		_, _ = part.Write(full[:8000])
		<-stall // the client has stopped sending, the connection stays open
	}()
	defer close(stall)

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/fs/upload", pr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Upload-ID", id)
	req.Header.Set("Upload-Length", strconv.Itoa(len(full)))
	req.Header.Set("X-Checksum-Sha256", sha(full))
	go func() {
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()

	// The session exists once the stalled request has started writing it.
	deadline := time.Now().Add(5 * time.Second)
	for c.do(http.MethodGet, "/api/fs/upload/status?upload_id="+id, nil, nil).Code != http.StatusOK {
		if time.Now().After(deadline) {
			t.Fatal("the stalled upload never started")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// The retry replaces the stalled request instead of answering 409. It is
	// refused for its offset only because the client guessed one.
	start := time.Now()
	rec := c.chunkVia(srv.URL, id, 1, full[1:])
	if rec != http.StatusConflict {
		t.Fatalf("want HTTP 409 offset_mismatch, got %d", rec)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("taking over the stalled request took %v", took)
	}

	status := decode(t, c.do(http.MethodGet, "/api/fs/upload/status?upload_id="+id, nil, nil))
	offset := int(status["offset"].(float64))
	if offset <= 0 || offset > 8000 {
		t.Fatalf("server kept %d bytes of the stalled request, want 1..8000", offset)
	}
	expectCode(t, c.chunk(id, offset, full[offset:], nil), http.StatusOK, "")
	c.mustContain("big/blob.bin", full)
	c.spoolEmpty()
}

// chunkVia sends a continuation chunk over a real connection and returns the
// status. Its body must say upload_in_progress only when nothing was cancelled.
func (c *integrityClient) chunkVia(base, id string, offset int, data []byte) int {
	c.t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/api/fs/upload", bytes.NewReader(data))
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Upload-ID", id)
	req.Header.Set("Upload-Offset", strconv.Itoa(offset))
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if bytes.Contains(body, []byte("upload_in_progress")) {
		c.t.Fatalf("the stalled request was not cancelled: %s", body)
	}
	return resp.StatusCode
}
