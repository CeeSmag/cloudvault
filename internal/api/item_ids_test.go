package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"cloudvault/internal/storage"
)

// newIDEnv is a test server whose storage has item IDs on.
func newIDEnv(t *testing.T) *feedEnv {
	t.Helper()
	e := newFeedEnv(t, storage.Options{})
	probe := filepath.Join(e.root, ".probe")
	if err := os.WriteFile(probe, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	xerr := unix.Lsetxattr(probe, "user.cloudvault.probe", []byte("x"), 0)
	_ = os.Remove(probe)
	if xerr != nil {
		t.Skipf("this file system has no user extended attributes: %v", xerr)
	}
	if err := e.store.OpenIndex(storage.IndexOptions{Logf: t.Logf}); err != nil {
		t.Fatal(err)
	}
	if err := e.store.WaitIndex(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.store.CloseIndex() })
	return e
}

func (e *feedEnv) json(rec *httptest.ResponseRecorder) map[string]any {
	e.t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		e.t.Fatalf("not JSON: %s", rec.Body.String())
	}
	return m
}

func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }

// idOfPath is the ID the item at rel carries (ItemIDAt), failing if it has none.
func (e *feedEnv) idOfPath(rel string) string {
	e.t.Helper()
	id := e.store.ItemIDAt(rel)
	if id == "" {
		e.t.Fatalf("%s has no id", rel)
	}
	return id
}

func TestItemIDsAPI_PingAnnouncesThemOnlyWhenTheyWork(t *testing.T) {
	off := newFeedEnv(t, storage.Options{})
	res := off.json(off.ok("GET", "/api/ping", ""))
	if _, has := res["vault_id"]; has {
		t.Errorf("vault_id without an index: %v", res)
	}
	feats, _ := res["features"].([]any)
	for _, f := range feats {
		if f == "item-ids" || f == "item-ids-durable" || f == "ops-by-id" || f == "feed-catchup" {
			t.Errorf("feature %v announced without an index", f)
		}
	}

	on := newIDEnv(t)
	res = on.json(on.ok("GET", "/api/ping", ""))
	if str(res, "vault_id") != on.store.VaultID() || str(res, "vault_id") == "" {
		t.Errorf("vault_id = %v, want %s", res["vault_id"], on.store.VaultID())
	}
	var got []string
	for _, f := range res["features"].([]any) {
		got = append(got, f.(string))
	}
	if !slices.Contains(got, "item-ids") || !slices.Contains(got, "item-ids-durable") {
		t.Errorf("features = %v", got)
	}
	if !slices.Contains(got, "ops-by-id") {
		t.Errorf("ops-by-id is not announced with the index: %v", got)
	}
	if !slices.Contains(got, "feed-catchup") {
		t.Errorf("feed-catchup is not announced with the index: %v", got)
	}
}

func TestItemIDsAPI_PingWithoutXattrsIsNotDurable(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	if err := e.store.OpenIndex(storage.IndexOptions{Logf: t.Logf, DisableXattr: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.store.CloseIndex() })
	_ = e.store.WaitIndex()
	res := e.json(e.ok("GET", "/api/ping", ""))
	var got []string
	for _, f := range res["features"].([]any) {
		got = append(got, f.(string))
	}
	if !slices.Contains(got, "item-ids") || slices.Contains(got, "item-ids-durable") {
		t.Errorf("features = %v", got)
	}
	// and the answers still carry ids
	e.ok("POST", "/api/fs/mkdir", `{"path":"/d"}`)
	var items []storage.FileInfo
	if err := json.Unmarshal(e.ok("GET", "/api/fs/list?path=/", "").Body.Bytes(), &items); err != nil || len(items) != 1 || items[0].ID == "" {
		t.Errorf("list = %+v, %v", items, err)
	}
}

