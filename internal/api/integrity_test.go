package api_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"cloudvault/internal/storage"
)

type integrityClient struct {
	t       *testing.T
	handler http.Handler
	store   *storage.Storage
	token   string
	root    string
}

func newIntegrityClient(t *testing.T) *integrityClient {
	t.Helper()
	_, store, handler, pass, root := setupTestServerWith(t, storage.Options{})
	return &integrityClient{t: t, handler: handler, store: store, token: loginAndGetToken(t, handler, pass), root: root}
}

func (c *integrityClient) do(method, target string, body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
	c.t.Helper()
	req := httptest.NewRequest(method, target, body)
	req.Header.Set("Authorization", "Bearer "+c.token)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, req)
	return rec
}

// multipartUpload builds the body of an upload with the given form fields
// (sent before the file part) and one file part.
func multipartUpload(t *testing.T, fields [][2]string, filename string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, f := range fields {
		if err := mw.WriteField(f[0], f[1]); err != nil {
			t.Fatal(err)
		}
	}
	part, err := mw.CreateFormFile("files", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf, mw.FormDataContentType()
}

func (c *integrityClient) upload(fields [][2]string, filename string, data []byte, headers map[string]string) *httptest.ResponseRecorder {
	c.t.Helper()
	body, ctype := multipartUpload(c.t, fields, filename, data)
	h := map[string]string{"Content-Type": ctype}
	for k, v := range headers {
		h[k] = v
	}
	return c.do(http.MethodPost, "/api/fs/upload", body, h)
}

func (c *integrityClient) chunk(uploadID string, offset int, data []byte, headers map[string]string) *httptest.ResponseRecorder {
	c.t.Helper()
	h := map[string]string{
		"Upload-ID":     uploadID,
		"Upload-Offset": strconv.Itoa(offset),
		"Content-Type":  "application/octet-stream",
	}
	for k, v := range headers {
		h[k] = v
	}
	return c.do(http.MethodPost, "/api/fs/upload", bytes.NewReader(data), h)
}

func sha(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("response is not JSON (%d): %s", rec.Code, rec.Body.String())
	}
	return m
}

func expectCode(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("want HTTP %d, got %d: %s", status, rec.Code, rec.Body.String())
	}
	if code != "" {
		if got := decode(t, rec)["code"]; got != code {
			t.Fatalf("want code %q, got %v: %s", code, got, rec.Body.String())
		}
	}
}

func (c *integrityClient) mustNotExist(rel string) {
	c.t.Helper()
	if _, err := os.Stat(filepath.Join(c.root, rel)); !os.IsNotExist(err) {
		c.t.Fatalf("%s must not exist (stat err: %v)", rel, err)
	}
}

func (c *integrityClient) mustContain(rel string, want []byte) {
	c.t.Helper()
	got, err := os.ReadFile(filepath.Join(c.root, rel))
	if err != nil {
		c.t.Fatalf("read %s: %v", rel, err)
	}
	if !bytes.Equal(got, want) {
		c.t.Fatalf("%s holds %d bytes (sha256 %s), want %d bytes (sha256 %s); contains multipart framing: %v",
			rel, len(got), sha(got), len(want), sha(want), bytes.Contains(got, []byte("Content-Disposition")))
	}
}

// spoolEmpty fails when an upload left a spool file behind.
func (c *integrityClient) spoolEmpty() {
	c.t.Helper()
	entries, _ := os.ReadDir(filepath.Join(c.root, ".cache", "uploads"))
	for _, e := range entries {
		c.t.Fatalf("upload left %s in the spool", e.Name())
	}
}

func TestUploadChecksumIsVerified(t *testing.T) {
	c := newIntegrityClient(t)
	data := []byte("the quick brown fox")

	rec := c.upload([][2]string{{"path", "/docs"}}, "fox.txt", data, map[string]string{"X-Checksum-Sha256": strings.ToUpper(sha(data))})
	expectCode(t, rec, http.StatusOK, "")
	res := decode(t, rec)
	if res["sha256"] != sha(data) {
		t.Fatalf("response sha256 = %v, want %s", res["sha256"], sha(data))
	}
	c.mustContain("docs/fox.txt", data)

	props := decode(t, c.do(http.MethodGet, "/api/fs/properties?path=/docs/fox.txt", nil, nil))
	if props["sha256"] != sha(data) {
		t.Fatalf("properties sha256 = %v", props["sha256"])
	}
}

