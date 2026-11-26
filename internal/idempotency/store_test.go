package idempotency

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func openStore(t *testing.T, dir string, now *time.Time, tune func(*Options)) *Store {
	t.Helper()
	opts := Options{Now: func() time.Time { return *now }}
	if tune != nil {
		tune(&opts)
	}
	st := NewStore(opts)
	if err := st.Open(filepath.Join(dir, "answers.log")); err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func finishWith(t *testing.T, st *Store, key, body string) {
	t.Helper()
	e, state := st.Begin(key, "fp-"+key)
	if state != StateStarted {
		t.Fatalf("Begin(%s) = %v, want started", key, state)
	}
	st.Finish(key, e, &Response{Status: http.StatusOK, Header: http.Header{"Etag": {"\"e\""}}, Body: []byte(body)})
}

func finishedEntry(t *testing.T, st *Store, key string) {
	t.Helper()
	e, state := st.Begin(key, "fp-"+key)
	if state != StateStarted {
		t.Fatalf("Begin(%s) = %v, want started", key, state)
	}
	st.Finish(key, e, &Response{Status: http.StatusOK, Header: http.Header{}, Body: []byte("ok")})
}

func TestStore_AnswersExpireAfterADay(t *testing.T) {
	t.Parallel()
	now := time.Unix(1_700_000_000, 0)
	st := NewStore(Options{Now: func() time.Time { return now }})
	finishedEntry(t, st, "k")

	now = now.Add(DefaultTTL - time.Second)
	if _, state := st.Begin("k", "fp-k"); state != StateReplay {
		t.Fatalf("just before TTL: state %v, want replay", state)
	}
	now = now.Add(2 * time.Second)
	e, state := st.Begin("k", "fp-k")
	if state != StateStarted {
		t.Fatalf("after TTL: state %v, want fresh start", state)
	}
	st.Finish("k", e, nil)
}

func TestStore_IsBoundedAndDropsOldestFinishedAnswer(t *testing.T) {
	t.Parallel()
	now := time.Unix(1_700_000_000, 0)
	st := NewStore(Options{Now: func() time.Time { return now }})
	for i := range DefaultMaxEntries + 500 {
		now = now.Add(time.Millisecond)
		finishedEntry(t, st, fmt.Sprintf("key-%d", i))
		if n := st.Size(); n > DefaultMaxEntries {
			t.Fatalf("store holds %d entries, cap is %d", n, DefaultMaxEntries)
		}
	}
	if _, state := st.Begin("key-0", "fp-key-0"); state != StateStarted {
		t.Fatalf("oldest key survived: state %v", state)
	}
	newest := fmt.Sprintf("key-%d", DefaultMaxEntries+499)
	if _, state := st.Begin(newest, "fp-"+newest); state != StateReplay {
		t.Fatalf("newest key dropped: state %v", state)
	}
}

func TestStore_RunningRequestsAreNeverEvicted(t *testing.T) {
	t.Parallel()
	st := NewStore(Options{})
	for i := range DefaultMaxEntries {
		if _, state := st.Begin(fmt.Sprintf("run-%d", i), "fp"); state != StateStarted {
			t.Fatalf("Begin %d = %v", i, state)
		}
	}
	if _, state := st.Begin("one-more", "fp"); state != StateFull {
		t.Fatalf("full store of running requests: state %v, want full", state)
	}
	if _, state := st.Begin("run-7", "fp"); state != StateRunning {
		t.Fatalf("repeat of running request: state %v, want running", state)
	}
	if _, state := st.Begin("run-7", "other"); state != StateMismatch {
		t.Fatalf("running request with other body: state %v, want mismatch", state)
	}
}

func TestValidKey(t *testing.T) {
	t.Parallel()
	for key, want := range map[string]bool{
		"a": true, "6f1c0e0e-8c0e-4f43-9a58-1f3d6d2d6b9a": true, "~!@#$%^&*()": true,
		"": false, "a b": false, "tab\t": false, "\x7f": false, "é": false,
		strings.Repeat("x", MaxKeyLen): true, strings.Repeat("x", MaxKeyLen+1): false,
	} {
		if got := ValidKey(key); got != want {
			t.Errorf("ValidKey(%q) = %v, want %v", key, got, want)
		}
	}
}

func TestStore_AnswersSurviveRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	st := openStore(t, dir, &now, nil)
	finishWith(t, st, "k1", `{"success":true}`)
	if _, state := st.Begin("running", "fp-running"); state != StateStarted {
		t.Fatalf("running: %v", state)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	now = now.Add(2 * time.Hour)
	st2 := openStore(t, dir, &now, nil)
	e, state := st2.Begin("k1", "fp-k1")
	if state != StateReplay {
		t.Fatalf("after restart: state %v, want replay", state)
	}
	if e.Response().Status != http.StatusOK || string(e.Response().Body) != `{"success":true}` || e.Response().Header.Get("ETag") != `"e"` {
		t.Fatalf("replayed answer differs: %+v", e.Response())
	}
	if _, state := st2.Begin("k1", "other"); state != StateMismatch {
		t.Fatalf("same key, other request: %v, want mismatch", state)
	}
	if _, state := st2.Begin("running", "fp-running"); state != StateStarted {
		t.Fatalf("running before restart: %v, want fresh start", state)
	}
}

func TestStore_AnswersAreSavedWithoutClosing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Now()
	st := openStore(t, dir, &now, nil)
	finishWith(t, st, "k", "x")
	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, _ := os.ReadFile(filepath.Join(dir, "answers.log"))
		if strings.Contains(string(raw), `"k":"k"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the answer was not written within the flush interval")
		}
		time.Sleep(10 * time.Millisecond)
	}
	info, _ := os.Stat(filepath.Join(dir, "answers.log"))
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v, want 0600", info.Mode().Perm())
	}
}

func TestStore_AnswersExpireAt24HoursAcrossRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	st := openStore(t, dir, &now, nil)
	finishWith(t, st, "k", "x")
	_ = st.Close()

	now = now.Add(24*time.Hour - time.Minute)
	st2 := openStore(t, dir, &now, nil)
	if _, state := st2.Begin("k", "fp-k"); state != StateReplay {
		t.Fatalf("just before 24 h: %v, want replay", state)
	}
	_ = st2.Close()

	now = now.Add(2 * time.Minute)
	st3 := openStore(t, dir, &now, nil)
	if st3.Size() != 0 {
		t.Fatalf("an expired answer was loaded (%d entries)", st3.Size())
	}
	e, state := st3.Begin("k", "fp-k")
	if state != StateStarted {
		t.Fatalf("after 24 h: %v, want fresh start", state)
	}
	st3.Finish("k", e, nil)
}

func TestStore_EntryCapEvictsOldestAndSurvivesRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	tune := func(o *Options) { o.MaxEntries = 5 }
	st := openStore(t, dir, &now, tune)
	for i := range 8 {
		now = now.Add(time.Second)
		finishWith(t, st, fmt.Sprintf("k%d", i), "x")
	}
	if n := st.Size(); n != 5 {
		t.Fatalf("%d entries, cap is 5", n)
	}
	_ = st.Close()
	st2 := openStore(t, dir, &now, tune)
	for i := 7; i >= 0; i-- {
		_, state := st2.Begin(fmt.Sprintf("k%d", i), fmt.Sprintf("fp-k%d", i))
		if want := i >= 3; (state == StateReplay) != want {
			t.Fatalf("k%d after restart: state %v, kept=%v want %v", i, state, state == StateReplay, want)
		}
	}
}

func TestStore_SizeCapEvictsOldest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	tune := func(o *Options) { o.MaxBytes = 100 }
	st := openStore(t, dir, &now, tune)
	body := strings.Repeat("x", 40)
	for i := range 5 {
		now = now.Add(time.Second)
		finishWith(t, st, fmt.Sprintf("k%d", i), body)
	}
	if st.bytes > 100 || st.Size() != 2 {
		t.Fatalf("%d entries, %d body bytes; want 2 entries within 100 bytes", st.Size(), st.bytes)
	}
	if _, state := st.Begin("k4", "fp-k4"); state != StateReplay {
		t.Fatalf("newest answer: %v", state)
	}
	if _, state := st.Begin("k0", "fp-k0"); state != StateStarted {
		t.Fatalf("oldest answer survived: %v", state)
	}
	_ = st.Close()
	st2 := openStore(t, dir, &now, tune)
	if st2.Size() != 2 || st2.bytes > 100 {
		t.Fatalf("after restart: %d entries, %d bytes", st2.Size(), st2.bytes)
	}
}

func TestStore_TornLastLineIsCutOff(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	st := openStore(t, dir, &now, nil)
	finishWith(t, st, "good", "x")
	_ = st.Close()

	path := filepath.Join(dir, "answers.log")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"k":"torn","f":"fp-torn","c":1,"x":99999999999999,"s":2`)
	_ = f.Close()

	st2 := openStore(t, dir, &now, nil)
	if _, state := st2.Begin("good", "fp-good"); state != StateReplay {
		t.Fatalf("answer before torn line: %v, want replay", state)
	}
	if _, state := st2.Begin("torn", "fp-torn"); state != StateStarted {
		t.Fatalf("torn answer: %v, want fresh start", state)
	}
	finishWith(t, st2, "after", "y")
	_ = st2.Close()
	st3 := openStore(t, dir, &now, nil)
	for _, k := range []string{"good", "after"} {
		if _, state := st3.Begin(k, "fp-"+k); state != StateReplay {
			t.Fatalf("%s after second restart: %v", k, state)
		}
	}
}

