package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/api"
	"cloudvault/internal/storage"
)

// feedEnv is a test server with its storage, for the change feed tests.
type feedEnv struct {
	t       *testing.T
	srv     *api.Server
	store   *storage.Storage
	handler http.Handler
	token   string
	root    string
}

func newFeedEnv(t *testing.T, opts storage.Options) *feedEnv {
	t.Helper()
	srv, store, handler, pass, root := setupTestServerWith(t, opts)
	return &feedEnv{t: t, srv: srv, store: store, handler: handler, token: loginAndGetToken(t, handler, pass), root: root}
}

func (e *feedEnv) do(method, target string, body string, headers map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+e.token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func (e *feedEnv) ok(method, target, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	rec := e.do(method, target, body, nil)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("%s %s: HTTP %d: %s", method, target, rec.Code, rec.Body.String())
	}
	return rec
}

type feedAnswer struct {
	Epoch  string                `json:"epoch"`
	Seq    int64                 `json:"seq"`
	Events []storage.ChangeEvent `json:"events"`
	Reset  bool                  `json:"reset"`
	More   bool                  `json:"more"`
}

func parseFeed(t *testing.T, rec *httptest.ResponseRecorder) feedAnswer {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("changes: HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var a feedAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		t.Fatalf("changes answer is not JSON: %v: %s", err, rec.Body.String())
	}
	return a
}

func (e *feedEnv) feed(query string) feedAnswer {
	e.t.Helper()
	return parseFeed(e.t, e.do(http.MethodGet, "/api/fs/changes"+query, "", nil))
}

