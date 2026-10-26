package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"cloudvault/internal/storage"
)

func TestShutdown_WakesTheLongPollsSoItDoesNotWaitForThem(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/mkdir", `{"path":"/before"}`)
	epoch, seq := e.store.Journal().State()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: e.handler}
	go func() { _ = srv.Serve(ln) }()

	type answer struct {
		Epoch  string            `json:"epoch"`
		Seq    int64             `json:"seq"`
		Events []json.RawMessage `json:"events"`
		Reset  bool              `json:"reset"`
	}
	const polls = 5
	answers := make([]answer, polls)
	errs := make([]error, polls)
	started := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < polls; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest("GET", fmt.Sprintf("http://%s/api/fs/changes?since=%d&epoch=%s&wait=30", ln.Addr(), seq, epoch), nil)
			req.Header.Set("Authorization", "Bearer "+e.token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				errs[i] = err
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != 200 {
				errs[i] = fmt.Errorf("HTTP %d", resp.StatusCode)
				return
			}
			errs[i] = json.NewDecoder(resp.Body).Decode(&answers[i])
		}()
	}
	// wait until all of them are parked
	deadline := time.Now().Add(5 * time.Second)
	for e.store.Journal().WaitersNow() < polls {
		if time.Now().After(deadline) {
			t.Fatalf("only %d long-polls are waiting", e.store.Journal().WaitersNow())
		}
		time.Sleep(10 * time.Millisecond)
	}

	e.store.WakeJournalWaiters()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v (the long-polls were not woken)", err)
	}
	wg.Wait()
	if took := time.Since(started); took > 3*time.Second {
		t.Fatalf("shutdown with %d long-polls took %v, want well under the 30 s wait", polls, took)
	}
	for i := range answers {
		if errs[i] != nil {
			t.Fatalf("poll %d: %v", i, errs[i])
		}
		if a := answers[i]; a.Epoch != epoch || a.Seq != seq || len(a.Events) != 0 || a.Reset {
			t.Fatalf("poll %d answered %+v, want the same epoch and seq with no events", i, a)
		}
	}
	if n := e.store.Journal().WaitersNow(); n != 0 {
		t.Fatalf("%d waiting places still taken", n)
	}
}

func TestShutdown_ALongPollThatStartsAfterTheWakeAnswersAtOnce(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	_, seq := e.store.Journal().State()
	e.store.WakeJournalWaiters()
	start := time.Now()
	a := parseFeed(t, e.do("GET", fmt.Sprintf("/api/fs/changes?since=%d&wait=30", seq), "", nil))
	if time.Since(start) > 2*time.Second || len(a.Events) != 0 || a.Seq != seq {
		t.Fatalf("answer %+v after %v", a, time.Since(start))
	}
}