func TestUploadChecksumMismatchIsRejected(t *testing.T) {
	c := newIntegrityClient(t)
	data := []byte("payload that arrives damaged")

	rec := c.upload([][2]string{{"path", "/docs"}}, "a.txt", data, map[string]string{"X-Checksum-Sha256": sha([]byte("something else"))})
	expectCode(t, rec, http.StatusUnprocessableEntity, "checksum_mismatch")
	c.mustNotExist("docs/a.txt")
	c.spoolEmpty()

	rec = c.upload([][2]string{{"path", "/docs"}}, "a.txt", data, map[string]string{"X-Checksum-Sha256": "not-hex"})
	expectCode(t, rec, http.StatusBadRequest, "invalid_checksum")
	c.mustNotExist("docs/a.txt")
}

func TestUploadChecksumAsFormFieldPerFile(t *testing.T) {
	c := newIntegrityClient(t)
	data := []byte("form field checksum")

	rec := c.upload([][2]string{{"path", "/docs"}, {"sha256", sha(data)}}, "f.txt", data, nil)
	expectCode(t, rec, http.StatusOK, "")

	rec = c.upload([][2]string{{"path", "/docs"}, {"sha256", sha([]byte("other"))}}, "g.txt", data, nil)
	expectCode(t, rec, http.StatusUnprocessableEntity, "checksum_mismatch")
	c.mustNotExist("docs/g.txt")
}

func TestUploadLengthMismatchIsRejected(t *testing.T) {
	c := newIntegrityClient(t)
	data := []byte("0123456789")

	rec := c.upload([][2]string{{"path", "/docs"}}, "n.txt", data, map[string]string{"Upload-Length": "12"})
	expectCode(t, rec, http.StatusUnprocessableEntity, "size_mismatch")
	c.mustNotExist("docs/n.txt")

	rec = c.upload([][2]string{{"path", "/docs"}}, "n.txt", data, map[string]string{"Upload-Length": "10"})
	expectCode(t, rec, http.StatusOK, "")
	c.mustContain("docs/n.txt", data)

	rec = c.upload([][2]string{{"path", "/docs"}}, "m.txt", data, map[string]string{"Upload-Length": "-3"})
	expectCode(t, rec, http.StatusBadRequest, "invalid_upload_length")
}

func TestResumableUploadInChunksWithChecksum(t *testing.T) {
	c := newIntegrityClient(t)
	full := []byte("0123456789abcdef")
	total := strconv.Itoa(len(full))
	id := "chunked-1"

	// The first request creates the session. It carries 6 of 16 bytes, so the
	// upload stays open.
	rec := c.upload([][2]string{{"path", "/big"}}, "blob.bin", full[:6], map[string]string{
		"Upload-ID": id, "Upload-Length": total, "X-Checksum-Sha256": sha(full),
	})
	expectCode(t, rec, http.StatusAccepted, "")
	if res := decode(t, rec); res["complete"] != false || res["offset"] != float64(6) {
		t.Fatalf("unexpected partial answer: %v", res)
	}
	c.mustNotExist("big/blob.bin")

	status := decode(t, c.do(http.MethodGet, "/api/fs/upload/status?upload_id="+id, nil, nil))
	if status["offset"] != float64(6) || status["expected_size"] != float64(len(full)) {
		t.Fatalf("unexpected status: %v", status)
	}

	// A chunk at the wrong offset is refused and changes nothing.
	expectCode(t, c.chunk(id, 5, full[6:10], nil), http.StatusConflict, "offset_mismatch")

	rec = c.chunk(id, 6, full[6:10], nil)
	expectCode(t, rec, http.StatusAccepted, "")
	if decode(t, rec)["offset"] != float64(10) {
		t.Fatalf("unexpected partial answer: %s", rec.Body.String())
	}

	rec = c.chunk(id, 10, full[10:], nil)
	expectCode(t, rec, http.StatusOK, "")
	res := decode(t, rec)
	if res["complete"] != true || res["sha256"] != sha(full) || res["bytes"] != float64(len(full)) {
		t.Fatalf("unexpected final answer: %v", res)
	}
	c.mustContain("big/blob.bin", full)
	c.spoolEmpty()
	expectCode(t, c.do(http.MethodGet, "/api/fs/upload/status?upload_id="+id, nil, nil), http.StatusNotFound, "upload_not_found")
}

