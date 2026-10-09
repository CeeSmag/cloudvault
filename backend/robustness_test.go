package main

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRawFileETagAndConditionalRanges(t *testing.T) {
	h, cookie := newSecTestServer(t)
	path := filepath.Join(rootDir, "movie.bin")
	if err := os.WriteFile(path, []byte("0123456789abcdef"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := do(h, http.MethodGet, "/files/movie.bin", cookie, nil, "")
	etag := rec.Header().Get("ETag")
	info, _ := os.Stat(path)
	if rec.Code != http.StatusOK || etag == "" || etag != fileETag(info) {
		t.Fatalf("raw file: %d ETag %q, want %q", rec.Code, etag, fileETag(info))
	}

	// The listing and the properties carry the same tag.
	rec = do(h, http.MethodGet, "/api/fs/list?path=/", cookie, nil, "")
	var list []FileInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list) != 1 {
		t.Fatalf("list: %v %s", err, rec.Body.String())
	}
	if list[0].ETag != etag {
		t.Errorf("listing etag %q != raw ETag %q", list[0].ETag, etag)
	}
	rec = do(h, http.MethodGet, "/api/fs/properties?path=/movie.bin", cookie, nil, "")
	if !strings.Contains(rec.Body.String(), `"etag":`+jsonString(etag)) {
		t.Errorf("properties etag missing: %s", rec.Body.String())
	}

	// Current tag: the range is served.
	rec = do(h, http.MethodGet, "/files/movie.bin", cookie, map[string]string{"Range": "bytes=4-7", "If-Match": etag}, "")
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "4567" {
		t.Fatalf("current If-Match: %d %q", rec.Code, rec.Body.String())
	}

	// The file changes: the old tag gets 412 instead of mixed content.
	if err := os.WriteFile(path, []byte("a newer, longer version"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Minute)
	_ = os.Chtimes(path, future, future)
	rec = do(h, http.MethodGet, "/files/movie.bin", cookie, map[string]string{"Range": "bytes=4-7", "If-Match": etag}, "")
	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale If-Match: %d, want 412", rec.Code)
	}
	// If-Range with the old tag sends the whole new file.
	rec = do(h, http.MethodGet, "/files/movie.bin", cookie, map[string]string{"Range": "bytes=4-7", "If-Range": etag}, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "a newer, longer version" {
		t.Fatalf("stale If-Range: %d %q", rec.Code, rec.Body.String())
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestHTTPServerTimeouts(t *testing.T) {
	srv := newHTTPServer("127.0.0.1:1", http.NotFoundHandler())
	if srv.ReadHeaderTimeout != 10*time.Second || srv.IdleTimeout != 120*time.Second {
		t.Errorf("header/idle timeouts: %v %v", srv.ReadHeaderTimeout, srv.IdleTimeout)
	}
	if srv.ReadTimeout != 0 || srv.WriteTimeout != 0 {
		t.Error("read/write timeouts would cut long uploads and video streams")
	}
}

func TestShutdownWaitsForRunningRequests(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	srv := newHTTPServer(ln.Addr().String(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		time.Sleep(300 * time.Millisecond)
		_, _ = io.WriteString(w, "finished")
	}))
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()

	body := make(chan string, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String() + "/")
		if err != nil {
			body <- "error: " + err.Error()
			return
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		body <- string(b)
	}()
	<-started
	shutdownServer(srv)

	if got := <-body; got != "finished" {
		t.Fatalf("the running request was cut off: %q", got)
	}
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("Serve: %v", err)
	}
}
