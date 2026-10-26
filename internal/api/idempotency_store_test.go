package api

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

// openStore returns a persistent store on a file in dir. Its clock is now.
func openStore(t *testing.T, dir string, now *time.Time, tune func(*idemStore)) *idemStore {
	t.Helper()
	st := &idemStore{now: func() time.Time { return *now }}
	if tune != nil {
		tune(st)
	}
	if err := st.open(filepath.Join(dir, "answers.log")); err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.close() })
	return st
}

func finishWith(t *testing.T, st *idemStore, key string, body string) {
	t.Helper()
	e, state := st.begin(key, "fp-"+key)
	if state != idemStarted {
		t.Fatalf("begin(%s) = %v, want started", key, state)
	}
	st.finish(key, e, &idemResponse{status: http.StatusOK, header: http.Header{"Etag": {"\"e\""}}, body: []byte(body)})
}

func finishedEntry(t *testing.T, st *idemStore, key string) {
	t.Helper()
	e, state := st.begin(key, "fp-"+key)
	if state != idemStarted {
		t.Fatalf("begin(%s) = %v, want started", key, state)
	}
	st.finish(key, e, &idemResponse{status: http.StatusOK, header: http.Header{}, body: []byte("ok")})
}

func TestIdemStore_AnswersExpireAfterADay(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	st := &idemStore{now: func() time.Time { return now }}
	finishedEntry(t, st, "k")

	now = now.Add(idemTTL - time.Second)
	if _, state := st.begin("k", "fp-k"); state != idemReplay {
		t.Fatalf("just before the TTL: state %v, want replay", state)
	}
	now = now.Add(2 * time.Second)
	e, state := st.begin("k", "fp-k")
	if state != idemStarted {
		t.Fatalf("after the TTL: state %v, want a fresh start", state)
	}
	st.finish("k", e, nil)
}

func TestIdemStore_IsBoundedAndDropsTheOldestFinishedAnswer(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	st := &idemStore{now: func() time.Time { return now }}
	for i := 0; i < idemMaxEntries+500; i++ {
		now = now.Add(time.Millisecond)
		finishedEntry(t, st, fmt.Sprintf("key-%d", i))
		if n := st.size(); n > idemMaxEntries {
			t.Fatalf("store holds %d entries, cap is %d", n, idemMaxEntries)
		}
	}
	if _, state := st.begin("key-0", "fp-key-0"); state != idemStarted {
		t.Fatalf("the oldest key survived: state %v", state)
	}
	if _, state := st.begin(fmt.Sprintf("key-%d", idemMaxEntries+499), fmt.Sprintf("fp-key-%d", idemMaxEntries+499)); state != idemReplay {
		t.Fatalf("the newest key was dropped: state %v", state)
	}
}

func TestIdemStore_RunningRequestsAreNeverEvicted(t *testing.T) {
	st := &idemStore{}
	for i := 0; i < idemMaxEntries; i++ {
		if _, state := st.begin(fmt.Sprintf("run-%d", i), "fp"); state != idemStarted {
			t.Fatalf("begin %d = %v", i, state)
		}
	}
	if _, state := st.begin("one-more", "fp"); state != idemFull {
		t.Fatalf("a full store of running requests: state %v, want full", state)
	}
	if _, state := st.begin("run-7", "fp"); state != idemRunning {
		t.Fatalf("repeat of a running request: state %v", state)
	}
	if _, state := st.begin("run-7", "other"); state != idemMismatch {
		t.Fatalf("running request with another body: state %v", state)
	}
}

func TestValidIdemKey(t *testing.T) {
	for key, want := range map[string]bool{
		"a": true, "6f1c0e0e-8c0e-4f43-9a58-1f3d6d2d6b9a": true, "~!@#$%^&*()": true,
		"": false, "a b": false, "tab\t": false, "\x7f": false, "é": false,
	} {
		if got := validIdemKey(key); got != want {
			t.Errorf("validIdemKey(%q) = %v, want %v", key, got, want)
		}
	}
}

