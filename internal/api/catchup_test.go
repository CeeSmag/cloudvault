package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"cloudvault/internal/storage"
)

// Step 6 of ITEM_IDS_PLAN.md: a client whose position is older than the ring
// (same epoch) catches up from the index (`feed-catchup`).

// newCatchupEnv is newIDEnv with a ring of only ring events.
func newCatchupEnv(t *testing.T, ring int) *feedEnv {
	t.Helper()
	e := newFeedEnv(t, storage.Options{Journal: storage.JournalOptions{RingSize: ring}})
	if err := e.store.OpenIndex(storage.IndexOptions{Logf: t.Logf}); err != nil {
		t.Fatal(err)
	}
	if err := e.store.WaitIndex(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.store.CloseIndex() })
	return e
}

type catchAnswer struct {
	Epoch   string                `json:"epoch"`
	Seq     int64                 `json:"seq"`
	Catchup bool                  `json:"catchup"`
	Events  []storage.ChangeEvent `json:"events"`
	Reset   bool                  `json:"reset"`
	More    bool                  `json:"more"`
}

func (e *feedEnv) catchup(query string) catchAnswer {
	e.t.Helper()
	rec := e.do(http.MethodGet, "/api/fs/changes"+query, "", nil)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("changes%s: HTTP %d: %s", query, rec.Code, rec.Body.String())
	}
	var a catchAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		e.t.Fatal(err)
	}
	return a
}

// position is the client's place: epoch and seq now.
func (e *feedEnv) here() (string, int64) {
	e.t.Helper()
	return e.store.Journal().State()
}

func (e *feedEnv) mustCatchUp(since int64, epoch string, extra string) catchAnswer {
	e.t.Helper()
	a := e.catchup(fmt.Sprintf("?since=%d&epoch=%s&catchup=1%s", since, epoch, extra))
	if a.Reset || !a.Catchup {
		e.t.Fatalf("no catch-up: %+v", a)
	}
	return a
}

func byID(evs []storage.ChangeEvent) map[string]storage.ChangeEvent {
	m := map[string]storage.ChangeEvent{}
	for _, ev := range evs {
		m[ev.ID] = ev
	}
	return m
}

// seed makes a small tree and returns the position a client holds after it.
func seedForCatchup(e *feedEnv) (epoch string, since int64) {
	e.ok("POST", "/api/fs/mkdir", `{"path":"/A"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/A","name":"x.txt","type":"file","content":"xx"}`)
	for _, n := range []string{"keep", "gone", "trashme", "outside"} {
		e.ok("POST", "/api/fs/new", fmt.Sprintf(`{"path":"/","name":"%s.txt","type":"file","content":"%s"}`, n, n))
	}
	e.ok("GET", "/api/fs/list?path=/", "") // watched by the rescan
	return e.here()
}