func TestItemIDsAPI_AnswersCarryIDsThatMatchTheItems(t *testing.T) {
	e := newIDEnv(t)

	mk := e.json(e.ok("POST", "/api/fs/mkdir", `{"path":"/docs"}`))
	if str(mk, "id") != e.idOfPath("/docs") || str(mk, "parent_id") != e.store.RootID() {
		t.Errorf("mkdir answer: %v", mk)
	}
	item, _ := mk["item"].(map[string]any)
	if str(item, "id") != str(mk, "id") || str(item, "name") != "docs" {
		t.Errorf("mkdir item: %v", mk["item"])
	}
	nw := e.json(e.ok("POST", "/api/fs/new", `{"path":"/docs","name":"a.txt","type":"file","content":"a"}`))
	if str(nw, "id") != e.idOfPath("/docs/a.txt") || str(nw, "parent_id") != e.idOfPath("/docs") {
		t.Errorf("new answer: %v", nw)
	}

	// list, properties, stat, search, tree
	var list []storage.FileInfo
	if err := json.Unmarshal(e.ok("GET", "/api/fs/list?path=/docs", "").Body.Bytes(), &list); err != nil || len(list) != 1 {
		t.Fatal(err, list)
	}
	if list[0].ID != str(nw, "id") || list[0].ParentID != str(nw, "parent_id") {
		t.Errorf("list: %+v", list[0])
	}
	props := e.json(e.ok("GET", "/api/fs/properties?path=/docs/a.txt", ""))
	if str(props, "id") != str(nw, "id") || str(props, "parent_id") != str(nw, "parent_id") {
		t.Errorf("properties: %v", props)
	}
	stat := e.json(e.ok("POST", "/api/fs/stat", `{"paths":["/docs/a.txt","/docs"]}`))
	results := stat["results"].([]any)
	for i, want := range []string{str(nw, "id"), str(mk, "id")} {
		entry := results[i].(map[string]any)["entry"].(map[string]any)
		if str(entry, "id") != want {
			t.Errorf("stat %d: %v", i, entry)
		}
	}
	var found []storage.FileInfo
	if err := json.Unmarshal(e.ok("GET", "/api/fs/search?query=a.txt", "").Body.Bytes(), &found); err != nil || len(found) != 1 || found[0].ID != str(nw, "id") {
		t.Errorf("search: %+v, %v", found, err)
	}
	var tree []storage.TreeEntry
	if err := json.Unmarshal(e.ok("GET", "/api/fs/tree", "").Body.Bytes(), &tree); err != nil || len(tree) != 2 {
		t.Fatal(err, tree)
	}
	if tree[0].ID != str(mk, "id") || tree[1].ID != str(nw, "id") || tree[1].ParentID != str(mk, "id") {
		t.Errorf("tree: %+v", tree)
	}
}