func TestIdemStore_AnswersSurviveARestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	st := openStore(t, dir, &now, nil)
	finishWith(t, st, "k1", `{"success":true}`)
	// a running request is not persisted
	if _, state := st.begin("running", "fp-running"); state != idemStarted {
		t.Fatalf("running: %v", state)
	}
	if err := st.close(); err != nil {
		t.Fatal(err)
	}

	now = now.Add(2 * time.Hour)
	st2 := openStore(t, dir, &now, nil)
	e, state := st2.begin("k1", "fp-k1")
	if state != idemReplay {
		t.Fatalf("after the restart: state %v, want replay", state)
	}
	if e.resp.status != http.StatusOK || string(e.resp.body) != `{"success":true}` || e.resp.header.Get("ETag") != `"e"` {
		t.Fatalf("replayed answer differs: %d %q %v", e.resp.status, e.resp.body, e.resp.header)
	}
	if _, state := st2.begin("k1", "other"); state != idemMismatch {
		t.Fatalf("same key, other request: %v, want mismatch", state)
	}
	if _, state := st2.begin("running", "fp-running"); state != idemStarted {
		t.Fatalf("a request that was only running before the restart: %v, want a fresh start", state)
	}
}

func TestIdemStore_AnswersAreSavedWithoutClosing(t *testing.T) {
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
	if info.Mode().Perm() != 0600 {
		t.Fatalf("file mode %v, want 0600", info.Mode().Perm())
	}
}

func TestIdemStore_AnswersExpireAt24HoursAcrossARestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	st := openStore(t, dir, &now, nil)
	finishWith(t, st, "k", "x")
	_ = st.close()

	now = now.Add(24*time.Hour - time.Minute)
	st2 := openStore(t, dir, &now, nil)
	if _, state := st2.begin("k", "fp-k"); state != idemReplay {
		t.Fatalf("just before 24 h: %v, want replay", state)
	}
	_ = st2.close()

	now = now.Add(2 * time.Minute)
	st3 := openStore(t, dir, &now, nil)
	if st3.size() != 0 {
		t.Fatalf("an expired answer was loaded (%d entries)", st3.size())
	}
	e, state := st3.begin("k", "fp-k")
	if state != idemStarted {
		t.Fatalf("after 24 h: %v, want a fresh start", state)
	}
	st3.finish("k", e, nil)
}

func TestIdemStore_EntryCapEvictsTheOldestAndSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	tune := func(st *idemStore) { st.maxEntries = 5 }
	st := openStore(t, dir, &now, tune)
	for i := 0; i < 8; i++ {
		now = now.Add(time.Second)
		finishWith(t, st, fmt.Sprintf("k%d", i), "x")
	}
	if n := st.size(); n != 5 {
		t.Fatalf("%d entries, cap is 5", n)
	}
	_ = st.close()
	st2 := openStore(t, dir, &now, tune)
	for i := 7; i >= 0; i-- { // newest first: starting an evicted key makes room by evicting
		_, state := st2.begin(fmt.Sprintf("k%d", i), fmt.Sprintf("fp-k%d", i))
		if want := i >= 3; (state == idemReplay) != want {
			t.Fatalf("k%d after restart: state %v, kept=%v want %v", i, state, state == idemReplay, want)
		}
	}
}

func TestIdemStore_SizeCapEvictsTheOldest(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	tune := func(st *idemStore) { st.maxBytes = 100 }
	st := openStore(t, dir, &now, tune)
	body := strings.Repeat("x", 40)
	for i := 0; i < 5; i++ {
		now = now.Add(time.Second)
		finishWith(t, st, fmt.Sprintf("k%d", i), body)
	}
	if st.bytes > 100 || st.size() != 2 {
		t.Fatalf("%d entries, %d body bytes; want 2 entries within 100 bytes", st.size(), st.bytes)
	}
	if _, state := st.begin("k4", "fp-k4"); state != idemReplay {
		t.Fatalf("newest answer: %v", state)
	}
	if _, state := st.begin("k0", "fp-k0"); state != idemStarted {
		t.Fatalf("oldest answer survived: %v", state)
	}
	_ = st.close()
	st2 := openStore(t, dir, &now, tune)
	if st2.size() != 2 || st2.bytes > 100 {
		t.Fatalf("after restart: %d entries, %d bytes", st2.size(), st2.bytes)
	}
}