func TestCatchup_AClientFarBehindGetsWhatChangedInsteadOfAReset(t *testing.T) {
	e := newCatchupEnv(t, 5)
	epoch, since := seedForCatchup(e)
	x, a := e.idOfPath("/A/x.txt"), e.idOfPath("/A")
	gone, trashed, outside := e.idOfPath("/gone.txt"), e.idOfPath("/trashme.txt"), e.idOfPath("/outside.txt")

	e.ok("POST", "/api/fs/rename", fmt.Sprintf(`{"id":%q,"name":"y.txt"}`, x))
	e.ok("POST", "/api/fs/rename", `{"src":"/A","dest":"/B"}`)
	e.ok("POST", "/api/fs/permanent", fmt.Sprintf(`{"id":%q}`, gone))
	e.ok("POST", "/api/fs/trash", fmt.Sprintf(`{"id":%q}`, trashed))
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"n.txt","type":"file","content":"n"}`)
	n := e.idOfPath("/n.txt")
	if err := os.Remove(filepath.Join(e.root, "outside.txt")); err != nil {
		t.Fatal(err)
	}
	if res := e.store.RescanOnce(context.Background()); res.Events == 0 {
		t.Fatalf("the rescan found nothing: %+v", res)
	}

	// without catchup=1 it is the old answer
	old := e.catchup(fmt.Sprintf("?since=%d&epoch=%s", since, epoch))
	if !old.Reset || old.Catchup || len(old.Events) != 0 {
		t.Fatalf("without catchup=1: %+v", old)
	}

	ans := e.mustCatchUp(since, epoch, "")
	_, now := e.here()
	if ans.More || ans.Seq != now || ans.Epoch != epoch {
		t.Errorf("seq/more: %+v (journal at %d)", ans, now)
	}
	got := byID(ans.Events)
	if len(got) != len(ans.Events) {
		t.Errorf("an item twice: %s", summary(ans.Events))
	}
	check := func(id, op, path string) {
		t.Helper()
		ev, ok := got[id]
		if !ok || ev.Op != op || ev.Path != path {
			t.Errorf("event for %s = %+v (%v), want %s %s; all: %s", id, ev, ok, op, path, summary(ans.Events))
		}
	}
	check(x, "add", "/B/y.txt")
	check(a, "add", "/B")
	check(gone, "remove", "/gone.txt")
	check(trashed, "remove", "/trashme.txt")
	check(outside, "remove", "/outside.txt")
	check(n, "add", "/n.txt")
	if ev := got[x]; ev.ParentID != a || ev.Size != 2 || ev.ETag == "" || ev.IsDir || ev.MtimeMs == 0 || ev.From != "" || ev.Origin != "" {
		t.Errorf("y.txt event: %+v", ev)
	}
	if ev := got[a]; !ev.IsDir || ev.ParentID != e.store.RootID() || ev.ETag != "" {
		t.Errorf("B event: %+v", ev)
	}
	if ev := got[gone]; ev.ParentID != e.store.RootID() {
		t.Errorf("remove without a parent id: %+v", ev)
	}
	if _, has := got[e.idOfPath("/keep.txt")]; has {
		t.Errorf("an unchanged item is listed: %s", summary(ans.Events))
	}
	for i := 1; i < len(ans.Events); i++ {
		if ans.Events[i].Seq < ans.Events[i-1].Seq {
			t.Errorf("not in order: %s", summary(ans.Events))
		}
	}
	// the client continues from the ring without a gap
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"after.txt","type":"file"}`)
	next := e.feed(fmt.Sprintf("?since=%d&epoch=%s", ans.Seq, epoch))
	if next.Reset || summary(next.Events) != "add /after.txt" {
		t.Errorf("after the catch-up: %+v", next)
	}
}

func TestCatchup_APathThatChangedIsAnAddWithTheNewPathAndAFolderIsOneEvent(t *testing.T) {
	e := newCatchupEnv(t, 3)
	e.ok("POST", "/api/fs/mkdir", `{"path":"/A"}`)
	e.ok("POST", "/api/fs/mkdir", `{"path":"/A/deep"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/A/deep","name":"f.txt","type":"file"}`)
	epoch, since := e.here()
	e.ok("POST", "/api/fs/rename", `{"src":"/A","dest":"/Z"}`)
	for i := range 4 { // push the ring on
		e.ok("POST", "/api/fs/new", fmt.Sprintf(`{"path":"/","name":"f%d.txt","type":"file"}`, i))
	}
	ans := e.mustCatchUp(since, epoch, "")
	got := byID(ans.Events)
	if ev := got[e.idOfPath("/Z")]; ev.Op != "add" || ev.Path != "/Z" || !ev.IsDir {
		t.Errorf("renamed folder: %+v", ev)
	}
	if _, has := got[e.idOfPath("/Z/deep/f.txt")]; has {
		t.Errorf("a child of the renamed folder is listed: %s", summary(ans.Events))
	}
}