func summary(evs []storage.ChangeEvent) string {
	var parts []string
	for _, ev := range evs {
		s := ev.Op + " " + ev.Path
		if ev.From != "" {
			s += " <- " + ev.From
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "; ")
}

func TestChanges_BootstrapGivesEpochAndSeqWithoutEvents(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	rec := e.do(http.MethodGet, "/api/fs/changes", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"events":[]`) {
		t.Fatalf("events must be an empty list, not null: %s", rec.Body.String())
	}
	a := parseFeed(t, rec)
	if len(a.Epoch) != 32 || a.Seq != 0 || a.Reset || a.More || len(a.Events) != 0 {
		t.Fatalf("bootstrap = %+v", a)
	}

	e.ok(http.MethodPost, "/api/fs/new", `{"path":"/","name":"a.txt","type":"file"}`)
	b := e.feed("") // still a bootstrap: no events, only the position
	if b.Epoch != a.Epoch || b.Seq != 1 || len(b.Events) != 0 {
		t.Fatalf("second bootstrap = %+v", b)
	}
	// epoch is ignored when there is no position to continue from
	if c := e.feed("?epoch=" + strings.Repeat("0", 32)); c.Reset {
		t.Fatalf("bootstrap with a foreign epoch must not reset: %+v", c)
	}
}

func TestChanges_EveryRouteLeavesTheRightEvent(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	epoch := e.feed("").Epoch
	var since int64
	step := func(name, want string, do func()) {
		t.Helper()
		do()
		a := e.feed(fmt.Sprintf("?since=%d&epoch=%s", since, epoch))
		if a.Reset {
			t.Fatalf("%s: unexpected reset", name)
		}
		if got := summary(a.Events); got != want {
			t.Fatalf("%s: events = [%s], want [%s]", name, got, want)
		}
		for i, ev := range a.Events {
			if ev.Seq != since+int64(i)+1 {
				t.Fatalf("%s: event %d has seq %d, want %d", name, i, ev.Seq, since+int64(i)+1)
			}
		}
		if a.Seq != since+int64(len(a.Events)) {
			t.Fatalf("%s: seq %d after %d events from %d", name, a.Seq, len(a.Events), since)
		}
		since = a.Seq
	}

	step("new file", "add /a.txt", func() { e.ok("POST", "/api/fs/new", `{"path":"/","name":"a.txt","type":"file","content":"hi"}`) })
	step("mkdir", "add /d", func() { e.ok("POST", "/api/fs/mkdir", `{"path":"/d"}`) })
	step("save content", "change /a.txt", func() { e.ok("POST", "/api/fs/content", `{"path":"/a.txt","content":"hello"}`) })
	step("touch", "change /a.txt", func() { e.ok("POST", "/api/fs/touch", `{"path":"/a.txt","mtime_ms":1700000000000}`) })
	step("rename", "rename /b.txt <- /a.txt", func() { e.ok("POST", "/api/fs/rename", `{"src":"/a.txt","dest":"/b.txt"}`) })
	step("copy", "add /d/b.txt", func() { e.ok("POST", "/api/fs/copy", `{"src":"/b.txt","dest":"/d"}`) })
	step("cut", "rename /d/c.txt <- /b.txt", func() { e.ok("POST", "/api/fs/cut", `{"src":"/b.txt","dest":"/d/c.txt"}`) })
	step("mkdir again", "add /e", func() { e.ok("POST", "/api/fs/mkdir", `{"path":"/e"}`) })
	step("cut many", "rename /e/d <- /d", func() { e.ok("POST", "/api/fs/cut", `{"paths":["/d"],"dest":"/e"}`) })
}

func TestChanges_TrashRestoreAndDeleteRoutes(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"t.txt","type":"file","content":"x"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"p.txt","type":"file","content":"x"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"q.txt","type":"file","content":"x"}`)
	_, base := e.store.Journal().State()

	rec := e.ok("POST", "/api/fs/trash", `{"path":"/t.txt"}`)
	var tr struct {
		Item storage.TrashItem `json:"item"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tr); err != nil {
		t.Fatal(err)
	}
	e.ok("POST", "/api/fs/trash/restore", fmt.Sprintf(`{"id":%q}`, tr.Item.ID))
	e.ok("POST", "/api/fs/permanent", `{"path":"/p.txt"}`)
	e.ok("POST", "/api/fs/trash", `{"path":"/q.txt","permanent":true}`)
	e.ok("POST", "/api/fs/trash", `{"path":"/t.txt"}`) // into the trash again
	e.ok("DELETE", "/api/fs/trash?all=true", "")       // emptying it is silent

	a := e.feed(fmt.Sprintf("?since=%d", base))
	want := "remove /t.txt; add /t.txt; remove /p.txt; remove /q.txt; remove /t.txt"
	if got := summary(a.Events); got != want {
		t.Fatalf("events = [%s], want [%s]", got, want)
	}
}

func TestChanges_UploadsAddThenChangeWithTheUploadETag(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	_, base := e.store.Journal().State()

	upload := func(name, content string) (etag string) {
		body, ctype := multipartUpload(t, [][2]string{{"path", "/in/new"}}, name, []byte(content))
		rec := e.do(http.MethodPost, "/api/fs/upload", body.String(), map[string]string{"Content-Type": ctype})
		if rec.Code != http.StatusOK {
			t.Fatalf("upload: HTTP %d: %s", rec.Code, rec.Body.String())
		}
		return decode(t, rec)["etag"].(string)
	}
	etag1 := upload("f.bin", "one")
	etag2 := upload("f.bin", "second version")

	a := e.feed(fmt.Sprintf("?since=%d", base))
	if got, want := summary(a.Events), "add /in; add /in/new; add /in/new/f.bin; change /in/new/f.bin"; got != want {
		t.Fatalf("events = [%s], want [%s]", got, want)
	}
	if a.Events[2].ETag != etag1 || a.Events[3].ETag != etag2 || a.Events[3].Size != 14 {
		t.Fatalf("upload events %+v do not carry the upload's etags %s / %s", a.Events[2:], etag1, etag2)
	}
}

func TestChanges_ResumableUploadRecordsOnceItIsComplete(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	_, base := e.store.Journal().State()
	body, ctype := multipartUpload(t, [][2]string{{"path", "/r"}, {"upload_id", "sess-1"}}, "big.bin", []byte("0123456789"))
	rec := e.do(http.MethodPost, "/api/fs/upload", body.String(), map[string]string{"Content-Type": ctype, "Upload-ID": "sess-1", "Upload-Length": "20"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("first chunk: HTTP %d: %s", rec.Code, rec.Body.String())
	}
	if n := len(e.feed(fmt.Sprintf("?since=%d", base)).Events); n > 1 { // at most the destination folder
		t.Fatalf("a partial upload recorded %d events", n)
	}
	rec = e.do(http.MethodPost, "/api/fs/upload", "0123456789", map[string]string{
		"Upload-ID": "sess-1", "Upload-Offset": "10", "Content-Type": "application/octet-stream"})
	if rec.Code != http.StatusOK {
		t.Fatalf("last chunk: HTTP %d: %s", rec.Code, rec.Body.String())
	}
	a := e.feed(fmt.Sprintf("?since=%d", base))
	last := a.Events[len(a.Events)-1]
	if last.Op != "add" || last.Path != "/r/big.bin" || last.Size != 20 || last.ETag != decode(t, rec)["etag"] {
		t.Fatalf("events = [%s], last %+v", summary(a.Events), last)
	}
}

func TestChanges_ResetCases(t *testing.T) {
	e := newFeedEnv(t, storage.Options{Journal: storage.JournalOptions{RingSize: 3}})
	for i := 1; i <= 5; i++ {
		e.ok("POST", "/api/fs/new", fmt.Sprintf(`{"path":"/","name":"f%d","type":"file"}`, i))
	}
	boot := e.feed("")
	if boot.Seq != 5 {
		t.Fatalf("seq = %d", boot.Seq)
	}
	for _, tc := range []struct{ name, query string }{
		{"different epoch", "?since=5&epoch=" + strings.Repeat("a", 32)},
		{"older than the ring", "?since=1"},
		{"in the future", "?since=6"},
	} {
		a := e.feed(tc.query)
		if !a.Reset || len(a.Events) != 0 || a.Epoch != boot.Epoch || a.Seq != 5 {
			t.Errorf("%s: %+v, want reset with the current position and no events", tc.name, a)
		}
	}
	// ring keeps 3..5: position 2 is the oldest one still continuable
	a := e.feed("?since=2&epoch=" + boot.Epoch)
	if a.Reset || summary(a.Events) != "add /f3; add /f4; add /f5" {
		t.Fatalf("since=2: %+v", a)
	}
	// limit and more
	a = e.feed("?since=2&limit=2")
	if a.Reset || len(a.Events) != 2 || !a.More || a.Events[1].Seq != 4 {
		t.Fatalf("limit=2: %+v", a)
	}
	a = e.feed("?since=4&limit=2")
	if len(a.Events) != 1 || a.More {
		t.Fatalf("last page: %+v", a)
	}
}

func TestChanges_LimitIsCappedAt5000(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	for i := 0; i < 5100; i++ {
		e.store.Journal().Append(storage.ChangeEvent{Op: storage.OpAdd, Path: "/x"})
	}
	a := e.feed("?since=0&limit=100000")
	if len(a.Events) != 5000 || !a.More {
		t.Fatalf("got %d events, more=%v; want 5000 and more", len(a.Events), a.More)
	}
	if a = e.feed("?since=0"); len(a.Events) != 1000 || !a.More {
		t.Fatalf("default limit gave %d events, want 1000", len(a.Events))
	}
}

func TestChanges_RejectsBadInputAndMethods(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	for _, q := range []string{"?since=abc", "?since=-1", "?wait=x", "?limit=1.5", "?wait=-3"} {
		expectCode(t, e.do(http.MethodGet, "/api/fs/changes"+q, "", nil), http.StatusBadRequest, "invalid_request")
	}
	if rec := e.do(http.MethodPost, "/api/fs/changes", "{}", nil); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST answered %d", rec.Code)
	}
	if rec := e.do(http.MethodHead, "/api/fs/changes?since=0&wait=30", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("HEAD answered %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/fs/changes", nil)
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	expectCode(t, rec, http.StatusUnauthorized, "no_password")
}

// longPoll runs the request against a real server, so that waiting and a
// disconnecting client behave as they do in production.
func (e *feedEnv) longPoll(ctx context.Context, ts *httptest.Server, query string) (feedAnswer, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/fs/changes"+query, nil)
	if err != nil {
		return feedAnswer{}, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	start := time.Now()
	resp, err := ts.Client().Do(req)
	if err != nil {
		return feedAnswer{}, time.Since(start), err
	}
	defer resp.Body.Close()
	var a feedAnswer
	if resp.StatusCode != http.StatusOK {
		return a, time.Since(start), fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	err = json.NewDecoder(resp.Body).Decode(&a)
	return a, time.Since(start), err
}

func TestChanges_LongPollWakesWhenAnEventArrives(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	ts := httptest.NewServer(e.handler)
	defer ts.Close()

	type result struct {
		a   feedAnswer
		d   time.Duration
		err error
	}
	done := make(chan result, 1)
	go func() {
		a, d, err := e.longPoll(context.Background(), ts, "?since=0&wait=20")
		done <- result{a, d, err}
	}()
	time.Sleep(200 * time.Millisecond)
	select {
	case r := <-done:
		t.Fatalf("answered before anything happened: %+v", r)
	default:
	}
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"wake.txt","type":"file"}`)
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatal(r.err)
		}
		if summary(r.a.Events) != "add /wake.txt" || r.d > 5*time.Second {
			t.Fatalf("answer after %v: %+v", r.d, r.a)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the waiting request was not woken by the event")
	}
}

