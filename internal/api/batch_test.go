package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cloudvault/internal/storage"
)

type batchAnswer struct {
	Results []struct {
		ID              string         `json:"id"`
		OK              bool           `json:"ok"`
		Status          int            `json:"status"`
		Code            string         `json:"code"`
		Error           string         `json:"error"`
		ETag            string         `json:"etag"`
		Item            map[string]any `json:"item"`
		ReplacedTrashID string         `json:"replaced_trash_id"`
		Replayed        bool           `json:"replayed"`
		Skipped         bool           `json:"skipped"`
	} `json:"results"`
	Applied int  `json:"applied"`
	Stopped bool `json:"stopped"`
}

func (e *feedEnv) batch(body string, headers map[string]string) (batchAnswer, *httptest.ResponseRecorder) {
	e.t.Helper()
	rec := e.do("POST", "/api/fs/batch", body, headers)
	var a batchAnswer
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
			e.t.Fatalf("batch answer is not JSON: %v: %s", err, rec.Body.String())
		}
	}
	return a, rec
}

func (e *feedEnv) newFile(path, name, content string) {
	e.t.Helper()
	e.ok("POST", "/api/fs/new", fmt.Sprintf(`{"path":%q,"name":%q,"type":"file","content":%q}`, path, name, content))
}

func eventLines(evs []storage.ChangeEvent) []string {
	var out []string
	for _, ev := range evs {
		out = append(out, ev.Op+" "+ev.Path+" "+ev.From)
	}
	return out
}

func TestBatch_RunsInOrderAndJournalsLikeTheSingleCalls(t *testing.T) {
	setup := func(e *feedEnv) {
		e.newFile("/", "r.txt", "to rename")
		e.newFile("/", "c.txt", "to cut")
		e.newFile("/", "k.txt", "to copy")
		e.newFile("/", "t.txt", "to trash")
		e.newFile("/", "o.txt", "overwriter")
		e.newFile("/", "victim.txt", "victim")
	}
	ops := `[
	  {"id":"a1","op":"mkdir","path":"/d"},
	  {"id":"a2","op":"rename","src":"/r.txt","name":"renamed.txt"},
	  {"id":"a3","op":"cut","src":"/c.txt","dest":"/d"},
	  {"id":"a4","op":"copy","src":"/k.txt","dest":"/d/copied.txt"},
	  {"id":"a5","op":"trash","path":"/t.txt"},
	  {"id":"a6","op":"cut","src":"/o.txt","dest":"/victim.txt","overwrite":true}
	]`

	batched := newFeedEnv(t, storage.Options{})
	setup(batched)
	_, base := batched.store.Journal().State()
	ans, rec := batched.batch(`{"ops":`+ops+`}`, nil)
	if rec.Code != http.StatusOK || ans.Applied != 6 || ans.Stopped || len(ans.Results) != 6 {
		t.Fatalf("batch: HTTP %d %s", rec.Code, rec.Body.String())
	}
	for i, r := range ans.Results {
		if r.ID != fmt.Sprintf("a%d", i+1) || !r.OK || r.Status != 200 || r.Code != "" {
			t.Fatalf("result %d = %+v", i, r)
		}
	}
	if ans.Results[1].ETag == "" || ans.Results[2].ETag == "" {
		t.Fatalf("rename and cut results carry the new etag: %+v", ans.Results)
	}
	if id, _ := ans.Results[4].Item["id"].(string); id == "" || ans.Results[4].Item["original_path"] != "/t.txt" {
		t.Fatalf("trash result item = %v", ans.Results[4].Item)
	}
	if ans.Results[5].ReplacedTrashID == "" {
		t.Fatalf("cut with overwrite should name the replaced item: %+v", ans.Results[5])
	}
	batchEvents := eventLines(batched.feed(fmt.Sprintf("?since=%d", base)).Events)

	// the same operations as single calls give the same journal
	single := newFeedEnv(t, storage.Options{})
	setup(single)
	_, base2 := single.store.Journal().State()
	single.ok("POST", "/api/fs/mkdir", `{"path":"/d"}`)
	single.ok("POST", "/api/fs/rename", `{"src":"/r.txt","new_name":"renamed.txt"}`)
	single.ok("POST", "/api/fs/cut", `{"src":"/c.txt","dest":"/d","overwrite":false}`)
	single.ok("POST", "/api/fs/copy", `{"src":"/k.txt","dest":"/d/copied.txt"}`)
	single.ok("POST", "/api/fs/trash", `{"path":"/t.txt","permanent":false}`)
	single.ok("POST", "/api/fs/cut", `{"src":"/o.txt","dest":"/victim.txt","overwrite":true}`)
	singleEvents := eventLines(single.feed(fmt.Sprintf("?since=%d", base2)).Events)
	if strings.Join(batchEvents, "|") != strings.Join(singleEvents, "|") || len(batchEvents) == 0 {
		t.Fatalf("journal differs.\n batch:  %v\n single: %v", batchEvents, singleEvents)
	}
}

