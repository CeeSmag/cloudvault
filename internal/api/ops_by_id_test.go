package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"cloudvault/internal/storage"
)

// Step 5 of ITEM_IDS_PLAN.md: every route that takes a path also takes the item's
// permanent id (`ops-by-id`).

// post sends a JSON body.
func (e *feedEnv) post(target, body string, headers ...string) *httptest.ResponseRecorder {
	e.t.Helper()
	h := map[string]string{}
	for i := 0; i+1 < len(headers); i += 2 {
		h[headers[i]] = headers[i+1]
	}
	return e.do(http.MethodPost, target, body, h)
}

// want checks status and the "code" of an error answer.
func (e *feedEnv) want(rec *httptest.ResponseRecorder, status int, code string) map[string]any {
	e.t.Helper()
	if rec.Code != status {
		e.t.Fatalf("HTTP %d, want %d: %s", rec.Code, status, rec.Body.String())
	}
	m := e.json(rec)
	if code != "" && str(m, "code") != code {
		e.t.Fatalf("code = %q, want %q: %s", str(m, "code"), code, rec.Body.String())
	}
	return m
}

func (e *feedEnv) exists(rel string) bool {
	_, err := os.Lstat(filepath.Join(e.root, filepath.FromSlash(rel)))
	return err == nil
}

func (e *feedEnv) read(rel string) string {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.root, filepath.FromSlash(rel)))
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

// treeWith makes /A/x.txt and returns the ids of A and x.txt.
func (e *feedEnv) treeWith() (dirID, fileID string) {
	e.t.Helper()
	e.ok("POST", "/api/fs/mkdir", `{"path":"/A"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/A","name":"x.txt","type":"file","content":"xx"}`)
	return e.idOfPath("/A"), e.idOfPath("/A/x.txt")
}

func TestOpsByID_RenameAfterTheParentWasRenamedKeepsTheID(t *testing.T) {
	e := newIDEnv(t)
	_, x := e.treeWith()
	e.ok("POST", "/api/fs/rename", `{"src":"/A","dest":"/B"}`)

	res := e.json(e.ok("POST", "/api/fs/rename", fmt.Sprintf(`{"id":%q,"name":"y.txt"}`, x)))
	if !e.exists("/B/y.txt") || e.exists("/B/x.txt") || e.exists("/A") {
		t.Fatalf("rename by id did not land in the renamed parent")
	}
	if got := e.idOfPath("/B/y.txt"); got != x {
		t.Errorf("id = %s, want %s", got, x)
	}
	if str(res, "id") != x || str(res, "new_path") != "/B/y.txt" {
		t.Errorf("answer = %v", res)
	}
}