func TestIdemStore_TornLastLineIsCutOff(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	st := openStore(t, dir, &now, nil)
	finishWith(t, st, "good", "x")
	_ = st.close()

	path := filepath.Join(dir, "answers.log")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"k":"torn","f":"fp-torn","c":1,"x":99999999999999,"s":2`) // no newline: a crash mid-write
	_ = f.Close()

	st2 := openStore(t, dir, &now, nil)
	if _, state := st2.begin("good", "fp-good"); state != idemReplay {
		t.Fatalf("answer before the torn line: %v, want replay", state)
	}
	if _, state := st2.begin("torn", "fp-torn"); state != idemStarted {
		t.Fatalf("torn answer: %v, want a fresh start", state)
	}
	finishWith(t, st2, "after", "y") // appends must not glue onto the torn bytes
	_ = st2.close()
	st3 := openStore(t, dir, &now, nil)
	for _, k := range []string{"good", "after"} {
		if _, state := st3.begin(k, "fp-"+k); state != idemReplay {
			t.Fatalf("%s after the second restart: %v", k, state)
		}
	}
}

func TestIdemStore_DamagedFileStartsEmpty(t *testing.T) {
	for name, content := range map[string]string{
		"garbage":        "this is not json\nmore\n",
		"bad middle":     "{\"v\":1}\n{\"k\":\"a\",\"f\":\"f\",\"c\":1,\"x\":99999999999999,\"s\":200}\nnot json\n",
		"wrong version":  "{\"v\":9}\n",
		"empty file":     "",
		"binary garbage": "\x00\x01\x02\n\xff\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "answers.log")
			if err := os.WriteFile(path, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			now := time.Unix(1_700_000_000, 0)
			st := openStore(t, dir, &now, nil)
			if st.size() != 0 {
				t.Fatalf("%d entries from a damaged file", st.size())
			}
			finishWith(t, st, "new", "x") // and it works again
			_ = st.close()
			st2 := openStore(t, dir, &now, nil)
			if _, state := st2.begin("new", "fp-new"); state != idemReplay {
				t.Fatalf("answer saved after the damaged start: %v", state)
			}
		})
	}
}

func TestIdemStore_MissingFileStartsEmpty(t *testing.T) {
	now := time.Now()
	st := openStore(t, filepath.Join(t.TempDir(), "not", "yet"), &now, nil)
	if st.size() != 0 || !st.persistent() {
		t.Fatalf("size %d persistent %v", st.size(), st.persistent())
	}
}

func TestIdemStore_CompactionKeepsTheLiveAnswers(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	st := openStore(t, dir, &now, func(st *idemStore) { st.maxEntries = 3 })
	for i := 0; i < 6; i++ {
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
		t.Fatalf("compaction did not shrink the file: %d -> %d", before, jf.size)
	}
	finishWith(t, st, "k6", "x") // appends go to the new file
	_ = st.close()
	st2 := openStore(t, dir, &now, func(st *idemStore) { st.maxEntries = 3 })
	for _, k := range []string{"k4", "k5", "k6"} {
		if _, state := st2.begin(k, "fp-"+k); state != idemReplay {
			t.Fatalf("%s: %v", k, state)
		}
	}
}

func TestIdemStore_ASecondOpenOfTheSameFileIsRefused(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	_ = openStore(t, dir, &now, nil)
	st2 := &idemStore{}
	if err := st2.open(filepath.Join(dir, "answers.log")); err == nil {
		t.Fatal("two stores opened the same file")
	}
	if st2.persistent() {
		t.Fatal("a store that failed to open claims to be persistent")
	}
}

func TestIdemStore_ConcurrentSameKeyRunsOnce(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	st := openStore(t, dir, &now, nil)
	var runs, started, replayed atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				e, state := st.begin("same", "fp")
				switch state {
				case idemStarted:
					started.Add(1)
					runs.Add(1)
					time.Sleep(30 * time.Millisecond)
					st.finish("same", e, &idemResponse{status: 200, header: http.Header{}, body: []byte("ok")})
					return
				case idemRunning:
					<-e.done
				case idemReplay:
					replayed.Add(1)
					return
				default:
					t.Errorf("state %v", state)
					return
				}
			}
		}()
	}
	wg.Wait()
	if runs.Load() != 1 || replayed.Load() != 19 {
		t.Fatalf("ran %d times, %d replays; want 1 and 19", runs.Load(), replayed.Load())
	}
}