func TestItemIDsAPI_IDsSurviveRenameMoveTrashAndRestore(t *testing.T) {
	e := newIDEnv(t)
	e.ok("POST", "/api/fs/mkdir", `{"path":"/a"}`)
	e.ok("POST", "/api/fs/mkdir", `{"path":"/b"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/a","name":"f.txt","type":"file","content":"f"}`)
	id := e.idOfPath("/a/f.txt")
	idB := e.idOfPath("/b")

	rn := e.json(e.ok("POST", "/api/fs/rename", `{"src":"/a/f.txt","dest":"/a/g.txt"}`))
	if str(rn, "id") != id || str(rn, "parent_id") != e.idOfPath("/a") {
		t.Errorf("rename: %v", rn)
	}
	cut := e.json(e.ok("POST", "/api/fs/cut", `{"src":"/a/g.txt","dest":"/b"}`)) // into a folder
	if str(cut, "id") != id || str(cut, "parent_id") != idB {
		t.Errorf("cut into a folder: %v", cut)
	}
	if e.idOfPath("/b/g.txt") != id {
		t.Errorf("the item at its new place has another id")
	}

	tr := e.json(e.ok("POST", "/api/fs/trash", `{"path":"/b/g.txt"}`))
	trItem := tr["item"].(map[string]any)
	if str(trItem, "item_id") != id {
		t.Errorf("trash item: %v", trItem)
	}
	var trashList []map[string]any
	_ = json.Unmarshal(e.ok("GET", "/api/fs/trash", "").Body.Bytes(), &trashList)
	if len(trashList) != 1 || str(trashList[0], "item_id") != id {
		t.Errorf("trash list: %v", trashList)
	}
	rs := e.json(e.ok("POST", "/api/fs/trash/restore", fmt.Sprintf(`{"id":%q}`, str(trItem, "id"))))
	if str(rs, "restored_id") != id {
		t.Errorf("restore: %v", rs)
	}
	if e.idOfPath("/b/g.txt") != id {
		t.Errorf("restored item has another id")
	}

	// copy: a new id, the original keeps its own
	cp := e.json(e.ok("POST", "/api/fs/copy", `{"src":"/b/g.txt","dest":"/a"}`)) // into a folder
	if str(cp, "id") == "" || str(cp, "id") == id || str(cp, "id") != e.idOfPath("/a/g.txt") || str(cp, "parent_id") != e.idOfPath("/a") {
		t.Errorf("copy: %v", cp)
	}
	if e.idOfPath("/b/g.txt") != id {
		t.Errorf("the original changed its id")
	}

	// the multi forms answer an id per source path
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"m1.txt","type":"file","content":"1"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"m2.txt","type":"file","content":"2"}`)
	m1, m2 := e.idOfPath("/m1.txt"), e.idOfPath("/m2.txt")
	mv := e.json(e.ok("POST", "/api/fs/cut", `{"paths":["/m1.txt","/m2.txt"],"dest":"/a"}`))
	ids, _ := mv["ids"].(map[string]any)
	if str(ids, "/m1.txt") != m1 || str(ids, "/m2.txt") != m2 {
		t.Errorf("cut paths: %v", mv)
	}
	cps := e.json(e.ok("POST", "/api/fs/copy", `{"paths":["/a/m1.txt","/a/m2.txt"],"dest":"/b"}`))
	ids, _ = cps["ids"].(map[string]any)
	if str(ids, "/a/m1.txt") != e.idOfPath("/b/m1.txt") || str(ids, "/a/m1.txt") == m1 {
		t.Errorf("copy paths: %v", cps)
	}

	// permanent delete answers the id it retired
	gone := e.idOfPath("/b/m2.txt")
	del := e.json(e.ok("POST", "/api/fs/trash", `{"path":"/b/m2.txt","permanent":true}`))
	if str(del, "id") != gone {
		t.Errorf("permanent delete: %v", del)
	}
}

func TestItemIDsAPI_BatchResultsCarryTheItemID(t *testing.T) {
	e := newIDEnv(t)
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"x.txt","type":"file","content":"x"}`)
	id := e.idOfPath("/x.txt")
	a, rec := e.batch(`{"ops":[
		{"id":"op1","op":"mkdir","path":"/","name":"made"},
		{"id":"op2","op":"rename","src":"/x.txt","dest":"/y.txt"},
		{"id":"op3","op":"trash","path":"/y.txt"}]}`, nil)
	if rec.Code != http.StatusOK || len(a.Results) != 3 {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body.String())
	}
	var raw struct {
		Results []map[string]any `json:"results"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &raw)
	r := raw.Results
	if str(r[0], "id") != "op1" || str(r[0], "item_id") != e.idOfPath("/made") || str(r[0], "parent_id") != e.store.RootID() {
		t.Errorf("mkdir result: %v", r[0])
	}
	if str(r[1], "id") != "op2" || str(r[1], "item_id") != id {
		t.Errorf("rename result: %v", r[1])
	}
	if str(r[2], "id") != "op3" || str(r[2], "item_id") != id {
		t.Errorf("trash result: %v", r[2])
	}
}

func TestItemIDsAPI_FeedEvents(t *testing.T) {
	e := newIDEnv(t)
	e.ok("POST", "/api/fs/mkdir", `{"path":"/a"}`)
	e.ok("POST", "/api/fs/mkdir", `{"path":"/b"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/a","name":"f.txt","type":"file","content":"f"}`)
	id, idA, idB := e.idOfPath("/a/f.txt"), e.idOfPath("/a"), e.idOfPath("/b")

	_, before := e.store.Journal().State()
	e.ok("POST", "/api/fs/cut", `{"src":"/a/f.txt","dest":"/b/f.txt"}`)
	feed := parseFeed(t, e.ok("GET", fmt.Sprintf("/api/fs/changes?since=%d", before), ""))
	if len(feed.Events) != 1 {
		t.Fatalf("events = %+v", feed.Events)
	}
	if ev := feed.Events[0]; ev.Op != "rename" || ev.ID != id || ev.ParentID != idB || ev.FromParentID != idA {
		t.Errorf("rename event: %+v", ev)
	}
	raw := e.ok("GET", fmt.Sprintf("/api/fs/changes?since=%d", before), "").Body.String()
	for _, key := range []string{`"id":"`, `"parent_id":"`, `"from_parent_id":"`} {
		if !strings.Contains(raw, key) {
			t.Errorf("the feed lacks %s: %s", key, raw)
		}
	}

	_, before = e.store.Journal().State()
	e.ok("POST", "/api/fs/trash", `{"path":"/b/f.txt","permanent":true}`)
	feed = parseFeed(t, e.ok("GET", fmt.Sprintf("/api/fs/changes?since=%d", before), ""))
	if len(feed.Events) != 1 || feed.Events[0].Op != "remove" || feed.Events[0].ID != id || feed.Events[0].ParentID != idB {
		t.Errorf("remove event: %+v", feed.Events)
	}
}

func TestItemIDsAPI_UploadAnswersCarryIDs(t *testing.T) {
	e := newIDEnv(t)
	c := &integrityClient{t: t, handler: e.handler, token: e.token, root: e.root}
	rec := c.upload([][2]string{{"path", "/"}}, "up.txt", []byte("hello"), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	res := decode(t, rec)
	id := e.idOfPath("/up.txt")
	ids, _ := res["ids"].(map[string]any)
	if str(ids, "up.txt") != id || str(res, "id") != id {
		t.Errorf("upload answer: %v", res)
	}
	if _, has := res["etags"]; !has {
		t.Errorf("etags went missing")
	}

	// over the file: the same id
	rec = c.upload([][2]string{{"path", "/"}, {"conflict", "overwrite"}}, "up.txt", []byte("hello again"), nil)
	res = decode(t, rec)
	if str(res, "id") != id {
		t.Errorf("upload over a file: %v (want %s)", res, id)
	}
}

// A 304 for a listing is only right while the listing says the same: renaming
// in place keeps the id but changes the name, a copy adds items with new ids.
func TestItemIDsAPI_ListingETagStaysCorrect(t *testing.T) {
	e := newIDEnv(t)
	e.ok("POST", "/api/fs/mkdir", `{"path":"/d"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/d","name":"a.txt","type":"file","content":"a"}`)
	e.age("d", "")

	first := e.list("?path=/d", "")
	if first.code != 200 || first.etag == "" {
		t.Fatalf("first listing: %+v", first)
	}
	if again := e.list("?path=/d", first.etag); again.code != http.StatusNotModified {
		t.Fatalf("nothing changed, want 304, got %d", again.code)
	}

	e.ok("POST", "/api/fs/rename", `{"src":"/d/a.txt","dest":"/d/b.txt"}`)
	e.age("d", "")
	renamed := e.list("?path=/d", first.etag)
	if renamed.code != 200 || renamed.etag == first.etag {
		t.Fatalf("after the rename: HTTP %d, etag same=%v", renamed.code, renamed.etag == first.etag)
	}
	var items []storage.FileInfo
	_ = json.Unmarshal([]byte(renamed.body), &items)
	if len(items) != 1 || items[0].Name != "b.txt" || items[0].ID != e.idOfPath("/d/b.txt") {
		t.Errorf("renamed listing: %+v", items)
	}
	if again := e.list("?path=/d", renamed.etag); again.code != http.StatusNotModified {
		t.Errorf("want 304 for the new etag, got %d", again.code)
	}

	e.ok("POST", "/api/fs/copy", `{"src":"/d/b.txt","dest":"/d/c.txt"}`)
	e.age("d", "")
	copied := e.list("?path=/d", renamed.etag)
	if copied.code != 200 || copied.etag == renamed.etag {
		t.Fatalf("after the copy: HTTP %d", copied.code)
	}
	items = nil
	_ = json.Unmarshal([]byte(copied.body), &items)
	if len(items) != 2 || items[0].ID == items[1].ID || items[0].ID == "" || items[1].ID == "" {
		t.Errorf("copied listing: %+v", items)
	}
	if items[0].ID != e.idOfPath("/d/b.txt") {
		t.Errorf("the original lost its id: %+v", items)
	}
}

// With no index the answers keep the shape they had before item IDs.
func TestItemIDsAPI_OffChangesNothing(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	mk := e.ok("POST", "/api/fs/mkdir", `{"path":"/d"}`).Body.String()
	nw := e.ok("POST", "/api/fs/new", `{"path":"/d","name":"a.txt","type":"file","content":"a"}`).Body.String()
	if mk != "{\"path\":\"/d\",\"success\":true}\n" || nw != "{\"path\":\"/d/a.txt\",\"success\":true}\n" {
		t.Errorf("mkdir/new answers changed: %q %q", mk, nw)
	}
	var bodies []string
	for _, req := range [][3]string{
		{"POST", "/api/fs/rename", `{"src":"/d/a.txt","dest":"/d/b.txt"}`},
		{"POST", "/api/fs/copy", `{"src":"/d/b.txt","dest":"/d/c.txt"}`},
		{"POST", "/api/fs/cut", `{"src":"/d/c.txt","dest":"/"}`},
		{"POST", "/api/fs/copy", `{"paths":["/d/b.txt"],"dest":"/"}`},
		{"POST", "/api/fs/cut", `{"paths":["/b.txt"],"dest":"/d"}`},
		{"POST", "/api/fs/trash", `{"path":"/d/b.txt"}`},
		{"POST", "/api/fs/trash", `{"path":"/c.txt","permanent":true}`},
		{"GET", "/api/fs/list?path=/", ""},
		{"GET", "/api/fs/properties?path=/d", ""},
		{"GET", "/api/fs/tree", ""},
		{"GET", "/api/fs/search?query=d", ""},
		{"GET", "/api/fs/changes?since=0", ""},
		{"GET", "/api/ping", ""},
	} {
		bodies = append(bodies, e.ok(req[0], req[1], req[2]).Body.String())
	}
	idPattern := regexp.MustCompile(`"[a-z_]*id":"[a-z2-7]{13}"`)
	for i, b := range bodies {
		if m := idPattern.FindString(b); m != "" {
			t.Errorf("answer %d has an item id (%s) with item IDs off: %s", i, m, b)
		}
		for _, key := range []string{`"parent_id"`, `"from_parent_id"`, `"ids"`, `"restored_id"`, `"vault_id"`, `item-ids`} {
			if strings.Contains(b, key) {
				t.Errorf("answer %d has %s with item IDs off: %s", i, key, b)
			}
		}
	}
}

// Copy onto a file (single, paths and batch) leaves a remove of the replaced ID
// before the add in the feed.
func TestItemIDsAPI_CopyOverAFileRecordsTheReplacedID(t *testing.T) {
	e := newIDEnv(t)
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"src.txt","type":"file","content":"s"}`)
	for _, n := range []string{"one", "two", "three"} {
		e.ok("POST", "/api/fs/new", `{"path":"/","name":"`+n+`.txt","type":"file","content":"old"}`)
	}
	oldOne, oldTwo, oldThree := e.idOfPath("/one.txt"), e.idOfPath("/two.txt"), e.idOfPath("/three.txt")
	root := e.store.RootID()

	check := func(label, call string, wantOld string) {
		t.Helper()
		_, before := e.store.Journal().State()
		call2 := strings.SplitN(call, " ", 3)
		e.ok(call2[0], call2[1], call2[2])
		feed := parseFeed(t, e.ok("GET", fmt.Sprintf("/api/fs/changes?since=%d", before), ""))
		if len(feed.Events) != 2 || feed.Events[0].Op != "remove" || feed.Events[1].Op != "add" {
			t.Fatalf("%s: events %+v", label, feed.Events)
		}
		if ev := feed.Events[0]; ev.ID != wantOld || ev.ParentID != root {
			t.Errorf("%s: remove event %+v, want id %s", label, ev, wantOld)
		}
		if ev := feed.Events[1]; ev.ID == "" || ev.ID == wantOld {
			t.Errorf("%s: add event %+v", label, ev)
		}
	}
	check("copy", `POST /api/fs/copy {"src":"/src.txt","dest":"/one.txt"}`, oldOne)
	e.ok("POST", "/api/fs/mkdir", `{"path":"/sub"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/sub","name":"src.txt","type":"file","content":"s"}`)
	e.ok("POST", "/api/fs/cut", `{"src":"/two.txt","dest":"/sub/two.txt"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"two.txt","type":"file","content":"s"}`)
	subRoot := e.idOfPath("/sub")
	_, before := e.store.Journal().State()
	e.ok("POST", "/api/fs/copy", `{"paths":["/two.txt"],"dest":"/sub"}`)
	feed := parseFeed(t, e.ok("GET", fmt.Sprintf("/api/fs/changes?since=%d", before), ""))
	if len(feed.Events) != 2 || feed.Events[0].Op != "remove" || feed.Events[0].ID != oldTwo || feed.Events[0].ParentID != subRoot {
		t.Errorf("copy with paths: %+v", feed.Events)
	}
	check("batch copy", `POST /api/fs/batch {"ops":[{"id":"c1","op":"copy","src":"/src.txt","dest":"/three.txt"}]}`, oldThree)
}

// The ID in an upload answer is the one the operation put on the file.
func TestItemIDsAPI_UploadAnswerIsTheIDOnTheFile(t *testing.T) {
	e := newIDEnv(t)
	c := &integrityClient{t: t, handler: e.handler, token: e.token, root: e.root}
	for i, content := range []string{"first", "second, over it"} {
		res := decode(t, c.upload([][2]string{{"path", "/"}, {"conflict", "overwrite"}}, "u.txt", []byte(content), nil))
		onDisk, err := e.store.ItemIndex().ReadID(filepath.Join(e.root, "u.txt"))
		if err != nil || str(res, "id") != onDisk {
			t.Errorf("upload %d: answer %v, file carries %q (%v)", i, res["id"], onDisk, err)
		}
		if ids, _ := res["ids"].(map[string]any); str(ids, "u.txt") != onDisk {
			t.Errorf("upload %d: ids %v", i, res["ids"])
		}
	}
	// resumable single-request completion
	rec := c.upload([][2]string{{"path", "/"}, {"upload_id", "abc12345"}, {"conflict", "overwrite"}}, "r.txt", []byte("resumable"), map[string]string{"Upload-ID": "abc12345", "Upload-Length": "9"})
	if rec.Code == http.StatusOK {
		res := decode(t, rec)
		onDisk, _ := e.store.ItemIndex().ReadID(filepath.Join(e.root, "r.txt"))
		if str(res, "id") != onDisk {
			t.Errorf("resumable: answer %v, file %q", res["id"], onDisk)
		}
	}
}

// A permanent delete answers the ID it retired.
func TestItemIDsAPI_PermanentDeleteAnswersTheRetiredID(t *testing.T) {
	e := newIDEnv(t)
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"a.txt","type":"file","content":"a"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"b.txt","type":"file","content":"b"}`)
	a, b := e.idOfPath("/a.txt"), e.idOfPath("/b.txt")
	da := e.json(e.ok("POST", "/api/fs/permanent", `{"path":"/a.txt"}`))
	db := e.json(e.ok("POST", "/api/fs/trash", `{"path":"/b.txt","permanent":true}`))
	for id, ans := range map[string]map[string]any{a: da, b: db} {
		if str(ans, "id") != id {
			t.Errorf("answer %v, want id %s", ans, id)
		}
		if row, ok, _ := e.store.ItemIndex().Get(id); !ok || row.State != 2 {
			t.Errorf("%s is not retired: %+v", id, row)
		}
	}
	// nothing there: the answer is as it was, without an id
	if res := e.json(e.ok("POST", "/api/fs/permanent", `{"path":"/gone.txt"}`)); res["id"] != nil {
		t.Errorf("deleting nothing: %v", res)
	}
}