func TestOpsByID_CutByIDIntoAFolderGivenByID(t *testing.T) {
	e := newIDEnv(t)
	_, x := e.treeWith()
	e.ok("POST", "/api/fs/mkdir", `{"path":"/D"}`)
	d := e.idOfPath("/D")
	e.ok("POST", "/api/fs/rename", `{"src":"/D","dest":"/E"}`) // the folder moved on since the id was queued

	e.ok("POST", "/api/fs/cut", fmt.Sprintf(`{"id":%q,"dest_parent_id":%q}`, x, d))
	if !e.exists("/E/x.txt") || e.exists("/A/x.txt") {
		t.Fatal("cut by id did not land inside /E")
	}
	if e.idOfPath("/E/x.txt") != x {
		t.Error("the id changed")
	}

	// with a name: move and rename in one step
	e.ok("POST", "/api/fs/cut", fmt.Sprintf(`{"id":%q,"dest_parent_id":%q,"name":"z.txt"}`, x, e.store.RootID()))
	if !e.exists("/z.txt") || e.exists("/E/x.txt") || e.idOfPath("/z.txt") != x {
		t.Fatal("cut by id with a name")
	}

	// without overwrite an existing destination is refused, with it the old file goes to the trash
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"w.txt","type":"file","content":"w"}`)
	e.want(e.post("/api/fs/cut", fmt.Sprintf(`{"id":%q,"dest_parent_id":%q,"name":"w.txt"}`, x, e.store.RootID())), 409, "destination_exists")
	res := e.json(e.ok("POST", "/api/fs/cut", fmt.Sprintf(`{"id":%q,"dest_parent_id":%q,"name":"w.txt","overwrite":true}`, x, e.store.RootID())))
	if str(res, "replaced_trash_id") == "" || e.read("/w.txt") != "xx" {
		t.Errorf("overwrite by id: %v", res)
	}
}

func TestOpsByID_MultiCutAndCopyTakeIDs(t *testing.T) {
	e := newIDEnv(t)
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"a.txt","type":"file","content":"a"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"b.txt","type":"file","content":"b"}`)
	e.ok("POST", "/api/fs/mkdir", `{"path":"/dst"}`)
	a, b, dst := e.idOfPath("/a.txt"), e.idOfPath("/b.txt"), e.idOfPath("/dst")

	res := e.json(e.ok("POST", "/api/fs/copy", fmt.Sprintf(`{"ids":[%q,%q],"dest_parent_id":%q}`, a, b, dst)))
	if res["success"] != true || !e.exists("/dst/a.txt") || !e.exists("/dst/b.txt") || !e.exists("/a.txt") {
		t.Fatalf("copy: %v", res)
	}
	if e.idOfPath("/dst/a.txt") == a {
		t.Error("a copy must have a new id")
	}

	e.ok("POST", "/api/fs/rename", `{"src":"/dst","dest":"/dst2"}`)
	e.ok("POST", "/api/fs/mkdir", `{"path":"/dst3"}`)
	d3 := e.idOfPath("/dst3")
	res = e.json(e.ok("POST", "/api/fs/cut", fmt.Sprintf(`{"ids":[%q,%q],"dest_parent_id":%q}`, a, b, d3)))
	if res["success"] != true || !e.exists("/dst3/a.txt") || !e.exists("/dst3/b.txt") || e.exists("/a.txt") {
		t.Fatalf("cut: %v", res)
	}
	if e.idOfPath("/dst3/a.txt") != a {
		t.Error("cut changed the id")
	}

	// one id that is unknown is reported for that item only
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"c.txt","type":"file","content":"c"}`)
	c := e.idOfPath("/c.txt")
	res = e.json(e.ok("POST", "/api/fs/cut", fmt.Sprintf(`{"ids":["aaaaaaaaaaaaa",%q],"dest_parent_id":%q}`, c, dst)))
	failed, _ := res["failed"].([]any)
	if res["success"] != false || len(failed) != 1 || str(failed[0].(map[string]any), "code") != "not_found" || str(failed[0].(map[string]any), "id") != "aaaaaaaaaaaaa" {
		t.Errorf("partial failure: %v", res)
	}
	if !e.exists("/dst2/c.txt") {
		t.Error("the known id was not moved")
	}
}

// A rename by id that races a rename of its parent folder resolves the id under
// the namespace lock, so it never acts on a path that was already stale.
func TestOpsByID_RaceWithARenameOfTheParent(t *testing.T) {
	e := newIDEnv(t)
	_, x := e.treeWith()

	const rounds = 40
	var wg sync.WaitGroup
	var mu sync.Mutex
	var bad []string
	note := func(s string) { mu.Lock(); bad = append(bad, s); mu.Unlock() }

	wg.Add(2)
	go func() { // flips the folder between two names
		defer wg.Done()
		from, to := "/A", "/B"
		for range rounds {
			rec := e.do("POST", "/api/fs/rename", fmt.Sprintf(`{"src":%q,"dest":%q}`, from, to), nil)
			if rec.Code != 200 {
				note("folder rename: " + rec.Body.String())
			}
			from, to = to, from
		}
	}()
	go func() { // renames the file by id, every name once
		defer wg.Done()
		for i := range rounds {
			rec := e.do("POST", "/api/fs/rename", fmt.Sprintf(`{"id":%q,"name":"n%d.txt"}`, x, i), nil)
			if rec.Code != 200 {
				note(fmt.Sprintf("rename %d by id: HTTP %d %s", i, rec.Code, rec.Body.String()))
			}
		}
	}()
	wg.Wait()
	for _, b := range bad {
		t.Error(b)
	}

	var found []string
	for _, dir := range []string{"/A", "/B"} {
		entries, _ := os.ReadDir(filepath.Join(e.root, dir))
		for _, en := range entries {
			found = append(found, dir+"/"+en.Name())
		}
	}
	if len(found) != 1 || !strings.HasSuffix(found[0], fmt.Sprintf("/n%d.txt", rounds-1)) {
		t.Fatalf("after the race: %v", found)
	}
	if e.idOfPath(found[0]) != x {
		t.Error("the id changed")
	}
}

func TestOpsByID_TrashRestorePermanent(t *testing.T) {
	e := newIDEnv(t)
	_, x := e.treeWith()

	res := e.json(e.ok("POST", "/api/fs/trash", fmt.Sprintf(`{"id":%q}`, x)))
	item, _ := res["item"].(map[string]any)
	if str(item, "item_id") != x || e.exists("/A/x.txt") {
		t.Fatalf("trash by id: %v", res)
	}
	trashID := str(item, "id")

	// an id in the trash is not found, and says so
	e.want(e.post("/api/fs/rename", fmt.Sprintf(`{"id":%q,"name":"q.txt"}`, x)), 404, "in_trash")
	e.want(e.post("/api/fs/trash", fmt.Sprintf(`{"id":%q}`, x)), 404, "in_trash")
	e.want(e.do("GET", "/api/fs/properties?id="+x, "", nil), 404, "in_trash")

	e.ok("POST", "/api/fs/trash/restore", fmt.Sprintf(`{"id":%q}`, trashID))
	if e.idOfPath("/A/x.txt") != x {
		t.Fatal("restore changed the id")
	}

	// permanent, by body and by query
	e.ok("POST", "/api/fs/new", `{"path":"/A","name":"p.txt","type":"file","content":"p"}`)
	p := e.idOfPath("/A/p.txt")
	res = e.json(e.ok("POST", "/api/fs/permanent", fmt.Sprintf(`{"id":%q}`, p)))
	if res["permanent"] != true || str(res, "id") != p || e.exists("/A/p.txt") {
		t.Fatalf("permanent by id: %v", res)
	}
	e.want(e.post("/api/fs/permanent", fmt.Sprintf(`{"id":%q}`, p)), 404, "not_found") // retired
	e.ok("POST", "/api/fs/trash", fmt.Sprintf(`{"id":%q,"permanent":true}`, x))
	e.want(e.do("GET", "/api/fs/properties?id="+x, "", nil), 404, "not_found")
	e.ok("POST", "/api/fs/new", `{"path":"/A","name":"q.txt","type":"file"}`)
	q := e.idOfPath("/A/q.txt")
	e.ok("DELETE", "/api/fs/permanent?id="+q, "")
	if e.exists("/A/q.txt") {
		t.Error("permanent by query id")
	}
}

func TestOpsByID_ErrorCodes(t *testing.T) {
	e := newIDEnv(t)
	_, x := e.treeWith()

	// unknown, well-formed id
	e.want(e.post("/api/fs/rename", `{"id":"aaaaaaaaaaaaa","name":"b"}`), 404, "not_found")
	// not an id
	for _, bad := range []string{"../etc/passwd", "ABCDEFGHIJKLM", "short", "aaaaaaaaaaaaaa", "a/b"} {
		rec := e.post("/api/fs/rename", fmt.Sprintf(`{"id":%q,"name":"b"}`, bad))
		e.want(rec, 400, "invalid_id")
	}
	e.want(e.do("GET", "/api/fs/list?id=nope", "", nil), 400, "invalid_id")

	// path and id together
	e.want(e.post("/api/fs/rename", fmt.Sprintf(`{"id":%q,"src":"/A/x.txt","name":"b"}`, x)), 400, "path_and_id")
	e.want(e.post("/api/fs/rename", fmt.Sprintf(`{"id":%q,"path":"/A/x.txt","name":"b"}`, x)), 400, "path_and_id")
	e.want(e.post("/api/fs/cut", fmt.Sprintf(`{"id":%q,"dest":"/Z","dest_parent_id":%q}`, x, e.store.RootID())), 400, "path_and_id")
	e.want(e.post("/api/fs/mkdir", fmt.Sprintf(`{"path":"/","parent_id":%q,"name":"n"}`, e.store.RootID())), 400, "path_and_id")
	e.want(e.do("GET", "/api/fs/properties?id="+x+"&path=/A/x.txt", "", nil), 400, "path_and_id")
	e.want(e.post("/api/fs/trash", fmt.Sprintf(`{"id":%q,"path":"/A/x.txt"}`, x)), 400, "path_and_id")
	if !e.exists("/A/x.txt") || e.exists("/A/b") {
		t.Fatal("a refused request changed something")
	}

	// a destination folder that is a file
	e.want(e.post("/api/fs/cut", fmt.Sprintf(`{"id":%q,"dest_parent_id":%q}`, x, x)), 400, "not_a_directory")
	// names that are not a single name
	for _, name := range []string{"a/b", "..", ".", "a\\b"} {
		e.want(e.post("/api/fs/rename", fmt.Sprintf(`{"id":%q,"name":%q}`, x, name)), 400, "")
	}
	// rename takes a name only
	e.want(e.post("/api/fs/rename", fmt.Sprintf(`{"id":%q,"name":"b","dest_parent_id":%q}`, x, e.store.RootID())), 400, "")
	// a missing name
	e.want(e.post("/api/fs/rename", fmt.Sprintf(`{"id":%q}`, x)), 400, "")
}

// The index says one thing and the disk another (an outside mv the rescan has not
// seen): the server does not guess.
func TestOpsByID_StaleRowIsNotActedOn(t *testing.T) {
	e := newIDEnv(t)
	_, x := e.treeWith()
	e.ok("POST", "/api/fs/mkdir", `{"path":"/D"}`)
	d := e.idOfPath("/D")

	if err := os.Rename(filepath.Join(e.root, "A", "x.txt"), filepath.Join(e.root, "moved.txt")); err != nil {
		t.Fatal(err)
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"rename": e.post("/api/fs/rename", fmt.Sprintf(`{"id":%q,"name":"y.txt"}`, x)),
		"cut":    e.post("/api/fs/cut", fmt.Sprintf(`{"id":%q,"dest_parent_id":%q}`, x, d)),
		"trash":  e.post("/api/fs/trash", fmt.Sprintf(`{"id":%q}`, x)),
		"perm":   e.post("/api/fs/permanent", fmt.Sprintf(`{"id":%q}`, x)),
		"copy":   e.post("/api/fs/copy", fmt.Sprintf(`{"id":%q,"dest_parent_id":%q}`, x, d)),
	} {
		e.want(rec, 409, "id_stale")
		if rec.Header().Get("Retry-After") != "5" {
			t.Errorf("%s: Retry-After = %q", name, rec.Header().Get("Retry-After"))
		}
	}
	e.want(e.do("GET", "/api/fs/properties?id="+x, "", nil), 409, "id_stale")
	if !e.exists("/moved.txt") || e.exists("/A/y.txt") || e.exists("/D/x.txt") || !e.exists("/A") {
		t.Fatal("something changed although the answer was id_stale")
	}

	// a stranger at the old name does not take the id
	e.ok("POST", "/api/fs/new", `{"path":"/A","name":"x.txt","type":"file","content":"stranger"}`)
	e.want(e.post("/api/fs/trash", fmt.Sprintf(`{"id":%q}`, x)), 409, "id_stale")
	if e.read("/A/x.txt") != "stranger" {
		t.Fatal("the stranger was trashed")
	}
}

func TestOpsByID_StaleWithoutXattrsUsesTheInode(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	if err := e.store.OpenIndex(storage.IndexOptions{Logf: t.Logf, DisableXattr: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.store.CloseIndex() })
	_ = e.store.WaitIndex()
	_, x := e.treeWith()

	e.ok("POST", "/api/fs/rename", `{"src":"/A","dest":"/B"}`)
	e.ok("POST", "/api/fs/rename", fmt.Sprintf(`{"id":%q,"name":"y.txt"}`, x))
	if !e.exists("/B/y.txt") {
		t.Fatal("rename by id without xattrs")
	}
	// replaced by another file at the same name: not the row's inode
	if err := os.WriteFile(filepath.Join(e.root, "B", "other.txt"), []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(e.root, "B", "other.txt"), filepath.Join(e.root, "B", "y.txt")); err != nil {
		t.Fatal(err)
	}
	e.want(e.post("/api/fs/trash", fmt.Sprintf(`{"id":%q}`, x)), 409, "id_stale")
	if e.read("/B/y.txt") != "other" {
		t.Fatal("acted on a guess")
	}
}

func TestOpsByID_IndexNotReady(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	if err := os.WriteFile(filepath.Join(e.root, "f.txt"), []byte("f"), 0o644); err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	e.store.SetTestHooks(&storage.TestHooks{IndexWalkLock: func() { <-gate }})
	if err := e.store.OpenIndex(storage.IndexOptions{Logf: t.Logf}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
		_ = e.store.CloseIndex()
	})
	if e.store.IndexReady() {
		t.Skip("the walk finished before it could be held")
	}

	for name, rec := range map[string]*httptest.ResponseRecorder{
		"rename": e.post("/api/fs/rename", `{"id":"aaaaaaaaaaaaa","name":"b"}`),
		"list":   e.do("GET", "/api/fs/list?id=aaaaaaaaaaaaa", "", nil),
		"raw":    e.do("GET", "/api/fs/raw?id=aaaaaaaaaaaaa", "", nil),
	} {
		e.want(rec, 503, "index_rebuilding")
		if rec.Header().Get("Retry-After") == "" {
			t.Errorf("%s: no Retry-After", name)
		}
	}
	// paths keep working
	e.ok("GET", "/api/fs/list?path=/", "")
	// and the feature is not announced while the lookups cannot be answered?
	// (it is: the index is open; the answer above tells the client to retry)
	close(gate)
	if err := e.store.WaitIndex(); err != nil {
		t.Fatal(err)
	}
	x := e.store.ItemIDAt("/f.txt")
	if x == "" {
		t.Fatal("no id after the walk")
	}
	e.ok("POST", "/api/fs/rename", fmt.Sprintf(`{"id":%q,"name":"g.txt"}`, x))
}

func TestOpsByID_IDsOff(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"a.txt","type":"file"}`)
	e.want(e.post("/api/fs/rename", `{"id":"aaaaaaaaaaaaa","name":"b"}`), 400, "ids_unsupported")
	e.want(e.do("GET", "/api/fs/list?id=aaaaaaaaaaaaa", "", nil), 400, "ids_unsupported")
	e.want(e.post("/api/fs/mkdir", `{"parent_id":"aaaaaaaaaaaaa","name":"n"}`), 400, "ids_unsupported")
	// an id that is not even shaped like one is the same answer
	e.want(e.post("/api/fs/rename", `{"id":"x","name":"b"}`), 400, "")
	if !e.exists("/a.txt") {
		t.Fatal("changed")
	}
}