func TestChanges_WaitEndsWithEmptyEventsWhenNothingHappens(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	ts := httptest.NewServer(e.handler)
	defer ts.Close()
	a, d, err := e.longPoll(context.Background(), ts, "?since=0&wait=1")
	if err != nil {
		t.Fatal(err)
	}
	if d < 900*time.Millisecond || d > 5*time.Second {
		t.Fatalf("a wait of 1s took %v", d)
	}
	if a.Reset || len(a.Events) != 0 || a.Seq != 0 || a.Events == nil {
		t.Fatalf("answer = %+v", a)
	}
}

func TestChanges_DisconnectCancelsTheWait(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	ts := httptest.NewServer(e.handler)
	defer ts.Close()
	j := e.store.Journal()

	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { _, _, err := e.longPoll(ctx, ts, "?since=0&wait=30"); errc <- err }()
	time.Sleep(200 * time.Millisecond)
	// one place is taken by the waiting request
	taken := 0
	for j.AcquireWaiter() {
		taken++
	}
	for range taken {
		j.ReleaseWaiter()
	}
	if taken != storage.MaxJournalWaiters-1 {
		t.Fatalf("%d places were free while one request waits, want %d", taken, storage.MaxJournalWaiters-1)
	}

	cancel()
	if err := <-errc; err == nil {
		t.Fatal("cancelled request reported success")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		n := 0
		for j.AcquireWaiter() {
			n++
		}
		for range n {
			j.ReleaseWaiter()
		}
		if n == storage.MaxJournalWaiters {
			return // the handler noticed the disconnect and let go of its place
		}
		if time.Now().After(deadline) {
			t.Fatalf("the waiting place was not released after the client disconnected (%d free)", n)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestChanges_TooManyWaitersAnswer429(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	j := e.store.Journal()
	for range storage.MaxJournalWaiters {
		if !j.AcquireWaiter() {
			t.Fatal("could not fill the waiting places")
		}
	}
	rec := e.do(http.MethodGet, "/api/fs/changes?since=0&wait=5", "", nil)
	expectCode(t, rec, http.StatusTooManyRequests, "rate_limited")
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("429 without Retry-After")
	}
	// requests that need no waiting still work
	if a := e.feed("?since=0"); a.Reset {
		t.Fatalf("%+v", a)
	}
	j.ReleaseWaiter()
	if rec := e.do(http.MethodGet, "/api/fs/changes?since=0&wait=1", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("after a place was freed: HTTP %d", rec.Code)
	}
}

func TestChanges_NothingFromCacheTrashOrTempAreaOverTheAPI(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	_, base := e.store.Journal().State()
	if err := os.MkdirAll(filepath.Join(e.root, ".cache", "thumbs"), 0755); err != nil {
		t.Fatal(err)
	}
	e.ok("POST", "/api/fs/new", `{"path":"/.cache/thumbs","name":"t.jpg","type":"file"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/","name":".cv-upload-x","type":"file"}`)
	if a := e.feed(fmt.Sprintf("?since=%d", base)); len(a.Events) != 0 {
		t.Fatalf("events = [%s], want none", summary(a.Events))
	}
}

func TestChanges_AFileDroppedIntoAListedFolderReachesTheFeedAfterARescan(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/mkdir", `{"path":"/docs"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/docs","name":"a.txt","type":"file"}`)
	listing := e.do("GET", "/api/fs/list?path=/docs", "", nil) // a client looks at the folder
	epoch, base := parseFeedPosition(t, listing)

	if err := os.WriteFile(filepath.Join(e.root, "docs", "dropped.txt"), []byte("outside"), 0644); err != nil {
		t.Fatal(err)
	}
	if a := e.feed(fmt.Sprintf("?since=%d&epoch=%s", base, epoch)); len(a.Events) != 0 {
		t.Fatalf("the feed knew about it before any rescan: %s", summary(a.Events))
	}
	if res := e.store.RescanOnce(context.Background()); res.Events != 1 {
		t.Fatalf("rescan result %+v", res)
	}
	a := e.feed(fmt.Sprintf("?since=%d&epoch=%s", base, epoch))
	if summary(a.Events) != "add /docs/dropped.txt" || a.Events[0].Size != 7 || a.Events[0].ETag == "" {
		t.Fatalf("events = %+v", a.Events)
	}
	// the listing the client holds is no longer current
	if again := e.do("GET", "/api/fs/list?path=/docs", "", map[string]string{"If-None-Match": listing.Header().Get("ETag")}); again.Code != 200 {
		t.Fatalf("stale ETag answered %d", again.Code)
	}
}

func parseFeedPosition(t *testing.T, rec *httptest.ResponseRecorder) (string, int64) {
	t.Helper()
	epoch, seq := position(t, rec.Header())
	return epoch, seq
}
