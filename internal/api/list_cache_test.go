package api_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/storage"
)

// age gives folders an old modification time, outside the API, so the listing
// cache will take them (it does not cache folders changed a moment ago).
func (e *feedEnv) age(rels ...string) {
	e.t.Helper()
	old := time.Now().Add(-time.Hour)
	for _, rel := range rels {
		if err := os.Chtimes(filepath.Join(e.root, rel), old, old); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *feedEnv) list(query string, inm string) *httpResult {
	e.t.Helper()
	h := map[string]string{}
	if inm != "" {
		h["If-None-Match"] = inm
	}
	rec := e.do(http.MethodGet, "/api/fs/list"+query, "", h)
	return &httpResult{code: rec.Code, etag: rec.Header().Get("ETag"), next: rec.Header().Get("X-Next-Cursor"),
		epoch: rec.Header().Get("X-CloudVault-Epoch"), seq: rec.Header().Get("X-CloudVault-Seq"), body: rec.Body.String()}
}

type httpResult struct {
	code                   int
	etag, next, epoch, seq string
	body                   string
}

// fresh is the ETag ListDir computes right now, ignoring the cache.
func (e *feedEnv) fresh(rel string, itemCount bool, cursor string, limit int) string {
	e.t.Helper()
	_, _, etag, err := e.store.ListDir(rel, itemCount, cursor, limit)
	if err != nil {
		e.t.Fatal(err)
	}
	return etag
}

func TestCheapListing_NothingChangedMeansNoDirectoryRead(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/mkdir", `{"path":"/docs"}`)
	for _, n := range []string{"a.txt", "b.txt", "c.txt"} {
		e.ok("POST", "/api/fs/new", `{"path":"/docs","name":"`+n+`","type":"file","content":"x"}`)
	}
	e.age("docs", "")

	first := e.list("?path=/docs", "")
	if first.code != 200 || first.etag == "" || first.etag != e.fresh("/docs", false, "", 0) {
		t.Fatalf("first list: %+v", first)
	}
	reads := e.store.ListDirReads()

	for i := 0; i < 3; i++ {
		again := e.list("?path=/docs", first.etag)
		if again.code != http.StatusNotModified || again.etag != first.etag || again.body != "" {
			t.Fatalf("repeat %d: %+v", i, again)
		}
		if again.epoch == "" || again.seq == "" {
			t.Fatalf("304 without the journal position: %+v", again)
		}
	}
	if got := e.store.ListDirReads(); got != reads {
		t.Fatalf("the directory was read %d more time(s) for answers that had not changed", got-reads)
	}

	// another tag is not matched by the cache: the full listing is sent
	if other := e.list("?path=/docs", `"something-else"`); other.code != 200 || other.etag != first.etag {
		t.Fatalf("other tag: %+v", other)
	}
}

func TestCheapListing_EveryKindOfChangeBringsBackTheFullAnswer(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/mkdir", `{"path":"/docs"}`)
	e.ok("POST", "/api/fs/mkdir", `{"path":"/docs/sub"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/docs","name":"keep.txt","type":"file","content":"k"}`)

	// prime caches the listing as it is now and returns its ETag
	prime := func() string {
		t.Helper()
		e.age("docs/sub", "docs", "")
		r := e.list("?path=/docs", "")
		if r.code != 200 {
			t.Fatalf("prime: %+v", r)
		}
		if cached := e.list("?path=/docs", r.etag); cached.code != http.StatusNotModified {
			t.Fatalf("not cached after priming: %+v", cached)
		}
		return r.etag
	}
	expectChanged := func(name, old string) {
		t.Helper()
		r := e.list("?path=/docs", old)
		if r.code != 200 {
			t.Fatalf("%s: HTTP %d, want the full listing (the old ETag must not match any more)", name, r.code)
		}
		if r.etag == old {
			t.Fatalf("%s: ETag did not change", name)
		}
		if r.etag != e.fresh("/docs", false, "", 0) {
			t.Fatalf("%s: ETag %s differs from the computed one", name, r.etag)
		}
	}

	// every step starts from a listing the cache holds, changes something,
	// and expects the old ETag not to be answered with 304 any more
	step := func(name string, do func()) {
		t.Helper()
		old := prime()
		do()
		expectChanged(name, old)
	}
	step("upload", func() {
		body, ctype := multipartUpload(t, [][2]string{{"path", "/docs"}}, "up.bin", []byte("data"))
		if rec := e.do("POST", "/api/fs/upload", body.String(), map[string]string{"Content-Type": ctype}); rec.Code != 200 {
			t.Fatalf("upload: %d", rec.Code)
		}
	})
	step("rename", func() { e.ok("POST", "/api/fs/rename", `{"src":"/docs/keep.txt","dest":"/docs/kept.txt"}`) })
	step("save", func() { e.ok("POST", "/api/fs/content", `{"path":"/docs/kept.txt","content":"a longer text"}`) })
	step("touch", func() { e.ok("POST", "/api/fs/touch", `{"path":"/docs/kept.txt","mtime_ms":1600000000000}`) })
	// one level down: the subfolder's own entry in this listing changes
	step("a change inside a subfolder", func() {
		e.ok("POST", "/api/fs/new", `{"path":"/docs/sub","name":"deep.txt","type":"file"}`)
	})
	step("move out", func() { e.ok("POST", "/api/fs/cut", `{"src":"/docs/up.bin","dest":"/docs/sub"}`) })
	step("copy in", func() { e.ok("POST", "/api/fs/copy", `{"src":"/docs/sub/up.bin","dest":"/docs"}`) })
	step("trash", func() { e.ok("POST", "/api/fs/trash", `{"path":"/docs/up.bin"}`) })
	step("delete", func() { e.ok("POST", "/api/fs/permanent", `{"path":"/docs/kept.txt"}`) })
}

func TestCheapListing_ChangesMadeOutsideTheAPIAreNotMasked(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/mkdir", `{"path":"/docs"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/docs","name":"a.txt","type":"file"}`)
	e.age("docs", "")
	r := e.list("?path=/docs", "")
	if cached := e.list("?path=/docs", r.etag); cached.code != http.StatusNotModified {
		t.Fatalf("not cached: %+v", cached)
	}

	// a file dropped into the folder on the machine itself: no event, but the
	// folder's own time moved, which the cached answer is checked against
	if err := os.WriteFile(filepath.Join(e.root, "docs", "dropped.txt"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	after := e.list("?path=/docs", r.etag)
	if after.code != 200 || !strings.Contains(after.body, "dropped.txt") || after.etag == r.etag {
		t.Fatalf("an out-of-band file was masked by the cache: %+v", after)
	}
}

func TestCheapListing_PagesAreCachedSeparately(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/mkdir", `{"path":"/docs"}`)
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		e.ok("POST", "/api/fs/new", `{"path":"/docs","name":"`+n+`","type":"file"}`)
	}
	e.age("docs", "")

	all := e.list("?path=/docs", "")
	page1 := e.list("?path=/docs&limit=2", "")
	page2 := e.list("?path=/docs&limit=2&cursor="+page1.next, "")
	counted := e.list("?path=/docs&item_count=1", "")
	if page1.next != "b" || page1.etag == all.etag || page2.etag == page1.etag {
		t.Fatalf("pages do not look distinct: all %s, page1 %+v, page2 %+v", all.etag, page1, page2)
	}
	reads := e.store.ListDirReads()
	for name, tc := range map[string]struct{ query, etag, next string }{
		"all":     {"?path=/docs", all.etag, ""},
		"page 1":  {"?path=/docs&limit=2", page1.etag, "b"},
		"page 2":  {"?path=/docs&limit=2&cursor=" + page1.next, page2.etag, page2.next},
		"counted": {"?path=/docs&item_count=1", counted.etag, ""},
	} {
		r := e.list(tc.query, tc.etag)
		if r.code != http.StatusNotModified || r.etag != tc.etag || r.next != tc.next {
			t.Errorf("%s: %+v, want 304 with %s and next cursor %q", name, r, tc.etag, tc.next)
		}
		if tc.etag != e.fresh("/docs", strings.Contains(tc.query, "item_count"), cursorOf(tc.query), limitOf(tc.query)) {
			t.Errorf("%s: cached ETag differs from the computed one", name)
		}
	}
	reads2 := e.store.ListDirReads()
	// e.fresh above reads on purpose (4 times); the 304s themselves read nothing
	if reads2-reads != 4 {
		t.Fatalf("directory reads while checking: %d, want exactly the 4 explicit ones", reads2-reads)
	}
}

func cursorOf(q string) string {
	if i := strings.Index(q, "cursor="); i >= 0 {
		return q[i+len("cursor="):]
	}
	return ""
}

func limitOf(q string) int {
	if strings.Contains(q, "limit=2") {
		return 2
	}
	return 0
}