func TestOpsByID_PingAnnouncesItOnlyWithTheIndex(t *testing.T) {
	has := func(e *feedEnv) bool {
		feats, _ := e.json(e.ok("GET", "/api/ping", ""))["features"].([]any)
		return slices.Contains(feats, any("ops-by-id"))
	}
	if has(newFeedEnv(t, storage.Options{})) {
		t.Error("ops-by-id announced without the index")
	}
	if !has(newIDEnv(t)) {
		t.Error("ops-by-id not announced with the index")
	}
}

func TestOpsByID_IfMatchAndIfDirSeq(t *testing.T) {
	e := newIDEnv(t)
	a, x := e.treeWith()
	e.want(e.post("/api/fs/rename", fmt.Sprintf(`{"id":%q,"name":"y.txt"}`, x), "If-Match", `"nope"`), 412, "etag_mismatch")
	if !e.exists("/A/x.txt") {
		t.Fatal("renamed despite the If-Match")
	}
	e.ok("POST", "/api/fs/rename", fmt.Sprintf(`{"id":%q,"name":"y.txt"}`, x))

	// folder sequence: something changed inside since the client read it
	props := e.ok("GET", "/api/fs/properties?id="+a, "")
	epoch := props.Header().Get("X-CloudVault-Epoch")
	seq := e.json(props)["dir_seq"].(float64)
	e.ok("POST", "/api/fs/new", `{"path":"/A","name":"late.txt","type":"file"}`)
	e.want(e.post("/api/fs/trash", fmt.Sprintf(`{"id":%q}`, a),
		"If-Dir-Seq", strconv.Itoa(int(seq)), "If-Dir-Epoch", epoch), 412, "dir_changed")
	if !e.exists("/A") {
		t.Fatal("trashed despite If-Dir-Seq")
	}
}