func TestResumableUploadWithWrongChecksumIsDropped(t *testing.T) {
	c := newIntegrityClient(t)
	full := []byte("0123456789")
	id := "badsum-1"

	rec := c.upload([][2]string{{"path", "/big"}}, "blob.bin", full[:4], map[string]string{
		"Upload-ID": id, "Upload-Length": "10", "X-Checksum-Sha256": sha([]byte("different bytes")),
	})
	expectCode(t, rec, http.StatusAccepted, "")

	expectCode(t, c.chunk(id, 4, full[4:], nil), http.StatusUnprocessableEntity, "checksum_mismatch")
	c.mustNotExist("big/blob.bin")
	c.spoolEmpty()
	expectCode(t, c.do(http.MethodGet, "/api/fs/upload/status?upload_id="+id, nil, nil), http.StatusNotFound, "upload_not_found")
}

func TestResumableUploadLongerThanDeclaredIsDropped(t *testing.T) {
	c := newIntegrityClient(t)
	id := "toolong-1"

	rec := c.upload([][2]string{{"path", "/big"}}, "blob.bin", []byte("0123"), map[string]string{
		"Upload-ID": id, "Upload-Length": "6",
	})
	expectCode(t, rec, http.StatusAccepted, "")
	expectCode(t, c.chunk(id, 4, []byte("456789"), nil), http.StatusUnprocessableEntity, "size_mismatch")
	c.mustNotExist("big/blob.bin")
	c.spoolEmpty()
}

func TestResumableUploadRejectsContradictingDeclaration(t *testing.T) {
	c := newIntegrityClient(t)
	id := "contra-1"

	rec := c.upload([][2]string{{"path", "/big"}}, "blob.bin", []byte("0123"), map[string]string{
		"Upload-ID": id, "Upload-Length": "10",
	})
	expectCode(t, rec, http.StatusAccepted, "")
	expectCode(t, c.chunk(id, 4, []byte("456789"), map[string]string{"Upload-Length": "99"}), http.StatusConflict, "declared_mismatch")
}

// Clients that declare nothing keep working: a request that ends cleanly
// completes the upload.
func TestResumableUploadWithoutDeclarationCommitsAtOnce(t *testing.T) {
	c := newIntegrityClient(t)
	data := []byte("legacy client")

	rec := c.upload([][2]string{{"path", "/big"}}, "legacy.txt", data, map[string]string{"Upload-ID": "legacy-1"})
	expectCode(t, rec, http.StatusOK, "")
	c.mustContain("big/legacy.txt", data)
	c.spoolEmpty()
}

// brokenBody delivers the first n bytes of a body and then fails the way a
// dropped connection does.
type brokenBody struct {
	data []byte
	n    int
	pos  int
}

func (b *brokenBody) Read(p []byte) (int, error) {
	if b.pos >= b.n {
		return 0, io.ErrUnexpectedEOF
	}
	end := min(b.pos+len(p), b.n)
	n := copy(p, b.data[b.pos:end])
	b.pos += n
	return n, nil
}

func TestInterruptedUploadResumesFromServerOffset(t *testing.T) {
	c := newIntegrityClient(t)
	full := bytes.Repeat([]byte("0123456789"), 400)
	id := "dropped-1"

	body, ctype := multipartUpload(t, [][2]string{{"path", "/big"}}, "blob.bin", full)
	raw := body.Bytes()
	rec := c.do(http.MethodPost, "/api/fs/upload", &brokenBody{data: raw, n: len(raw) / 2}, map[string]string{
		"Content-Type": ctype, "Upload-ID": id, "Upload-Length": strconv.Itoa(len(full)),
		"X-Checksum-Sha256": sha(full),
	})
	_ = rec // the connection is gone, nobody reads the answer
	c.mustNotExist("big/blob.bin")

	status := decode(t, c.do(http.MethodGet, "/api/fs/upload/status?upload_id="+id, nil, nil))
	offset := int(status["offset"].(float64))
	if offset <= 0 || offset >= len(full) {
		t.Fatalf("server kept %d of %d bytes, want a partial upload", offset, len(full))
	}

	rec = c.chunk(id, offset, full[offset:], nil)
	expectCode(t, rec, http.StatusOK, "")
	c.mustContain("big/blob.bin", full)
	c.spoolEmpty()
}

