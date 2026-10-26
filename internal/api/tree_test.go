package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cloudvault/internal/storage"
)

func (e *feedEnv) seedTree() {
	e.t.Helper()
	for rel, content := range map[string]string{
		"a/1.txt": "one", "a/b/x.txt": "xx", "a/c.txt": "c", "a.txt": "top", "z/q.txt": "q",
	} {
		full := filepath.Join(e.root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			e.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0644); err != nil {
			e.t.Fatal(err)
		}
	}
}

func treePathsOf(t *testing.T, body string) []string {
	t.Helper()
	var items []storage.TreeEntry
	if err := json.Unmarshal([]byte(body), &items); err != nil {
		t.Fatalf("not a tree: %v: %s", err, body)
	}
	var out []string
	for _, it := range items {
		out = append(out, it.Path)
	}
	return out
}

func TestTree_PagesThroughHTTPWithCursorAndJournalPosition(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.seedTree()
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"latest.txt","type":"file"}`) // seq 1

	want := []string{"/a", "/a/1.txt", "/a/b", "/a/b/x.txt", "/a/c.txt", "/a.txt", "/latest.txt", "/z", "/z/q.txt"}
	var got []string
	cursor := ""
	for page := 0; page < 20; page++ {
		target := "/api/fs/tree?limit=4"
		if cursor != "" {
			target += "&cursor=" + cursor
		}
		rec := e.ok("GET", target, "")
		if ep, seq := position(t, rec.Header()); len(ep) != 32 || seq != 1 {
			t.Fatalf("journal position %s/%d", ep, seq)
		}
		paths := treePathsOf(t, rec.Body.String())
		if len(paths) > 4 {
			t.Fatalf("page of %d with limit=4", len(paths))
		}
		got = append(got, paths...)
		if cursor = rec.Header().Get("X-Next-Cursor"); cursor == "" {
			break
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("pages = %v, want %v", got, want)
	}
	if rec := e.ok("GET", "/api/fs/tree?path=/a", ""); !slices.Equal(treePathsOf(t, rec.Body.String()), []string{"/a/1.txt", "/a/b", "/a/b/x.txt", "/a/c.txt"}) {
		t.Fatalf("subtree: %s", rec.Body.String())
	}
}

func TestTree_RejectsBadInputAndMissingFolders(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.seedTree()
	for _, q := range []string{"?limit=0", "?limit=-1", "?limit=abc"} {
		expectCode(t, e.do("GET", "/api/fs/tree"+q, "", nil), http.StatusBadRequest, "invalid_request")
	}
	expectCode(t, e.do("GET", "/api/fs/tree?path=/nope", "", nil), http.StatusNotFound, "not_found")
	if rec := e.do("GET", "/api/fs/tree?path=/a&cursor=/z", "", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("a cursor outside the folder: HTTP %d", rec.Code)
	}
	if rec := e.do("GET", "/api/fs/tree?path=/../x", "", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("escaping path: HTTP %d", rec.Code)
	}
	// limit is capped, not refused
	if rec := e.do("GET", "/api/fs/tree?limit=999999", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("a big limit: HTTP %d", rec.Code)
	}
	// no host path in errors
	if rec := e.do("GET", "/api/fs/tree?path=/nope", "", nil); strings.Contains(rec.Body.String(), e.root) {
		t.Fatalf("error leaks the host path: %s", rec.Body.String())
	}
}

func TestStat_AnswersManyPathsInOneRequest(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.seedTree()
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"mark.txt","type":"file"}`) // seq 1

	rec := e.ok("POST", "/api/fs/stat", `{"paths":["/a.txt","/a","/nope.txt","/a/b/x.txt","/../etc/passwd","/"]}`)
	if ep, seq := position(t, rec.Header()); len(ep) != 32 || seq != 1 {
		t.Fatalf("journal position %s/%d", ep, seq)
	}
	var res struct {
		Results []struct {
			Path   string
			Exists bool
			Error  string
			Entry  *storage.FileInfo
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Results) != 6 {
		t.Fatalf("%d results: %s", len(res.Results), rec.Body.String())
	}
	r := res.Results
	if !r[0].Exists || r[0].Entry == nil || r[0].Entry.Size != 3 || r[0].Entry.IsDir || r[0].Entry.ETag == "" || r[0].Path != "/a.txt" {
		t.Errorf("file: %+v", r[0])
	}
	if !r[1].Exists || !r[1].Entry.IsDir || r[1].Entry.DirETag == "" {
		t.Errorf("folder: %+v", r[1])
	}
	if r[2].Exists || r[2].Entry != nil || r[2].Error != "" {
		t.Errorf("missing: %+v", r[2])
	}
	if !r[3].Exists || r[3].Entry.Path != "/a/b/x.txt" {
		t.Errorf("deep file: %+v", r[3])
	}
	if r[4].Exists || r[4].Error != "invalid_path" {
		t.Errorf("escaping path: %+v", r[4])
	}
	if !r[5].Exists || !r[5].Entry.IsDir {
		t.Errorf("root: %+v", r[5])
	}
	// the entry is the one a listing shows
	list := decodeList(t, e.ok("GET", "/api/fs/list?path=/", "").Body.String())
	for _, it := range list {
		if it.Name == "a.txt" && (it.ETag != r[0].Entry.ETag || it.ModifiedAt != r[0].Entry.ModifiedAt) {
			t.Errorf("stat entry %+v differs from the listing's %+v", r[0].Entry, it)
		}
	}
}

func decodeList(t *testing.T, body string) []storage.FileInfo {
	t.Helper()
	var items []storage.FileInfo
	if err := json.Unmarshal([]byte(body), &items); err != nil {
		t.Fatal(err)
	}
	return items
}

func TestStat_LimitsAndBadRequests(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	paths := func(n int) string {
		var parts []string
		for i := 0; i < n; i++ {
			parts = append(parts, fmt.Sprintf("%q", fmt.Sprintf("/p%d", i)))
		}
		return `{"paths":[` + strings.Join(parts, ",") + `]}`
	}
	if rec := e.do("POST", "/api/fs/stat", paths(200), nil); rec.Code != http.StatusOK {
		t.Fatalf("200 paths: HTTP %d", rec.Code)
	}
	expectCode(t, e.do("POST", "/api/fs/stat", paths(201), nil), http.StatusBadRequest, "too_many_paths")
	expectCode(t, e.do("POST", "/api/fs/stat", `{"paths":[]}`, nil), http.StatusBadRequest, "invalid_request")
	expectCode(t, e.do("POST", "/api/fs/stat", `not json`, nil), http.StatusBadRequest, "invalid_request")
	if rec := e.do("GET", "/api/fs/stat", "", nil); rec.Code == http.StatusOK {
		t.Fatalf("GET /api/fs/stat answered 200")
	}
}