func TestOpsByID_IdempotencyKeyReplay(t *testing.T) {
	e := newIDEnv(t)
	_, x := e.treeWith()
	body := fmt.Sprintf(`{"id":%q,"name":"y.txt"}`, x)
	first := e.post("/api/fs/rename", body, "Idempotency-Key", "k-1")
	if first.Code != 200 {
		t.Fatalf("first: %d %s", first.Code, first.Body.String())
	}
	second := e.post("/api/fs/rename", body, "Idempotency-Key", "k-1")
	if second.Code != 200 || second.Header().Get("Idempotent-Replayed") != "true" || second.Body.String() != first.Body.String() {
		t.Fatalf("replay: %d %q %s", second.Code, second.Header().Get("Idempotent-Replayed"), second.Body.String())
	}
	// the same key with another id (or name) is another request
	e.ok("POST", "/api/fs/new", `{"path":"/A","name":"o.txt","type":"file"}`)
	o := e.idOfPath("/A/o.txt")
	e.want(e.post("/api/fs/rename", fmt.Sprintf(`{"id":%q,"name":"y.txt"}`, o), "Idempotency-Key", "k-1"), 422, "idempotency_key_reuse")
	e.want(e.post("/api/fs/rename", fmt.Sprintf(`{"id":%q,"name":"z.txt"}`, x), "Idempotency-Key", "k-1"), 422, "idempotency_key_reuse")
}