func TestStore_DamagedFileStartsEmpty(t *testing.T) {
	t.Parallel()
	for name, content := range map[string]string{
		"garbage":        "this is not json\nmore\n",
		"bad middle":     "{\"v\":1}\n{\"k\":\"a\",\"f\":\"f\",\"c\":1,\"x\":99999999999999,\"s\":200}\nnot json\n",
		"wrong version":  "{\"v\":9}\n",
		"empty file":     "",
		"binary garbage": "\x00\x01\x02\n\xff\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := filepath.Join(dir, "answers.log")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			now := time.Unix(1_700_000_000, 0)
			st := openStore(t, dir, &now, nil)
			if st.Size() != 0 {
				t.Fatalf("%d entries from damaged file", st.Size())
			}
			finishWith(t, st, "new", "x")
			_ = st.Close()
			st2 := openStore(t, dir, &now, nil)
			if _, state := st2.Begin("new", "fp-new"); state != StateReplay {
				t.Fatalf("answer saved after damaged start: %v", state)
			}
		})
	}
}

func TestStore_MissingFileStartsEmpty(t *testing.T) {
	t.Parallel()
	now := time.Now()
	st := openStore(t, filepath.Join(t.TempDir(), "not", "yet"), &now, nil)
	if st.Size() != 0 || !st.Persistent() {
		t.Fatalf("size %d persistent %v", st.Size(), st.Persistent())
	}
}