func TestBatch_FailuresCarryTheStatusAndCodeOfTheSingleRoute(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.newFile("/", "a.txt", "A")
	e.newFile("/", "b.txt", "B")
	etag := e.do("GET", "/api/fs/properties?path=/a.txt", "", nil).Header().Get("ETag")
	_ = etag
	ans, _ := e.batch(`{"ops":[
	  {"id":"1","op":"mkdir","path":"/ok"},
	  {"id":"2","op":"rename","src":"/missing.txt","dest":"/x.txt"},
	  {"id":"3","op":"cut","src":"/a.txt","dest":"/b.txt"},
	  {"id":"4","op":"rename","src":"/a.txt","dest":"/a2.txt","if_match":"\"stale\""},
	  {"id":"5","op":"frobnicate","path":"/a.txt"},
	  {"id":"6","op":"trash"},
	  {"id":"7","op":"mkdir","path":"/ok"}
	]}`, nil)
	want := []struct {
		ok     bool
		status int
		code   string
	}{{true, 200, ""}, {false, 404, "not_found"}, {false, 409, "destination_exists"}, {false, 412, "etag_mismatch"},
		{false, 400, "unknown_op"}, {false, 400, ""}, {false, 409, "destination_exists"}}
	if len(ans.Results) != len(want) || ans.Applied != 1 || ans.Stopped {
		t.Fatalf("answer = %+v", ans)
	}
	for i, w := range want {
		r := ans.Results[i]
		if r.OK != w.ok || r.Status != w.status || r.Code != w.code {
			t.Fatalf("result %d = %+v, want ok=%v status=%d code=%q", i+1, r, w.ok, w.status, w.code)
		}
		if !w.ok && r.Error == "" {
			t.Fatalf("result %d has no error text", i+1)
		}
	}
	if !e.store.ItemExists("/a.txt") || !e.store.ItemExists("/b.txt") {
		t.Fatal("a failed operation changed something")
	}
}

func TestBatch_StopOnErrorSkipsTheRest(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	body := `{"stop_on_error":%v,"ops":[
	  {"id":"1","op":"mkdir","path":"/one"},
	  {"id":"2","op":"rename","src":"/nope","dest":"/other"},
	  {"id":"3","op":"mkdir","path":"/three"}]}`

	ans, _ := e.batch(fmt.Sprintf(body, true), nil)
	if ans.Applied != 1 || !ans.Stopped || len(ans.Results) != 3 {
		t.Fatalf("answer = %+v", ans)
	}
	if r := ans.Results[2]; r.ID != "3" || r.OK || !r.Skipped || r.Status != 0 {
		t.Fatalf("skipped result = %+v", r)
	}
	if e.store.ItemExists("/three") {
		t.Fatal("an op after the failure ran")
	}

	e2 := newFeedEnv(t, storage.Options{})
	ans, _ = e2.batch(fmt.Sprintf(body, false), nil)
	if ans.Applied != 2 || ans.Stopped || ans.Results[2].Skipped || !ans.Results[2].OK || !e2.store.ItemExists("/three") {
		t.Fatalf("without stop_on_error: %+v", ans)
	}
}

func TestBatch_ReplayOfTheWholeRequestRunsNothingAgain(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.newFile("/", "a.txt", "A")
	body := `{"ops":[{"id":"1","op":"rename","src":"/a.txt","dest":"/b.txt"},{"id":"2","op":"mkdir","path":"/d"}]}`
	_, base := e.store.Journal().State()
	first, rec1 := e.batch(body, withKey("queue-7"))
	if first.Applied != 2 {
		t.Fatalf("first: %s", rec1.Body.String())
	}
	_, mid := e.store.Journal().State()
	again, rec2 := e.batch(body, withKey("queue-7"))
	if rec2.Header().Get("Idempotent-Replayed") != "true" || rec2.Body.String() != rec1.Body.String() || again.Applied != 2 {
		t.Fatalf("replay: replayed=%q body %s", rec2.Header().Get("Idempotent-Replayed"), rec2.Body.String())
	}
	if _, now := e.store.Journal().State(); now != mid || mid == base {
		t.Fatalf("seq %d -> %d -> %d: the replay must not journal anything", base, mid, now)
	}
	// another batch under the same key is refused
	_, rec3 := e.batch(`{"ops":[{"op":"mkdir","path":"/other"}]}`, withKey("queue-7"))
	expectCode(t, rec3, http.StatusUnprocessableEntity, "idempotency_key_reuse")
}