func TestOpsByID_Batch(t *testing.T) {
	e := newIDEnv(t)
	a, x := e.treeWith()
	e.ok("POST", "/api/fs/rename", `{"src":"/A","dest":"/B"}`)
	e.ok("POST", "/api/fs/mkdir", `{"path":"/D"}`)
	d := e.idOfPath("/D")

	_, rec := e.batch(fmt.Sprintf(`{"ops":[
		{"id":"op1","op":"rename","item_id":%q,"name":"y.txt"},
		{"id":"op2","op":"mkdir","parent_id":%q,"name":"made"},
		{"id":"op3","op":"cut","item_id":%q,"dest_parent_id":%q},
		{"id":"op4","op":"copy","item_id":%q,"dest_parent_id":%q,"name":"copy.txt"},
		{"id":"op5","op":"trash","item_id":%q},
		{"id":"op6","op":"rename","item_id":%q,"name":"zzz"},
		{"id":"op7","op":"rename","item_id":%q,"src":"/B","name":"zzz"}]}`, x, a, x, d, x, a, x, x, x), nil)
	var out struct {
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != 200 || len(out.Results) != 7 {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body.String())
	}
	r := out.Results
	for i, wantID := range []string{"op1", "op2", "op3", "op4", "op5", "op6", "op7"} {
		if str(r[i], "id") != wantID { // id stays the client's op id
			t.Errorf("result %d id = %v", i, r[i]["id"])
		}
	}
	for i := range 5 {
		if r[i]["ok"] != true {
			t.Errorf("op%d: %v", i+1, r[i])
		}
	}
	if str(r[0], "item_id") != x || str(r[1], "parent_id") != a || str(r[2], "item_id") != x {
		t.Errorf("results: %v %v %v", r[0], r[1], r[2])
	}
	if !e.exists("/B/made") || !e.exists("/B/copy.txt") || e.exists("/D/y.txt") {
		t.Errorf("tree after the batch is wrong: made=%v copy=%v y=%v; results %v", e.exists("/B/made"), e.exists("/B/copy.txt"), e.exists("/D/y.txt"), r)
	}
	// x was trashed by op5, so op6 (rename it) is in_trash; op7 mixes id and path
	if r[5]["ok"] == true || str(r[5], "code") != "in_trash" || r[5]["status"].(float64) != 404 {
		t.Errorf("op6: %v", r[5])
	}
	if r[6]["ok"] == true || str(r[6], "code") != "path_and_id" {
		t.Errorf("op7: %v", r[6])
	}
}