func TestRawDownloadCarriesRecordedDigest(t *testing.T) {
	c := newIntegrityClient(t)
	data := []byte("downloadable content")
	expectCode(t, c.upload([][2]string{{"path", "/docs"}}, "d.txt", data, map[string]string{"X-Checksum-Sha256": sha(data)}), http.StatusOK, "")

	rec := c.do(http.MethodGet, "/files/docs/d.txt", nil, map[string]string{"Range": "bytes=2-5"})
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("want 206, got %d", rec.Code)
	}
	if got := rec.Header().Get("X-Checksum-Sha256"); got == "" {
		t.Skip("filesystem keeps no extended attributes, so no checksum is recorded")
	} else if got != sha(data) {
		t.Fatalf("X-Checksum-Sha256 = %s, want %s", got, sha(data))
	}
	raw, _ := hex.DecodeString(sha(data))
	if got := rec.Header().Get("Repr-Digest"); !strings.HasPrefix(got, "sha-256=:") || !strings.HasSuffix(got, ":") || len(got) < len(raw) {
		t.Fatalf("Repr-Digest = %q", got)
	}
}

func TestChecksumEndpoint(t *testing.T) {
	c := newIntegrityClient(t)
	data := []byte("some stored file")
	if err := os.WriteFile(filepath.Join(c.root, "stored.txt"), data, 0644); err != nil {
		t.Fatal(err)
	}

	res := decode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/stored.txt", nil, nil))
	if res["sha256"] != sha(data) || res["algorithm"] != "sha256" || res["size_bytes"] != float64(len(data)) {
		t.Fatalf("unexpected checksum answer: %v", res)
	}

	// The file changes behind the server's back: the recorded checksum no
	// longer applies and the new content is hashed.
	changed := []byte("some stored FILE, longer")
	if err := os.WriteFile(filepath.Join(c.root, "stored.txt"), changed, 0644); err != nil {
		t.Fatal(err)
	}
	res = decode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/stored.txt", nil, nil))
	if res["sha256"] != sha(changed) || res["cached"] != false {
		t.Fatalf("stale checksum served: %v", res)
	}

	expectCode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/", nil, nil), http.StatusBadRequest, "")
	expectCode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/missing.txt", nil, nil), http.StatusNotFound, "not_found")
	expectCode(t, c.do(http.MethodGet, "/api/fs/checksum", nil, nil), http.StatusBadRequest, "")
	expectCode(t, c.do(http.MethodGet, "/api/fs/checksum?path=/../../etc/passwd", nil, nil), http.StatusBadRequest, "")
}

func TestContentSaveLeavesNoTempFiles(t *testing.T) {
	c := newIntegrityClient(t)
	if err := os.WriteFile(filepath.Join(c.root, "note.txt"), []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	rec := c.do(http.MethodPost, "/api/fs/content", strings.NewReader(`{"path":"/note.txt","content":"new text"}`),
		map[string]string{"Content-Type": "application/json"})
	expectCode(t, rec, http.StatusOK, "")
	c.mustContain("note.txt", []byte("new text"))

	entries, _ := os.ReadDir(c.root)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".cv-write-") || strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("save left %s behind", e.Name())
		}
	}
}

func TestPingAdvertisesIntegrityFeatures(t *testing.T) {
	c := newIntegrityClient(t)
	res := decode(t, c.do(http.MethodGet, "/api/ping", nil, nil))
	got := map[string]bool{}
	for _, f := range res["features"].([]any) {
		got[f.(string)] = true
	}
	for _, want := range []string{"upload-length", "upload-checksum", "download-digest", "checksum-endpoint", "durable-writes"} {
		if !got[want] {
			t.Errorf("ping does not advertise %q: %v", want, res["features"])
		}
	}
}

// multipartTrailing builds an upload whose checksum field comes after the file
// part, as a client that hashes while it streams has to send it.
func multipartTrailing(t *testing.T, filename string, data []byte, trailing [][2]string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("path", "/trail")
	part, err := mw.CreateFormFile("files", filename)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(data)
	for _, f := range trailing {
		_ = mw.WriteField(f[0], f[1])
	}
	_ = mw.Close()
	return &buf, mw.FormDataContentType()
}

func TestChecksumFieldAfterFilePartIsVerified(t *testing.T) {
	c := newIntegrityClient(t)
	data := []byte("hashed while streaming")

	body, ctype := multipartTrailing(t, "t.txt", data, [][2]string{{"sha256", sha(data)}})
	expectCode(t, c.do(http.MethodPost, "/api/fs/upload", body, map[string]string{"Content-Type": ctype}), http.StatusOK, "")
	c.mustContain("trail/t.txt", data)

	body, ctype = multipartTrailing(t, "u.txt", data, [][2]string{{"sha256", sha([]byte("nope"))}})
	expectCode(t, c.do(http.MethodPost, "/api/fs/upload", body, map[string]string{"Content-Type": ctype}), http.StatusUnprocessableEntity, "checksum_mismatch")
	c.mustNotExist("trail/u.txt")

	// Inside a resumable session too.
	body, ctype = multipartTrailing(t, "v.txt", data, [][2]string{{"sha256", sha([]byte("nope"))}})
	rec := c.do(http.MethodPost, "/api/fs/upload", body, map[string]string{"Content-Type": ctype, "Upload-ID": "trail-1"})
	expectCode(t, rec, http.StatusUnprocessableEntity, "checksum_mismatch")
	c.mustNotExist("trail/v.txt")
	c.spoolEmpty()
}

