package api_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/storage"
)

func jsonBody(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("not JSON: %v: %s", err, body)
	}
	return m
}

func TestCut_AnswerNamesTheReplacedTrashItem(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"a.txt","type":"file","content":"new"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"b.txt","type":"file","content":"old"}`)

	// without overwrite: 409 and nothing changes
	rec := e.do("POST", "/api/fs/cut", `{"src":"/a.txt","dest":"/b.txt"}`, nil)
	expectCode(t, rec, http.StatusConflict, "destination_exists")

	res := jsonBody(t, e.ok("POST", "/api/fs/cut", `{"src":"/a.txt","dest":"/b.txt","overwrite":true}`).Body.String())
	id, _ := res["replaced_trash_id"].(string)
	if res["success"] != true || id == "" {
		t.Fatalf("cut answer = %v, want success and replaced_trash_id", res)
	}
	if got, _ := os.ReadFile(filepath.Join(e.store.TrashDir(), id)); string(got) != "old" {
		t.Fatalf("the replaced file is not in the trash: %q", got)
	}

	// nothing replaced: the field is there and empty
	res = jsonBody(t, e.ok("POST", "/api/fs/cut", `{"src":"/b.txt","dest":"/c.txt"}`).Body.String())
	if v, ok := res["replaced_trash_id"]; !ok || v != "" {
		t.Fatalf("replaced_trash_id = %v (present %v), want an empty string", v, ok)
	}

	// batch form: a map from the moved path to the trash id
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"d.txt","type":"file","content":"D"}`)
	e.ok("POST", "/api/fs/mkdir", `{"path":"/dst"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/dst","name":"d.txt","type":"file","content":"oldD"}`)
	res = jsonBody(t, e.ok("POST", "/api/fs/cut", `{"paths":["/d.txt"],"dest":"/dst","overwrite":true}`).Body.String())
	ids, _ := res["replaced_trash_ids"].(map[string]any)
	if ids["/d.txt"] == nil || ids["/d.txt"] == "" {
		t.Fatalf("replaced_trash_ids = %v", res["replaced_trash_ids"])
	}
}

func TestCopy_AnswerNamesTheReplacedTrashItemAndRefusesFolders(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"a.txt","type":"file","content":"new"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"b.txt","type":"file","content":"old"}`)
	res := jsonBody(t, e.ok("POST", "/api/fs/copy", `{"src":"/a.txt","dest":"/b.txt"}`).Body.String())
	if id, _ := res["replaced_trash_id"].(string); id == "" {
		t.Fatalf("copy answer = %v", res)
	}

	e.ok("POST", "/api/fs/mkdir", `{"path":"/f"}`)
	e.ok("POST", "/api/fs/mkdir", `{"path":"/g/f"}`)
	expectCode(t, e.do("POST", "/api/fs/copy", `{"src":"/f","dest":"/g"}`, nil), http.StatusConflict, "destination_exists")

	res = jsonBody(t, e.ok("POST", "/api/fs/copy", `{"paths":["/f","/a.txt"],"dest":"/g"}`).Body.String())
	failed, _ := res["failed"].([]any)
	if res["success"] != false || len(failed) != 1 {
		t.Fatalf("multi copy answer = %v, want the folder in failed", res)
	}
}

func TestSyncFailureAnswers500WithoutHostDetailsAndTheChangeStays(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.store.SetTestHooks(&storage.TestHooks{SyncDir: func(dir string) error {
		return &os.PathError{Op: "fsync", Path: dir, Err: os.ErrInvalid}
	}})
	rec := e.do("POST", "/api/fs/mkdir", `{"path":"/made"}`, nil)
	expectCode(t, rec, http.StatusInternalServerError, "internal_error")
	if body := rec.Body.String(); strings.Contains(body, e.root) || strings.Contains(body, "fsync") {
		t.Fatalf("the error leaks host details: %s", body)
	}
	e.store.SetTestHooks(nil)
	// the directory was made; the client finds that out from the journal or a listing
	expectCode(t, e.do("POST", "/api/fs/mkdir", `{"path":"/made"}`, nil), http.StatusConflict, "destination_exists")
}

func TestTrashRestore_AnswersPathAndRenamedFlag(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/new", `{"path":"/docs","name":"a.txt","type":"file","content":"one"}`)

	trashed := jsonBody(t, e.ok("POST", "/api/fs/trash", `{"path":"/docs/a.txt"}`).Body.String())
	item, _ := trashed["item"].(map[string]any)
	id, _ := item["id"].(string)
	if id == "" || item["original_path"] != "/docs/a.txt" {
		t.Fatalf("trash answer = %v: the client needs item.id for undo", trashed)
	}

	res := jsonBody(t, e.ok("POST", "/api/fs/trash/restore", `{"id":"`+id+`"}`).Body.String())
	if res["success"] != true || res["restored_path"] != "/docs/a.txt" || res["renamed"] != false {
		t.Fatalf("restore answer = %v", res)
	}

	// the name is taken: restored under another name, and the answer says so
	trashed = jsonBody(t, e.ok("POST", "/api/fs/trash", `{"path":"/docs/a.txt"}`).Body.String())
	id2, _ := trashed["item"].(map[string]any)["id"].(string)
	e.ok("POST", "/api/fs/new", `{"path":"/docs","name":"a.txt","type":"file","content":"occupant"}`)
	res = jsonBody(t, e.ok("POST", "/api/fs/trash/restore", `{"id":"`+id2+`"}`).Body.String())
	path, _ := res["restored_path"].(string)
	if res["renamed"] != true || !strings.HasPrefix(path, "/docs/a_restored_") {
		t.Fatalf("restore answer = %v, want renamed with a new path", res)
	}
	if got, _ := os.ReadFile(filepath.Join(e.root, "docs", "a.txt")); string(got) != "occupant" {
		t.Fatalf("the occupant was touched: %q", got)
	}
}

func TestTrashRestore_UnknownIDIs404AndKeysApply(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	expectCode(t, e.do("POST", "/api/fs/trash/restore", `{"id":"no-such-item"}`, nil), http.StatusNotFound, "not_found")
	expectCode(t, e.do("POST", "/api/fs/trash/restore", `{"id":"../x"}`, nil), http.StatusNotFound, "not_found")
	expectCode(t, e.do("POST", "/api/fs/trash/restore", `{}`, nil), http.StatusBadRequest, "")

	e.ok("POST", "/api/fs/new", `{"path":"/","name":"a.txt","type":"file","content":"one"}`)
	id, _ := jsonBody(t, e.ok("POST", "/api/fs/trash", `{"path":"/a.txt"}`).Body.String())["item"].(map[string]any)["id"].(string)
	body := `{"id":"` + id + `"}`
	first := e.do("POST", "/api/fs/trash/restore", body, withKey("undo-1"))
	again := e.do("POST", "/api/fs/trash/restore", body, withKey("undo-1"))
	if first.Code != http.StatusOK || again.Code != http.StatusOK || again.Body.String() != first.Body.String() || again.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("first %d %s; replay %d %s replayed=%q", first.Code, first.Body.String(), again.Code, again.Body.String(), again.Header().Get("Idempotent-Replayed"))
	}
	// without the key the second restore finds nothing
	expectCode(t, e.do("POST", "/api/fs/trash/restore", body, nil), http.StatusNotFound, "not_found")
}
