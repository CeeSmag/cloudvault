package api

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

func finishedEntry(t *testing.T, st *idemStore, key string) {
	t.Helper()
	e, state := st.begin(key, "fp-"+key)
	if state != idemStarted {
		t.Fatalf("begin(%s) = %v, want started", key, state)
	}
	st.finish(key, e, &idemResponse{status: http.StatusOK, header: http.Header{}, body: []byte("ok")})
}

func TestIdemStore_AnswersExpireAfterTenMinutes(t *testing.T) {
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