// A client that hashes while it uploads only knows the checksum at the end, so
// the final chunk may carry it when the session declared only the length.
func TestChecksumMayArriveWithFinalChunk(t *testing.T) {
	c := newIntegrityClient(t)
	full := []byte("0123456789abcdef")
	id := "late-sum-1"

	rec := c.upload([][2]string{{"path", "/late"}}, "x.bin", full[:8], map[string]string{"Upload-ID": id, "Upload-Length": "16"})
	expectCode(t, rec, http.StatusAccepted, "")

	expectCode(t, c.chunk(id, 8, full[8:], map[string]string{"X-Checksum-Sha256": sha([]byte("wrong"))}), http.StatusUnprocessableEntity, "checksum_mismatch")
	c.mustNotExist("late/x.bin")

	// A damaged transfer is dropped; the client starts over and succeeds.
	rec = c.upload([][2]string{{"path", "/late"}}, "x.bin", full[:8], map[string]string{"Upload-ID": id, "Upload-Length": "16"})
	expectCode(t, rec, http.StatusAccepted, "")
	rec = c.chunk(id, 8, full[8:], map[string]string{"X-Checksum-Sha256": sha(full)})
	expectCode(t, rec, http.StatusOK, "")
	if decode(t, rec)["sha256"] != sha(full) {
		t.Fatalf("final answer: %s", rec.Body.String())
	}
	c.mustContain("late/x.bin", full)
}

// multipartBody builds a multipart body with whatever build writes.
func multipartBody(t *testing.T, build func(mw *multipart.Writer)) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	build(mw)
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf, mw.FormDataContentType()
}

// multipartChunk is a continuation chunk the way VaultDrive sends it: a
// multipart body with one files part, posted to /api/fs/upload/resume.
func (c *integrityClient) multipartChunk(id string, offset int, data []byte, trailing [][2]string) *httptest.ResponseRecorder {
	c.t.Helper()
	body, ctype := multipartBody(c.t, func(mw *multipart.Writer) {
		_ = mw.WriteField("path", "/big")
		part, _ := mw.CreateFormFile("files", "blob.bin")
		_, _ = part.Write(data)
		for _, f := range trailing {
			_ = mw.WriteField(f[0], f[1])
		}
	})
	return c.do(http.MethodPost, "/api/fs/upload/resume", body, map[string]string{
		"Content-Type": ctype, "Upload-ID": id, "Upload-Offset": strconv.Itoa(offset),
	})
}

// Regression: the resume handler used to copy the request body as it was, so a
// multipart continuation published a file with the multipart framing inside it
// and answered 200.
func TestResumeAcceptsMultipartChunkLikeVaultDrive(t *testing.T) {
	c := newIntegrityClient(t)
	full := bytes.Repeat([]byte("0123456789"), 400)
	id := "vd-1"

	body, ctype := multipartUpload(t, [][2]string{{"path", "/big"}}, "blob.bin", full)
	raw := body.Bytes()
	c.do(http.MethodPost, "/api/fs/upload/resume", &brokenBody{data: raw, n: len(raw) / 2},
		map[string]string{"Content-Type": ctype, "Upload-ID": id})

	offset := int(decode(t, c.do(http.MethodGet, "/api/fs/upload/status?upload_id="+id, nil, nil))["offset"].(float64))
	if offset <= 0 || offset >= len(full) {
		t.Fatalf("server kept %d of %d bytes, want a partial upload", offset, len(full))
	}

	expectCode(t, c.multipartChunk(id, offset, full[offset:], nil), http.StatusOK, "")
	c.mustContain("big/blob.bin", full)
	c.spoolEmpty()
}