func TestCatchup_APageNeverSplitsAGroupAndTheLastSeqLetsTheClientContinue(t *testing.T) {
	e := newCatchupEnv(t, 4)
	epoch, since := e.here()
	for i := range 11 {
		e.ok("POST", "/api/fs/new", fmt.Sprintf(`{"path":"/","name":"f%02d.txt","type":"file"}`, i))
	}
	pos := since
	var all []storage.ChangeEvent
	pages := 0
	for {
		// the last pages may be within the ring: then the ring answers
		a := e.catchup(fmt.Sprintf("?since=%d&epoch=%s&catchup=1&limit=3", pos, epoch))
		if a.Reset {
			t.Fatalf("reset at %d", pos)
		}
		pages++
		if len(a.Events) > 3 {
			t.Fatalf("page of %d events", len(a.Events))
		}
		all = append(all, a.Events...)
		if !a.More {
			if _, now := e.here(); a.Seq != now {
				t.Fatalf("final seq %d, journal at %d", a.Seq, now)
			}
			break
		}
		last := a.Events[len(a.Events)-1].Seq
		if a.Catchup && a.Seq != last || last <= pos {
			t.Fatalf("seq of a page: %d after %d, last event %d", a.Seq, pos, last)
		}
		pos = last
		if pages > 20 {
			t.Fatal("does not end")
		}
	}
	if len(all) != 11 || pages < 4 || len(byID(all)) != 11 {
		t.Errorf("%d events in %d pages: %s", len(all), pages, summary(all))
	}
	// and it continues from the ring
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"last.txt","type":"file"}`)
	_, now := e.here()
	if a := e.feed(fmt.Sprintf("?since=%d&epoch=%s", now-1, epoch)); a.Reset || summary(a.Events) != "add /last.txt" {
		t.Errorf("ring after catch-up: %+v", a)
	}
}

func TestCatchup_OtherAnswersStayAReset(t *testing.T) {
	e := newCatchupEnv(t, 3)
	epoch, since := e.here()
	for i := range 6 {
		e.ok("POST", "/api/fs/new", fmt.Sprintf(`{"path":"/","name":"f%d.txt","type":"file"}`, i))
	}
	_, now := e.here()
	e.mustCatchUp(since, epoch, "") // the baseline works

	for name, q := range map[string]string{
		"other epoch":   fmt.Sprintf("?since=%d&epoch=%s&catchup=1", since, "0123456789abcdef0123456789abcdef"),
		"no epoch":      fmt.Sprintf("?since=%d&catchup=1", since),
		"ahead":         fmt.Sprintf("?since=%d&epoch=%s&catchup=1", now+5, epoch),
		"no catchup":    fmt.Sprintf("?since=%d&epoch=%s", since, epoch),
		"catchup=0":     fmt.Sprintf("?since=%d&epoch=%s&catchup=0", since, epoch),
		"in the ring":   "", // below: must be a plain answer, not a catch-up
		"without since": "?catchup=1",
	} {
		if name == "in the ring" {
			a := e.catchup(fmt.Sprintf("?since=%d&epoch=%s&catchup=1", now-1, epoch))
			if a.Reset || a.Catchup || len(a.Events) != 1 {
				t.Errorf("%s: %+v", name, a)
			}
			continue
		}
		a := e.catchup(q)
		switch name {
		case "without since":
			if a.Reset || a.Catchup {
				t.Errorf("%s: %+v", name, a)
			}
		default:
			if !a.Reset || a.Catchup || len(a.Events) != 0 {
				t.Errorf("%s: %+v", name, a)
			}
		}
	}
}

func TestCatchup_NotWhileTheIndexIsRebuilt(t *testing.T) {
	e := newFeedEnv(t, storage.Options{Journal: storage.JournalOptions{RingSize: 3}})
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
	epoch, since := e.here()
	for i := range 6 {
		e.ok("POST", "/api/fs/new", fmt.Sprintf(`{"path":"/","name":"g%d.txt","type":"file"}`, i))
	}
	if a := e.catchup(fmt.Sprintf("?since=%d&epoch=%s&catchup=1", since, epoch)); !a.Reset || a.Catchup {
		t.Fatalf("answered during the rebuild: %+v", a)
	}
	close(gate)
	if err := e.store.WaitIndex(); err != nil {
		t.Fatal(err)
	}
	// the rebuild raised the floor to where the journal was when it ended
	if a := e.catchup(fmt.Sprintf("?since=%d&epoch=%s&catchup=1", since, epoch)); !a.Reset {
		t.Fatalf("a client from before the rebuild got a catch-up: %+v", a)
	}
	_, after := e.here()
	for i := range 6 {
		e.ok("POST", "/api/fs/new", fmt.Sprintf(`{"path":"/","name":"h%d.txt","type":"file"}`, i))
	}
	e.mustCatchUp(after, epoch, "")
}

func TestCatchup_AnnouncedOnlyWithTheIndex(t *testing.T) {
	has := func(e *feedEnv) bool {
		feats, _ := e.json(e.ok("GET", "/api/ping", ""))["features"].([]any)
		return slices.Contains(feats, any("feed-catchup"))
	}
	off := newFeedEnv(t, storage.Options{})
	if has(off) {
		t.Error("feed-catchup announced without the index")
	}
	if !has(newCatchupEnv(t, 5)) {
		t.Error("feed-catchup not announced with the index")
	}
	// and without the index catchup=1 changes nothing
	epoch, since := off.here()
	a := off.catchup(fmt.Sprintf("?since=%d&epoch=%s&catchup=1", since, epoch))
	if a.Reset || a.Catchup {
		t.Errorf("without the index: %+v", a)
	}
}

// The usual operations all leave an ID on their events, so none of them takes the
// ability to catch up away.
func TestCatchup_OrdinaryOperationsKeepItAvailable(t *testing.T) {
	e := newCatchupEnv(t, 3)
	c := &integrityClient{t: t, handler: e.handler, token: e.token, root: e.root}
	epoch, since := e.here()
	e.ok("POST", "/api/fs/mkdir", `{"path":"/d"}`)
	e.ok("POST", "/api/fs/new", `{"path":"/d","name":"a.txt","type":"file","content":"a"}`)
	if rec := c.upload([][2]string{{"path", "/d"}}, "up.txt", []byte("hello"), nil); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	if rec := c.upload([][2]string{{"path", "/d"}}, "up.txt", []byte("hello again"), nil); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	e.ok("POST", "/api/fs/content", `{"path":"/d/a.txt","content":"changed"}`)
	e.ok("POST", "/api/fs/touch", `{"path":"/d/a.txt","mtime_ms":1700000000000}`)
	e.ok("POST", "/api/fs/copy", `{"src":"/d/a.txt","dest":"/d/b.txt"}`)
	e.ok("POST", "/api/fs/copy", `{"src":"/d/a.txt","dest":"/d/b.txt"}`) // over a file: replaced one goes to the trash
	e.ok("POST", "/api/fs/cut", `{"src":"/d/b.txt","dest":"/d/a.txt","overwrite":true}`)
	trash := e.json(e.ok("POST", "/api/fs/trash", `{"path":"/d/a.txt"}`))
	e.ok("POST", "/api/fs/trash/restore", fmt.Sprintf(`{"id":%q}`, str(trash["item"].(map[string]any), "id")))
	e.ok("POST", "/api/fs/rename", `{"src":"/d","dest":"/e"}`)
	ans := e.mustCatchUp(since, epoch, "")
	got := byID(ans.Events)
	if ev := got[e.idOfPath("/e/a.txt")]; ev.Op != "add" || ev.Path != "/e/a.txt" || ev.Size != 7 {
		t.Errorf("a.txt: %+v; all: %s", ev, summary(ans.Events))
	}
	if ev := got[e.idOfPath("/e/up.txt")]; ev.Op != "add" || ev.Path != "/e/up.txt" || ev.Size != 11 {
		t.Errorf("up.txt: %+v", ev)
	}
}

// An event is numbered and then its row is stamped. A catch-up that runs in
// between must not answer a seq at or past the event while the row still has its
// old number, or the client continues from the ring after the event and never
// hears about the change.
func TestCatchup_NeverAnswersPastAnEventWhoseRowIsNotStampedYet(t *testing.T) {
	e := newCatchupEnv(t, 3)
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"x.txt","type":"file","content":"x"}`)
	x := e.idOfPath("/x.txt")
	epoch, since := e.here()
	for i := range 5 { // the position is out of the ring
		e.ok("POST", "/api/fs/new", fmt.Sprintf(`{"path":"/","name":"f%d.txt","type":"file"}`, i))
	}

	reached, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	e.store.SetTestHooks(&storage.TestHooks{AfterEventNumbered: func(ev storage.ChangeEvent) {
		if ev.ID == x {
			once.Do(func() { close(reached) })
			<-release
		}
	}})
	done := make(chan struct{})
	go func() { // the rename of x is numbered, then waits before its row is stamped
		defer close(done)
		e.do("POST", "/api/fs/rename", fmt.Sprintf(`{"id":%q,"name":"y.txt"}`, x), nil)
	}()
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("the event was never numbered")
	}
	_, numbered := e.here() // the seq of the rename

	answer := make(chan catchAnswer, 1)
	go func() {
		answer <- e.catchup(fmt.Sprintf("?since=%d&epoch=%s&catchup=1", since, epoch))
	}()
	select {
	case a := <-answer: // it did not wait: it must not claim to know the rename
		checkCatchupAnswer(t, a, x, numbered)
	case <-time.After(150 * time.Millisecond): // it waits for the stamp
	}
	close(release)
	<-done
	select {
	case a := <-answer:
		checkCatchupAnswer(t, a, x, numbered)
	case <-time.After(5 * time.Second):
		t.Fatal("the catch-up never answered")
	}
}

func checkCatchupAnswer(t *testing.T, a catchAnswer, id string, numbered int64) {
	t.Helper()
	if a.Reset {
		return // a reset is always safe
	}
	for _, ev := range a.Events {
		if ev.ID == id && ev.Path == "/y.txt" {
			return
		}
	}
	if a.Seq >= numbered {
		t.Fatalf("answered seq %d (the rename is %d) without the renamed item: %s", a.Seq, numbered, summary(a.Events))
	}
}