func TestOpsByID_BatchReplayWithKeys(t *testing.T) {
	e := newIDEnv(t)
	_, x := e.treeWith()
	body := fmt.Sprintf(`{"ops":[{"id":"1","op":"rename","item_id":%q,"name":"y.txt","key":"op-key-1"}]}`, x)
	e.batch(body, nil)
	a, _ := e.batch(body, nil)
	if len(a.Results) != 1 || !a.Results[0].Replayed || !a.Results[0].OK {
		t.Fatalf("replay = %+v", a.Results)
	}
	// another item under the same op key is refused
	e.ok("POST", "/api/fs/new", `{"path":"/A","name":"o.txt","type":"file"}`)
	o := e.idOfPath("/A/o.txt")
	a, _ = e.batch(fmt.Sprintf(`{"ops":[{"id":"1","op":"rename","item_id":%q,"name":"y.txt","key":"op-key-1"}]}`, o), nil)
	if a.Results[0].Code != "idempotency_key_reuse" {
		t.Fatalf("reuse = %+v", a.Results)
	}
}

func TestOpsByID_CreationsTakeParentIDAndName(t *testing.T) {
	e := newIDEnv(t)
	a, _ := e.treeWith()
	e.ok("POST", "/api/fs/rename", `{"src":"/A","dest":"/B"}`)

	res := e.json(e.ok("POST", "/api/fs/mkdir", fmt.Sprintf(`{"parent_id":%q,"name":"sub"}`, a)))
	if !e.exists("/B/sub") || str(res, "parent_id") != a || str(res, "id") != e.idOfPath("/B/sub") || str(res, "path") != "/B/sub" {
		t.Fatalf("mkdir: %v", res)
	}
	res = e.json(e.ok("POST", "/api/fs/new", fmt.Sprintf(`{"parent_id":%q,"name":"n.txt","type":"file","content":"n"}`, a)))
	if e.read("/B/n.txt") != "n" || str(res, "parent_id") != a {
		t.Fatalf("new: %v", res)
	}
	e.want(e.post("/api/fs/new", fmt.Sprintf(`{"parent_id":%q,"name":"n.txt","type":"file"}`, a)), 409, "destination_exists")
	e.want(e.post("/api/fs/mkdir", fmt.Sprintf(`{"parent_id":%q}`, a)), 400, "")
	e.want(e.post("/api/fs/mkdir", fmt.Sprintf(`{"parent_id":%q,"name":"a/b"}`, a)), 400, "")
	e.want(e.post("/api/fs/mkdir", `{"parent_id":"aaaaaaaaaaaaa","name":"z"}`), 404, "not_found")
}

func TestOpsByID_ReadRoutes(t *testing.T) {
	e := newIDEnv(t)
	a, x := e.treeWith()
	e.ok("POST", "/api/fs/rename", `{"src":"/A","dest":"/B"}`)

	// properties answers the item with its current path
	props := e.json(e.ok("GET", "/api/fs/properties?id="+x, ""))
	if str(props, "path") != "/B/x.txt" || str(props, "id") != x || str(props, "parent_id") != a {
		t.Errorf("properties = %v", props)
	}
	// list
	var list []storage.FileInfo
	if err := json.Unmarshal(e.ok("GET", "/api/fs/list?id="+a, "").Body.Bytes(), &list); err != nil || len(list) != 1 || list[0].ID != x {
		t.Errorf("list = %+v %v", list, err)
	}
	// a file is not listable
	e.want(e.do("GET", "/api/fs/list?id="+x, "", nil), 400, "")
	// raw and /files
	for _, u := range []string{"/api/fs/raw?id=" + x, "/files/?id=" + x} {
		rec := e.ok("GET", u, "")
		if rec.Body.String() != "xx" {
			t.Errorf("%s = %q", u, rec.Body.String())
		}
	}
	if rec := e.do("GET", "/api/fs/raw?id="+a, "", nil); rec.Code != 400 {
		t.Errorf("raw of a folder: %d", rec.Code)
	}
	rec := e.do("GET", "/api/fs/raw?id="+x, "", map[string]string{"Range": "bytes=1-1"})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "x" {
		t.Errorf("range: %d %q", rec.Code, rec.Body.String())
	}
	// checksum, content, download
	sum := e.json(e.ok("GET", "/api/fs/checksum?id="+x, ""))
	if str(sum, "sha256") == "" || str(sum, "path") != "/B/x.txt" {
		t.Errorf("checksum = %v", sum)
	}
	if got := e.ok("GET", "/api/fs/content?id="+x, "").Body.String(); got != "xx" {
		t.Errorf("content = %q", got)
	}
	if got := e.ok("GET", "/api/fs/download?id="+x, "").Body.String(); got != "xx" {
		t.Errorf("download = %q", got)
	}
	// tree and search start
	var tree []storage.TreeEntry
	if err := json.Unmarshal(e.ok("GET", "/api/fs/tree?id="+a, "").Body.Bytes(), &tree); err != nil || len(tree) != 1 || tree[0].Path != "/B/x.txt" {
		t.Errorf("tree = %+v %v", tree, err)
	}
	var found []storage.FileInfo
	if err := json.Unmarshal(e.ok("GET", "/api/fs/search?id="+a+"&query=x", "").Body.Bytes(), &found); err != nil || len(found) != 1 || found[0].ID != x {
		t.Errorf("search = %+v %v", found, err)
	}
	// stat takes ids next to paths
	st := e.json(e.ok("POST", "/api/fs/stat", fmt.Sprintf(`{"ids":[%q,"aaaaaaaaaaaaa"]}`, x)))
	results, _ := st["results"].([]any)
	if len(results) != 2 {
		t.Fatalf("stat = %v", st)
	}
	r0, r1 := results[0].(map[string]any), results[1].(map[string]any)
	if r0["exists"] != true || str(r0, "id") != x || str(r0, "path") != "/B/x.txt" || r1["exists"] != false || str(r1, "id") != "aaaaaaaaaaaaa" {
		t.Errorf("stat results = %v", results)
	}
	// root by id
	if err := json.Unmarshal(e.ok("GET", "/api/fs/list?id="+e.store.RootID(), "").Body.Bytes(), &list); err != nil || len(list) != 1 || list[0].Name != "B" {
		t.Errorf("list of the root = %+v %v", list, err)
	}
}