func TestMultipartChunkWithDeclaredLengthAndLateChecksum(t *testing.T) {
	c := newIntegrityClient(t)
	full := []byte("0123456789abcdef")
	id := "mp-late-1"

	rec := c.upload([][2]string{{"path", "/big"}}, "blob.bin", full[:6], map[string]string{"Upload-ID": id, "Upload-Length": "16"})
	expectCode(t, rec, http.StatusAccepted, "")

	// A multipart chunk that stops short is just another chunk.
	rec = c.multipartChunk(id, 6, full[6:10], nil)
	expectCode(t, rec, http.StatusAccepted, "")
	if decode(t, rec)["offset"] != float64(10) {
		t.Fatalf("unexpected partial answer: %s", rec.Body.String())
	}

	// The last chunk carries the checksum after its file part.
	expectCode(t, c.multipartChunk(id, 10, full[10:], [][2]string{{"sha256", sha([]byte("wrong"))}}), http.StatusUnprocessableEntity, "checksum_mismatch")
	c.mustNotExist("big/blob.bin")

	rec = c.upload([][2]string{{"path", "/big"}}, "blob.bin", full[:6], map[string]string{"Upload-ID": id, "Upload-Length": "16"})
	expectCode(t, rec, http.StatusAccepted, "")
	rec = c.multipartChunk(id, 6, full[6:], [][2]string{{"sha256", sha(full)}})
	expectCode(t, rec, http.StatusOK, "")
	if decode(t, rec)["sha256"] != sha(full) {
		t.Fatalf("final answer: %s", rec.Body.String())
	}
	c.mustContain("big/blob.bin", full)
}

// A multipart continuation that dies mid-body keeps what arrived, like a raw one.
func TestInterruptedMultipartChunkKeepsSession(t *testing.T) {
	c := newIntegrityClient(t)
	full := bytes.Repeat([]byte("0123456789"), 400)
	id := "mp-cut-1"

	rec := c.upload([][2]string{{"path", "/big"}}, "blob.bin", full[:500], map[string]string{"Upload-ID": id, "Upload-Length": strconv.Itoa(len(full))})
	expectCode(t, rec, http.StatusAccepted, "")

	body, ctype := multipartBody(t, func(mw *multipart.Writer) {
		part, _ := mw.CreateFormFile("files", "blob.bin")
		_, _ = part.Write(full[500:])
	})
	raw := body.Bytes()
	c.do(http.MethodPost, "/api/fs/upload/resume", &brokenBody{data: raw, n: len(raw) / 2}, map[string]string{
		"Content-Type": ctype, "Upload-ID": id, "Upload-Offset": "500",
	})

	offset := int(decode(t, c.do(http.MethodGet, "/api/fs/upload/status?upload_id="+id, nil, nil))["offset"].(float64))
	if offset <= 500 || offset >= len(full) {
		t.Fatalf("offset after the cut = %d, want between 500 and %d", offset, len(full))
	}
	expectCode(t, c.chunk(id, offset, full[offset:], nil), http.StatusOK, "")
	c.mustContain("big/blob.bin", full)
}

func TestMultipartChunkWithoutUsableFileIsRefused(t *testing.T) {
	c := newIntegrityClient(t)
	for name, build := range map[string]func(mw *multipart.Writer){
		"no file part": func(mw *multipart.Writer) { _ = mw.WriteField("path", "/big") },
		"two file parts": func(mw *multipart.Writer) {
			for _, n := range []string{"a", "b"} {
				part, _ := mw.CreateFormFile("files", n)
				_, _ = part.Write([]byte("data"))
			}
		},
	} {
		id := "mp-bad-" + strings.ReplaceAll(name, " ", "-")
		expectCode(t, c.upload([][2]string{{"path", "/big"}}, "blob.bin", []byte("0123"), map[string]string{"Upload-ID": id, "Upload-Length": "10"}), http.StatusAccepted, "")
		body, ctype := multipartBody(t, build)
		rec := c.do(http.MethodPost, "/api/fs/upload/resume", body, map[string]string{
			"Content-Type": ctype, "Upload-ID": id, "Upload-Offset": "4",
		})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: want 400, got %d: %s", name, rec.Code, rec.Body.String())
		}
		c.mustNotExist("big/blob.bin")
	}
	c.spoolEmpty()
}

func TestPingAdvertisesMultipartResume(t *testing.T) {
	c := newIntegrityClient(t)
	res := decode(t, c.do(http.MethodGet, "/api/ping", nil, nil))
	for _, f := range res["features"].([]any) {
		if f == "resume-multipart" {
			return
		}
	}
	t.Fatalf("ping does not advertise resume-multipart: %v", res["features"])
}