func TestBatch_PerOperationKeysLetACutOffBatchBeSentAgainWhole(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.newFile("/", "a.txt", "A")
	e.newFile("/", "b.txt", "B")
	op1 := `{"id":"1","op":"rename","src":"/a.txt","dest":"/a2.txt","key":"op-1"}`
	op2 := `{"id":"2","op":"rename","src":"/b.txt","dest":"/b2.txt","key":"op-2"}`
	op3 := `{"id":"3","op":"mkdir","path":"/d","key":"op-3"}`

	// the first send got only as far as op 1 (say the connection dropped)
	part, _ := e.batch(`{"ops":[`+op1+`]}`, nil)
	if part.Applied != 1 || part.Results[0].Replayed {
		t.Fatalf("partial run: %+v", part)
	}
	_, mid := e.store.Journal().State()

	whole, _ := e.batch(`{"ops":[`+op1+`,`+op2+`,`+op3+`]}`, nil)
	if whole.Applied != 3 || !whole.Results[0].Replayed || whole.Results[1].Replayed || whole.Results[2].Replayed {
		t.Fatalf("resend: %+v", whole)
	}
	if whole.Results[0].ETag != part.Results[0].ETag || whole.Results[0].ETag == "" {
		t.Fatalf("the replayed op should return the stored answer: %+v vs %+v", whole.Results[0], part.Results[0])
	}
	evs := e.feed(fmt.Sprintf("?since=%d", mid)).Events
	if got := eventLines(evs); len(got) != 2 {
		t.Fatalf("resend journaled %v, want only op 2 and op 3", got)
	}

	// sending it once more runs nothing
	_, before := e.store.Journal().State()
	again, _ := e.batch(`{"ops":[`+op1+`,`+op2+`,`+op3+`]}`, nil)
	if _, after := e.store.Journal().State(); after != before || again.Applied != 3 {
		t.Fatalf("third send changed the journal (%d -> %d) or failed: %+v", before, after, again)
	}

	// the key is the single route's key too
	rec := e.do("POST", "/api/fs/mkdir", `{"path":"/d"}`, withKey("op-3"))
	if rec.Code != http.StatusOK || rec.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("single replay of a batch op's key: HTTP %d replayed=%q", rec.Code, rec.Header().Get("Idempotent-Replayed"))
	}

	// the same key for another operation
	clash, _ := e.batch(`{"ops":[{"id":"x","op":"mkdir","path":"/elsewhere","key":"op-3"},{"id":"y","op":"mkdir","path":"/e2","key":"bad key"}]}`, nil)
	if clash.Results[0].Status != 422 || clash.Results[0].Code != "idempotency_key_reuse" || e.store.ItemExists("/elsewhere") {
		t.Fatalf("key reuse: %+v", clash.Results[0])
	}
	if clash.Results[1].Status != 400 || clash.Results[1].Code != "invalid_idempotency_key" {
		t.Fatalf("invalid key: %+v", clash.Results[1])
	}
}

func TestBatch_RefusalsAreStoredPerOperationKey(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	op := `{"id":"1","op":"rename","src":"/gone.txt","dest":"/x.txt","key":"k-refused"}`
	first, _ := e.batch(`{"ops":[`+op+`]}`, nil)
	e.newFile("/", "gone.txt", "now it exists")
	second, _ := e.batch(`{"ops":[`+op+`]}`, nil)
	if first.Results[0].Status != 404 || second.Results[0].Status != 404 || !second.Results[0].Replayed || !e.store.ItemExists("/gone.txt") {
		t.Fatalf("a refusal is replayed like a success: %+v / %+v", first.Results[0], second.Results[0])
	}
}