func TestOpsByID_ContentAndTouch(t *testing.T) {
	e := newIDEnv(t)
	_, x := e.treeWith()
	e.ok("POST", "/api/fs/rename", `{"src":"/A","dest":"/B"}`)

	e.ok("POST", "/api/fs/content", fmt.Sprintf(`{"id":%q,"content":"new text"}`, x))
	if e.read("/B/x.txt") != "new text" || e.idOfPath("/B/x.txt") != x {
		t.Fatal("content by id")
	}
	e.ok("POST", "/api/fs/touch", fmt.Sprintf(`{"id":%q,"mtime_ms":1700000000000}`, x))
	fi, err := os.Stat(filepath.Join(e.root, "B", "x.txt"))
	if err != nil || fi.ModTime().UnixMilli() != 1700000000000 {
		t.Fatalf("touch by id: %v %v", fi, err)
	}
	// content of a folder
	e.want(e.post("/api/fs/content", fmt.Sprintf(`{"id":%q,"content":"z"}`, e.idOfPath("/B"))), 400, "")
	// stale
	if err := os.Rename(filepath.Join(e.root, "B", "x.txt"), filepath.Join(e.root, "out.txt")); err != nil {
		t.Fatal(err)
	}
	e.want(e.post("/api/fs/content", fmt.Sprintf(`{"id":%q,"content":"z"}`, x)), 409, "id_stale")
	e.want(e.post("/api/fs/touch", fmt.Sprintf(`{"id":%q,"mtime_ms":1600000000000}`, x)), 409, "id_stale")
	if e.exists("/B/x.txt") {
		t.Fatal("content by id recreated the file at a stale path")
	}
}