func TestStore_CompactionKeepsLiveAnswers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	tune := func(o *Options) { o.MaxEntries = 3 }
	st := openStore(t, dir, &now, tune)
	for i := range 6 {
		now = now.Add(time.Second)
		finishWith(t, st, fmt.Sprintf("k%d", i), "x")
	}
	jf := st.file
	jf.flush()
	before := jf.size
	jf.fmu.Lock()
	err := jf.compactLocked()
	jf.fmu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if jf.size >= before {
		t.Fatalf("compaction did not shrink file: %d -> %d", before, jf.size)
	}
	finishWith(t, st, "k6", "x")
	_ = st.Close()
	st2 := openStore(t, dir, &now, tune)
	for _, k := range []string{"k4", "k5", "k6"} {
		if _, state := st2.Begin(k, "fp-"+k); state != StateReplay {
			t.Fatalf("%s: %v", k, state)
		}
	}
}

func TestStore_SecondOpenOfSameFileIsRefused(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Now()
	_ = openStore(t, dir, &now, nil)
	st2 := NewStore(Options{})
	if err := st2.Open(filepath.Join(dir, "answers.log")); err == nil {
		t.Fatal("two stores opened the same file")
	}
	if st2.Persistent() {
		t.Fatal("failed open must not claim persistence")
	}
}

func TestStore_ConcurrentSameKeyRunsOnce(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Now()
	st := openStore(t, dir, &now, nil)
	var runs, replayed atomic.Int32
	release := make(chan struct{})
	started := make(chan struct{})
	var waitersReady sync.WaitGroup
	waitersReady.Add(19)

	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			countedWaiter := false
			for {
				e, state := st.Begin("same", "fp")
				switch state {
				case StateStarted:
					runs.Add(1)
					close(started)
					<-release
					st.Finish("same", e, &Response{Status: 200, Header: http.Header{}, Body: []byte("ok")})
					return
				case StateRunning:
					if !countedWaiter {
						countedWaiter = true
						waitersReady.Done()
					}
					<-e.Done()
				case StateReplay:
					if !countedWaiter {
						countedWaiter = true
						waitersReady.Done()
					}
					replayed.Add(1)
					return
				default:
					t.Errorf("unexpected state %v", state)
					return
				}
			}
		}()
	}
	<-started
	waitersReady.Wait()
	close(release)
	wg.Wait()
	if runs.Load() != 1 || replayed.Load() != 19 {
		t.Fatalf("ran %d times, %d replays; want 1 and 19", runs.Load(), replayed.Load())
	}
}
