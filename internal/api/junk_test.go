package api_test

import (
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"cloudvault/internal/storage/junk"
)

// withJunkFilter turns the ignore_os_junk setting on for one test.
func withJunkFilter(t *testing.T, on bool) {
	t.Helper()
	junk.SetIgnoreOSJunk(on)
	t.Cleanup(func() { junk.SetIgnoreOSJunk(false) })
}

func stringsOf(t *testing.T, v any) []string {
	t.Helper()
	list, ok := v.([]any)
	if !ok {
		t.Fatalf("not a list: %#v", v)
	}
	out := []string{}
	for _, x := range list {
		out = append(out, x.(string))
	}
	return out
}

// uploadFiles posts several file parts in one request.
func (c *integrityClient) uploadFiles(fields [][2]string, files [][2]string, headers map[string]string) *httptest.ResponseRecorder {
	c.t.Helper()
	body, ctype := multipartBody(c.t, func(mw *multipart.Writer) {
		for _, f := range fields {
			_ = mw.WriteField(f[0], f[1])
		}
		for _, f := range files {
			part, _ := mw.CreateFormFile("files", f[0])
			_, _ = part.Write([]byte(f[1]))
		}
	})
	h := map[string]string{"Content-Type": ctype}
	for k, v := range headers {
		h[k] = v
	}
	return c.do(http.MethodPost, "/api/fs/upload", body, h)
}

func TestUploadedJunkIsDiscardedAndReportedWhenFilterIsOn(t *testing.T) {
	c := newIntegrityClient(t)
	withJunkFilter(t, true)

	// a request with only junk
	rec := c.upload([][2]string{{"path", "/pics"}}, "Thumbs.db", []byte("junk"), nil)
	expectCode(t, rec, http.StatusOK, "")
	res := decode(t, rec)
	if res["success"] != true || len(stringsOf(t, res["uploaded"])) != 0 || !slices.Equal(stringsOf(t, res["skipped"]), []string{"Thumbs.db"}) {
		t.Fatalf("junk-only answer: %s", rec.Body.String())
	}
	c.mustNotExist("pics/Thumbs.db")

	// real files next to junk: the real ones are stored, the junk is named as skipped
	rec = c.uploadFiles([][2]string{{"path", "/pics"}}, [][2]string{
		{"holiday.jpg", "photo"}, {".DS_Store", "x"}, {"._holiday.jpg", "x"}, {"THUMBS.DB", "x"},
	}, nil)
	expectCode(t, rec, http.StatusOK, "")
	res = decode(t, rec)
	if got := stringsOf(t, res["uploaded"]); !slices.Equal(got, []string{"holiday.jpg"}) {
		t.Fatalf("uploaded = %v, want only holiday.jpg: %s", got, rec.Body.String())
	}
	if got := stringsOf(t, res["skipped"]); !slices.Equal(got, []string{".DS_Store", "._holiday.jpg", "THUMBS.DB"}) {
		t.Fatalf("skipped = %v: %s", got, rec.Body.String())
	}
	c.mustContain("pics/holiday.jpg", []byte("photo"))
	for _, name := range []string{".DS_Store", "._holiday.jpg", "THUMBS.DB"} {
		c.mustNotExist("pics/" + name)
	}
	c.spoolEmpty()
}

func TestResumableUploadOfJunkIsSkippedWithoutSession(t *testing.T) {
	c := newIntegrityClient(t)
	withJunkFilter(t, true)

	id := "junk-session-1"
	rec := c.upload([][2]string{{"path", "/pics"}}, ".DS_Store", []byte("0123"), map[string]string{"Upload-ID": id, "Upload-Length": "10"})
	expectCode(t, rec, http.StatusOK, "")
	res := decode(t, rec)
	if res["complete"] != true || !slices.Equal(stringsOf(t, res["skipped"]), []string{".DS_Store"}) {
		t.Fatalf("answer: %s", rec.Body.String())
	}
	expectCode(t, c.do(http.MethodGet, "/api/fs/upload/status?upload_id="+id, nil, nil), http.StatusNotFound, "upload_not_found")
	c.spoolEmpty()
}

// A session started while the filter was off, continued after it was switched on.
func TestResumeOfJunkNamedSessionIsSkippedWhenFilterTurnsOn(t *testing.T) {
	c := newIntegrityClient(t)
	withJunkFilter(t, false)

	id := "junk-session-2"
	expectCode(t, c.upload([][2]string{{"path", "/pics"}}, "Thumbs.db", []byte("0123"), map[string]string{"Upload-ID": id, "Upload-Length": "10"}), http.StatusAccepted, "")

	junk.SetIgnoreOSJunk(true)
	rec := c.chunk(id, 4, []byte("456789"), nil)
	expectCode(t, rec, http.StatusOK, "")
	if !slices.Equal(stringsOf(t, decode(t, rec)["skipped"]), []string{"Thumbs.db"}) {
		t.Fatalf("answer: %s", rec.Body.String())
	}
	c.mustNotExist("pics/Thumbs.db")
	c.spoolEmpty()
	expectCode(t, c.do(http.MethodGet, "/api/fs/upload/status?upload_id="+id, nil, nil), http.StatusNotFound, "upload_not_found")
}

func TestJunkIsStoredNormallyWhenFilterIsOff(t *testing.T) {
	c := newIntegrityClient(t)
	withJunkFilter(t, false)

	rec := c.upload([][2]string{{"path", "/pics"}}, "Thumbs.db", []byte("junk"), nil)
	expectCode(t, rec, http.StatusOK, "")
	if got := stringsOf(t, decode(t, rec)["uploaded"]); !slices.Equal(got, []string{"Thumbs.db"}) {
		t.Fatalf("uploaded = %v", got)
	}
	c.mustContain("pics/Thumbs.db", []byte("junk"))
}

// conflict=skip names the file it left alone, as the docs say.
func TestConflictSkipIsReported(t *testing.T) {
	c := newIntegrityClient(t)
	expectCode(t, c.upload([][2]string{{"path", "/docs"}}, "keep.txt", []byte("original"), nil), http.StatusOK, "")

	rec := c.upload([][2]string{{"path", "/docs"}, {"conflict", "skip"}}, "keep.txt", []byte("new"), nil)
	expectCode(t, rec, http.StatusOK, "")
	res := decode(t, rec)
	if !slices.Equal(stringsOf(t, res["skipped"]), []string{"keep.txt"}) || len(stringsOf(t, res["uploaded"])) != 0 {
		t.Fatalf("answer: %s", rec.Body.String())
	}
	c.mustContain("docs/keep.txt", []byte("original"))
	c.spoolEmpty()
}

func TestUploadAnswerAlwaysHasASkippedList(t *testing.T) {
	c := newIntegrityClient(t)
	rec := c.upload([][2]string{{"path", "/docs"}}, "a.txt", []byte("x"), nil)
	res := decode(t, rec)
	list, ok := res["skipped"].([]any)
	if !ok || len(list) != 0 {
		t.Fatalf("skipped = %#v, want an empty list: %s", res["skipped"], rec.Body.String())
	}
}

func TestPingAnnouncesJunkFilterOnlyWhileItIsOn(t *testing.T) {
	c := newIntegrityClient(t)
	has := func() bool {
		return slices.Contains(stringsOf(t, pingResponse(t, c)["features"]), "os-junk-filter")
	}
	withJunkFilter(t, false)
	if has() {
		t.Fatal("os-junk-filter announced while ignore_os_junk is off")
	}
	junk.SetIgnoreOSJunk(true)
	if !has() {
		t.Fatal("os-junk-filter not announced while ignore_os_junk is on")
	}
}