func TestOpsByID_UploadByParentIDAndByID(t *testing.T) {
	e := newIDEnv(t)
	c := &integrityClient{t: t, handler: e.handler, token: e.token, root: e.root}
	a, x := e.treeWith()
	e.ok("POST", "/api/fs/rename", `{"src":"/A","dest":"/B"}`)

	rec := c.upload([][2]string{{"parent_id", a}}, "up.txt", []byte("hello"), nil)
	if rec.Code != 200 {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	res := decode(t, rec)
	if e.read("/B/up.txt") != "hello" || str(res, "id") != e.idOfPath("/B/up.txt") {
		t.Fatalf("upload by parent_id: %v", res)
	}

	// name overrides the file name of the part
	rec = c.upload([][2]string{{"parent_id", a}, {"name", "named.txt"}}, "up.txt", []byte("n"), nil)
	if rec.Code != 200 || e.read("/B/named.txt") != "n" || e.read("/B/up.txt") != "hello" {
		t.Fatalf("upload with a name: %d %s", rec.Code, rec.Body.String())
	}

	// conflict modes still apply
	rec = c.upload([][2]string{{"parent_id", a}, {"conflict", "rename"}}, "up.txt", []byte("2"), nil)
	if rec.Code != 200 || len(decode(t, rec)["uploaded"].([]any)) != 1 || e.read("/B/up.txt") != "hello" {
		t.Fatalf("conflict=rename: %d %s", rec.Code, rec.Body.String())
	}

	// by id: the file is overwritten wherever it is now and keeps its id
	rec = c.upload([][2]string{{"id", x}}, "whatever.bin", []byte("over"), nil)
	if rec.Code != 200 || e.read("/B/x.txt") != "over" || e.idOfPath("/B/x.txt") != x || str(decode(t, rec), "id") != x {
		t.Fatalf("upload by id: %d %s", rec.Code, rec.Body.String())
	}

	// refusals
	e.want(c.upload([][2]string{{"parent_id", a}, {"path", "/B"}}, "q.txt", []byte("q"), nil), 400, "path_and_id")
	e.want(c.upload([][2]string{{"parent_id", a}, {"id", x}}, "q.txt", []byte("q"), nil), 400, "path_and_id")
	e.want(c.upload([][2]string{{"parent_id", "aaaaaaaaaaaaa"}}, "q.txt", []byte("q"), nil), 404, "not_found")
	e.want(c.upload([][2]string{{"parent_id", x}}, "q.txt", []byte("q"), nil), 400, "not_a_directory")
	e.want(c.upload([][2]string{{"id", a}}, "q.txt", []byte("q"), nil), 400, "")
	if e.exists("/B/q.txt") {
		t.Fatal("a refused upload stored a file")
	}
	// a trashed parent
	e.ok("POST", "/api/fs/trash", fmt.Sprintf(`{"id":%q}`, a))
	e.want(c.upload([][2]string{{"parent_id", a}}, "q.txt", []byte("q"), nil), 404, "in_trash")
}

func TestOpsByID_ResumableUploadFollowsTheRenamedParent(t *testing.T) {
	e := newIDEnv(t)
	c := &integrityClient{t: t, handler: e.handler, token: e.token, root: e.root}
	a, _ := e.treeWith()
	full := bytes.Repeat([]byte("0123456789"), 100)
	half := full[:500]

	body, ctype := multipartUpload(t, [][2]string{{"parent_id", a}, {"name", "big.bin"}}, "ignored.bin", half)
	rec := c.do(http.MethodPost, "/api/fs/upload", body, map[string]string{
		"Content-Type": ctype, "Upload-ID": "by-id-1", "Upload-Length": strconv.Itoa(len(full)),
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
	}

	e.ok("POST", "/api/fs/rename", `{"src":"/A","dest":"/Renamed"}`) // between the chunks

	// the sidecar keeps the target by id, and a restarted server would read it back
	if !sidecarsMention(t, e.root, a) {
		t.Error("the session sidecar does not hold the parent id")
	}

	rec = c.chunk("by-id-1", 500, full[500:], nil)
	if rec.Code != 200 {
		t.Fatalf("finish: %d %s", rec.Code, rec.Body.String())
	}
	if !bytes.Equal([]byte(e.read("/Renamed/big.bin")), full) {
		t.Fatal("the file did not land in the renamed parent")
	}
	if e.exists("/A") {
		t.Fatal("the old path came back")
	}
	if got := decode(t, rec); str(got, "id") != e.idOfPath("/Renamed/big.bin") || str(got, "filename") != "big.bin" {
		t.Errorf("answer = %v", got)
	}
}

func TestOpsByID_ResumableUploadWhoseTargetWentAway(t *testing.T) {
	e := newIDEnv(t)
	c := &integrityClient{t: t, handler: e.handler, token: e.token, root: e.root}
	a, _ := e.treeWith()
	full := bytes.Repeat([]byte("ab"), 300)

	body, ctype := multipartUpload(t, [][2]string{{"parent_id", a}}, "big.bin", full[:300])
	rec := c.do(http.MethodPost, "/api/fs/upload", body, map[string]string{
		"Content-Type": ctype, "Upload-ID": "by-id-2", "Upload-Length": strconv.Itoa(len(full)),
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
	}
	e.ok("POST", "/api/fs/trash", fmt.Sprintf(`{"id":%q}`, a))
	e.want(c.chunk("by-id-2", 300, full[300:], nil), 404, "in_trash")
	if e.exists("/A/big.bin") {
		t.Fatal("the file was stored in a folder that is in the trash")
	}
}

// A target the index and the disk disagree about for the moment keeps the
// session and the data; once they agree again an empty chunk finishes it.
func TestOpsByID_ResumableUploadWithAStaleTargetIsKept(t *testing.T) {
	e := newIDEnv(t)
	c := &integrityClient{t: t, handler: e.handler, token: e.token, root: e.root}
	a, _ := e.treeWith()
	full := bytes.Repeat([]byte("xy"), 300)

	body, ctype := multipartUpload(t, [][2]string{{"parent_id", a}}, "big.bin", full[:300])
	rec := c.do(http.MethodPost, "/api/fs/upload", body, map[string]string{
		"Content-Type": ctype, "Upload-ID": "by-id-3", "Upload-Length": strconv.Itoa(len(full)),
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
	}
	if err := os.Rename(filepath.Join(e.root, "A"), filepath.Join(e.root, "Away")); err != nil { // outside the API
		t.Fatal(err)
	}
	rec = c.chunk("by-id-3", 300, full[300:], nil)
	e.want(rec, 409, "id_stale")
	if rec.Header().Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
	if e.exists("/Away/big.bin") {
		t.Fatal("stored in a folder the index does not know there")
	}
	if err := os.Rename(filepath.Join(e.root, "Away"), filepath.Join(e.root, "A")); err != nil {
		t.Fatal(err)
	}
	// the data of the chunk was taken; the retry is an empty chunk at the full size
	rec = c.chunk("by-id-3", len(full), nil, nil)
	if rec.Code != 200 || !bytes.Equal([]byte(e.read("/A/big.bin")), full) {
		t.Fatalf("retry: %d %s", rec.Code, rec.Body.String())
	}
}

func sidecarsMention(t *testing.T, root, needle string) bool {
	t.Helper()
	var hit bool
	_ = filepath.WalkDir(filepath.Join(root, ".cache"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".meta.json") {
			if b, err := os.ReadFile(p); err == nil && bytes.Contains(b, []byte(needle)) {
				hit = true
			}
		}
		return nil
	})
	return hit
}
