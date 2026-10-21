package api_test

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"cloudvault/internal/storage"
	"cloudvault/internal/storage/junk"
)

// etagsOf returns the "etags" map of an upload answer; it must be a JSON
// object (empty when nothing was stored), never missing or null.
func etagsOf(t *testing.T, m map[string]any) map[string]string {
	t.Helper()
	raw, ok := m["etags"].(map[string]any)
	if !ok {
		t.Fatalf("answer has no etags object: %v", m)
	}
	out := map[string]string{}
	for k, v := range raw {
		s, ok := v.(string)
		if !ok {
			t.Fatalf("etags[%q] is not a string: %v", k, v)
		}
		out[k] = s
	}
	return out
}

// diskETag is the ETag the server gives the file now.
func diskETag(t *testing.T, path string) string {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return storage.FileETag(info)
}

func TestUploadAnswerNamesTheETagOfEveryStoredFile(t *testing.T) {
	c := newIntegrityClient(t)
	if err := os.MkdirAll(filepath.Join(c.root, "docs"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.root, "docs", "old.txt"), []byte("kept"), 0644); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, f := range [][2]string{{"path", "/docs"}, {"conflict", "skip"}, {"mtimes", "1700000000000"}, {"mtimes", "1700000001000"}, {"mtimes", "1700000002000"}} {
		if err := mw.WriteField(f[0], f[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range [][2]string{{"one.txt", "first"}, {"two.txt", "second file"}, {"old.txt", "skipped"}} {
		part, err := mw.CreateFormFile("files", f[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte(f[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}

	rec := c.do(http.MethodPost, "/api/fs/upload", &buf, map[string]string{"Content-Type": mw.FormDataContentType()})
	expectCode(t, rec, http.StatusOK, "")
	etags := etagsOf(t, decode(t, rec))
	if len(etags) != 2 {
		t.Fatalf("want the two stored files, got %v", etags)
	}
	for _, name := range []string{"one.txt", "two.txt"} {
		// Read after the client mtime was applied: the tag a listing shows.
		if want := diskETag(t, filepath.Join(c.root, "docs", name)); etags[name] != want {
			t.Errorf("etags[%s] = %q, file has %q", name, etags[name], want)
		}
	}
	if _, ok := etags["old.txt"]; ok {
		t.Error("a file skipped by conflict=skip has no tag")
	}
	if got := rec.Header().Get("ETag"); got != etags["two.txt"] {
		t.Errorf("ETag header %q, want the last stored file's %q", got, etags["two.txt"])
	}
}

func TestUploadAnswerWithNothingStoredHasEmptyETags(t *testing.T) {
	c := newIntegrityClient(t)
	junk.SetIgnoreOSJunk(true) // after storage.New, which sets it from the options
	t.Cleanup(func() { junk.SetIgnoreOSJunk(false) })

	rec := c.upload([][2]string{{"path", "/pics"}}, "Thumbs.db", []byte("junk"), nil)
	expectCode(t, rec, http.StatusOK, "")
	if etags := etagsOf(t, decode(t, rec)); len(etags) != 0 {
		t.Fatalf("nothing was stored, got %v", etags)
	}
}

func TestResumedUploadAnswerNamesTheETag(t *testing.T) {
	c := newIntegrityClient(t)
	data := []byte("0123456789")
	id := "etag-session"

	expectCode(t, c.upload([][2]string{{"path", "/r"}}, "r.bin", data[:4], map[string]string{"Upload-ID": id, "Upload-Length": "10"}), http.StatusAccepted, "")
	rec := c.chunk(id, 4, data[4:], nil)
	expectCode(t, rec, http.StatusOK, "")
	etags := etagsOf(t, decode(t, rec))
	want := diskETag(t, filepath.Join(c.root, "r", "r.bin"))
	if len(etags) != 1 || etags["r.bin"] != want {
		t.Fatalf("etags = %v, want r.bin -> %q", etags, want)
	}
	if got := rec.Header().Get("ETag"); got != want {
		t.Fatalf("ETag header %q, want %q", got, want)
	}
}
