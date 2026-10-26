package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"testing"

	"cloudvault/internal/storage"
)

func position(t *testing.T, h http.Header) (epoch string, seq int64) {
	t.Helper()
	epoch = h.Get("X-CloudVault-Epoch")
	var err error
	if seq, err = strconv.ParseInt(h.Get("X-CloudVault-Seq"), 10, 64); err != nil || len(epoch) != 32 {
		t.Fatalf("missing or bad journal position headers: epoch %q seq %q", epoch, h.Get("X-CloudVault-Seq"))
	}
	return epoch, seq
}

func TestListAndPropertiesSendEpochAndSeq(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"a.txt","type":"file","content":"x"}`)
	boot := e.feed("")

	list := e.ok("GET", "/api/fs/list?path=/", "")
	epoch, seq := position(t, list.Header())
	if epoch != boot.Epoch || seq != boot.Seq {
		t.Fatalf("list position %s/%d, journal %s/%d", epoch, seq, boot.Epoch, boot.Seq)
	}

	props := e.ok("GET", "/api/fs/properties?path=/a.txt", "")
	if pe, ps := position(t, props.Header()); pe != boot.Epoch || ps != boot.Seq {
		t.Fatalf("properties position %s/%d, journal %s/%d", pe, ps, boot.Epoch, boot.Seq)
	}

	// it moves with the journal
	e.ok("POST", "/api/fs/mkdir", `{"path":"/d"}`)
	if _, s2 := position(t, e.ok("GET", "/api/fs/list?path=/", "").Header()); s2 != seq+1 {
		t.Fatalf("seq after a change = %d, want %d", s2, seq+1)
	}
}

func TestNotModifiedAnswersCarryTheJournalPosition(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/mkdir", `{"path":"/sub"}`)
	first := e.ok("GET", "/api/fs/list?path=/sub", "")
	etag := first.Header().Get("ETag")
	_, seq1 := position(t, first.Header())

	// a change somewhere else moves the journal but not this listing
	e.ok("POST", "/api/fs/mkdir", `{"path":"/other"}`)

	second := e.do("GET", "/api/fs/list?path=/sub", "", map[string]string{"If-None-Match": etag})
	if second.Code != http.StatusNotModified {
		t.Fatalf("HTTP %d, want 304", second.Code)
	}
	ep, seq2 := position(t, second.Header())
	if ep != first.Header().Get("X-CloudVault-Epoch") || seq2 != seq1+1 {
		t.Fatalf("304 position %s/%d, want the current %d", ep, seq2, seq1+1)
	}
}

// The listing must be at least as new as the seq it reports: with the seq read
// first, every change numbered up to it is already on disk when the folder is
// read. Reading the seq after the folder would let a listing miss changes its
// own header claims to contain.
func TestListingContainsEveryChangeUpToItsSeq(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	const files = 400

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range files {
			if err := e.store.CreateFile(context.Background(), fmt.Sprintf("/f%04d.txt", i), []byte("x")); err != nil {
				t.Error(err)
				return
			}
		}
	}()

	check := func() int64 {
		rec := e.do("GET", "/api/fs/list?path=/", "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP %d", rec.Code)
		}
		_, seq := position(t, rec.Header())
		var items []struct{ Path string }
		if err := json.Unmarshal(rec.Body.Bytes(), &items); err != nil {
			t.Fatal(err)
		}
		listed := map[string]bool{}
		for _, it := range items {
			listed[it.Path] = true
		}
		zero := int64(0)
		res := e.store.Journal().Read(&zero, "", 1<<30)
		for _, ev := range res.Events {
			if ev.Seq <= seq && ev.Op == storage.OpAdd && !listed[ev.Path] {
				t.Fatalf("listing at seq %d lacks %s (added at seq %d)", seq, ev.Path, ev.Seq)
			}
		}
		return seq
	}
	var last int64
	for last < files {
		last = check()
	}
	wg.Wait()
}