func TestBatch_Limits(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	op := `{"op":"mkdir","path":"/m%d"}`
	build := func(n int) string {
		ops := make([]string, n)
		for i := range ops {
			ops[i] = fmt.Sprintf(op, i)
		}
		return `{"ops":[` + strings.Join(ops, ",") + `]}`
	}

	_, rec := e.batch(build(501), nil)
	expectCode(t, rec, http.StatusBadRequest, "too_many_ops")
	if e.store.ItemExists("/m0") {
		t.Fatal("a refused batch ran something")
	}
	ans, rec := e.batch(build(500), nil)
	if rec.Code != http.StatusOK || ans.Applied != 500 {
		t.Fatalf("500 ops: HTTP %d applied %d", rec.Code, ans.Applied)
	}

	_, rec = e.batch(`{"ops":[{"op":"mkdir","path":"/`+strings.Repeat("x", 1<<20)+`"}]}`, nil)
	expectCode(t, rec, http.StatusRequestEntityTooLarge, "request_too_large")
	_, rec = e.batch(`{"ops":[{"op":"mkdir","path":"/`+strings.Repeat("x", 1<<20)+`"}]}`, withKey("big"))
	expectCode(t, rec, http.StatusRequestEntityTooLarge, "request_too_large")

	_, rec = e.batch(`{"ops":[]}`, nil)
	expectCode(t, rec, http.StatusBadRequest, "invalid_request")
	_, rec = e.batch(`not json`, nil)
	expectCode(t, rec, http.StatusBadRequest, "")
	expectCode(t, e.do("GET", "/api/fs/batch", "", nil), http.StatusMethodNotAllowed, "")
}

func TestBatch_NeedsAuthentication(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.token = "wrong"
	_, rec := e.batch(`{"ops":[{"op":"mkdir","path":"/x"}]}`, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("HTTP %d, want 401", rec.Code)
	}
}

func TestOrigin_FeedEventsNameTheKeyOfTheRequestThatCausedThem(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	_, base := e.store.Journal().State()
	since := func() []storage.ChangeEvent {
		return e.feed(fmt.Sprintf("?since=%d", base)).Events
	}

	e.ok("POST", "/api/fs/mkdir", `{"path":"/plain"}`) // no key: no origin
	if rec := e.do("GET", fmt.Sprintf("/api/fs/changes?since=%d", base), "", nil); strings.Contains(rec.Body.String(), `"origin"`) {
		t.Fatalf("an event without an origin must not carry the field: %s", rec.Body.String())
	}

	if rec := e.do("POST", "/api/fs/mkdir", `{"path":"/keyed"}`, withKey("single-1")); rec.Code != http.StatusOK {
		t.Fatalf("HTTP %d", rec.Code)
	}
	e.newFile("/", "r.txt", "r")
	e.do("POST", "/api/fs/rename", `{"src":"/r.txt","dest":"/r2.txt"}`, withKey("single-2"))
	e.do("POST", "/api/fs/mkdir", `{"path":"/keyed"}`, withKey("single-1")) // replay: nothing new
	evs := since()
	got := map[string]string{}
	for _, ev := range evs {
		got[ev.Path] = ev.Origin
	}
	if got["/plain"] != "" || got["/keyed"] != "single-1" || got["/r2.txt"] != "single-2" || got["/r.txt"] != "" {
		t.Fatalf("origins = %v (events %v)", got, eventLines(evs))
	}
	if len(evs) != 4 { // plain, keyed, r.txt (new file, no key), r2.txt (rename)
		t.Fatalf("events = %v", eventLines(evs))
	}
}

func TestOrigin_BatchOperationsUseTheirOwnKeyElseTheBatchKey(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	_, base := e.store.Journal().State()
	ans, _ := e.batch(`{"ops":[
	  {"id":"1","op":"mkdir","path":"/own","key":"op-key"},
	  {"id":"2","op":"mkdir","path":"/inherited"}]}`, withKey("batch-key"))
	if ans.Applied != 2 {
		t.Fatalf("answer = %+v", ans)
	}
	got := map[string]string{}
	for _, ev := range e.feed(fmt.Sprintf("?since=%d", base)).Events {
		got[ev.Path] = ev.Origin
	}
	if got["/own"] != "op-key" || got["/inherited"] != "batch-key" {
		t.Fatalf("origins = %v", got)
	}

	// without any key there is no origin
	ans, _ = e.batch(`{"ops":[{"op":"mkdir","path":"/anon"}]}`, nil)
	for _, ev := range e.feed(fmt.Sprintf("?since=%d", base)).Events {
		if ev.Path == "/anon" && ev.Origin != "" {
			t.Fatalf("origin = %q for a batch without keys", ev.Origin)
		}
	}
}
