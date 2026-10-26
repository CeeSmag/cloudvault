package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cloudvault/internal/api"
	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/storage"
)

func withKey(key string) map[string]string { return map[string]string{"Idempotency-Key": key} }

func TestIdempotency_RepeatReturnsTheStoredAnswerWithoutDoingItAgain(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	_, base := e.store.Journal().State()

	body := `{"path":"/","name":"once.txt","type":"file","content":"x"}`
	first := e.do("POST", "/api/fs/new", body, withKey("create-1"))
	if first.Code != http.StatusOK || first.Header().Get("Idempotent-Replayed") != "" {
		t.Fatalf("first: HTTP %d replayed=%q: %s", first.Code, first.Header().Get("Idempotent-Replayed"), first.Body.String())
	}
	// without the key a repeat is refused: the file exists now
	if rec := e.do("POST", "/api/fs/new", body, nil); rec.Code != http.StatusConflict {
		t.Fatalf("plain repeat: HTTP %d, want 409", rec.Code)
	}
	again := e.do("POST", "/api/fs/new", body, withKey("create-1"))
	if again.Code != http.StatusOK || again.Body.String() != first.Body.String() || again.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("repeat: HTTP %d replayed=%q body %s, want the first answer %s", again.Code, again.Header().Get("Idempotent-Replayed"), again.Body.String(), first.Body.String())
	}
	if n := len(e.feed(fmt.Sprintf("?since=%d", base)).Events); n != 1 {
		t.Fatalf("%d journal events for one create", n)
	}
}

func TestIdempotency_ReplayKeepsHeadersAndRepeatsErrorsToo(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"a.txt","type":"file","content":"abc"}`)

	rename := `{"src":"/a.txt","dest":"/b.txt"}`
	first := e.do("POST", "/api/fs/rename", rename, withKey("ren-1"))
	if first.Code != http.StatusOK || first.Header().Get("ETag") == "" {
		t.Fatalf("rename: HTTP %d etag %q", first.Code, first.Header().Get("ETag"))
	}
	// the source is gone, so a real second rename would be 404
	again := e.do("POST", "/api/fs/rename", rename, withKey("ren-1"))
	if again.Code != http.StatusOK || again.Header().Get("ETag") != first.Header().Get("ETag") ||
		again.Header().Get("Content-Type") != first.Header().Get("Content-Type") || again.Body.String() != first.Body.String() {
		t.Fatalf("replay differs: HTTP %d etag %q body %s", again.Code, again.Header().Get("ETag"), again.Body.String())
	}

	// a refusal is remembered as well: the same answer, even after the cause is gone
	cut := `{"src":"/b.txt","dest":"/missing-dir/x.txt"}`
	bad := e.do("POST", "/api/fs/cut", cut, withKey("cut-1"))
	e.ok("POST", "/api/fs/mkdir", `{"path":"/missing-dir"}`)
	if bad.Code == http.StatusOK {
		t.Skip("cut into a missing folder is allowed here")
	}
	if rep := e.do("POST", "/api/fs/cut", cut, withKey("cut-1")); rep.Code != bad.Code || rep.Body.String() != bad.Body.String() {
		t.Fatalf("replayed refusal: HTTP %d %s, want %d %s", rep.Code, rep.Body.String(), bad.Code, bad.Body.String())
	}
}

func TestIdempotency_SameKeyForADifferentRequestIs422(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	e.ok("POST", "/api/fs/mkdir", `{"path":"/d"}`)
	if rec := e.do("POST", "/api/fs/new", `{"path":"/","name":"a.txt","type":"file"}`, withKey("k")); rec.Code != http.StatusOK {
		t.Fatalf("HTTP %d", rec.Code)
	}
	for name, tc := range map[string]struct{ path, body string }{
		"other body": {"/api/fs/new", `{"path":"/","name":"b.txt","type":"file"}`},
		"other path": {"/api/fs/mkdir", `{"path":"/","name":"a.txt","type":"file"}`},
	} {
		rec := e.do("POST", tc.path, tc.body, withKey("k"))
		expectCode(t, rec, http.StatusUnprocessableEntity, "idempotency_key_reuse")
		if _, err := os.Stat(filepath.Join(e.root, "b.txt")); err == nil {
			t.Fatalf("%s: the refused request was carried out", name)
		}
	}
	// If-Match is part of the request too
	e.ok("POST", "/api/fs/new", `{"path":"/","name":"m.txt","type":"file"}`)
	if rec := e.do("POST", "/api/fs/rename", `{"src":"/m.txt","dest":"/n.txt"}`, withKey("im")); rec.Code != http.StatusOK {
		t.Fatalf("HTTP %d", rec.Code)
	}
	rec := e.do("POST", "/api/fs/rename", `{"src":"/m.txt","dest":"/n.txt"}`, map[string]string{"Idempotency-Key": "im", "If-Match": `"1-1"`})
	expectCode(t, rec, http.StatusUnprocessableEntity, "idempotency_key_reuse")
}

func TestIdempotency_KeyValidation(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	body := `{"path":"/ok"}`
	if rec := e.do("POST", "/api/fs/mkdir", body, withKey(strings.Repeat("k", 128))); rec.Code != http.StatusOK {
		t.Fatalf("a 128 character key: HTTP %d", rec.Code)
	}
	for name, key := range map[string]string{
		"too long":  strings.Repeat("k", 129),
		"space":     "has space",
		"tab":       "a\tb",
		"non-ascii": "café",
	} {
		rec := e.do("POST", "/api/fs/mkdir", `{"path":"/never"}`, withKey(key))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: HTTP %d, want 400", name, rec.Code)
			continue
		}
		expectCode(t, rec, http.StatusBadRequest, "invalid_idempotency_key")
	}
	if _, err := os.Stat(filepath.Join(e.root, "never")); err == nil {
		t.Fatal("a request with an invalid key was carried out")
	}
}

func TestIdempotency_CoversTheListedRoutesOnly(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	for _, name := range []string{"a", "b", "c", "d"} {
		e.ok("POST", "/api/fs/new", fmt.Sprintf(`{"path":"/","name":%q,"type":"file"}`, name))
	}
	e.ok("POST", "/api/fs/mkdir", `{"path":"/dst"}`)
	repeat := func(name, method, target, body string) {
		t.Helper()
		first := e.do(method, target, body, withKey(name))
		if first.Code != http.StatusOK {
			t.Fatalf("%s: HTTP %d: %s", name, first.Code, first.Body.String())
		}
		second := e.do(method, target, body, withKey(name))
		if second.Code != http.StatusOK || second.Header().Get("Idempotent-Replayed") != "true" {
			t.Fatalf("%s: repeat HTTP %d replayed=%q: %s", name, second.Code, second.Header().Get("Idempotent-Replayed"), second.Body.String())
		}
	}
	repeat("mkdir", "POST", "/api/fs/mkdir", `{"path":"/m"}`)
	repeat("copy", "POST", "/api/fs/copy", `{"src":"/a","dest":"/dst/a2"}`)
	repeat("cut", "POST", "/api/fs/cut", `{"src":"/b","dest":"/dst/b2"}`)
	repeat("trash", "POST", "/api/fs/trash", `{"path":"/c"}`)
	repeat("permanent-post", "POST", "/api/fs/permanent", `{"path":"/d"}`)
	repeat("permanent-delete", "DELETE", "/api/fs/permanent?path=/dst/a2", "")
	repeat("trash-empty", "DELETE", "/api/fs/trash?all=true", "")

	// uploads are not covered: the same key twice is two uploads, never a replay
	for i := 0; i < 2; i++ {
		body, ctype := multipartUpload(t, [][2]string{{"path", "/"}}, "up.txt", []byte("x"))
		rec := e.do("POST", "/api/fs/upload", body.String(), map[string]string{"Content-Type": ctype, "Idempotency-Key": "up"})
		if rec.Code != http.StatusOK || rec.Header().Get("Idempotent-Replayed") != "" {
			t.Fatalf("upload %d: HTTP %d replayed=%q", i, rec.Code, rec.Header().Get("Idempotent-Replayed"))
		}
	}
	if n := len(e.feed("?since=0").Events); n < 2 {
		t.Fatalf("expected both uploads in the journal, journal has %d events", n)
	}
}

func TestIdempotency_ConcurrentRepeatWaitsAndGetsTheSameAnswer(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	_, base := e.store.Journal().State()

	entered := make(chan struct{})
	release := make(chan struct{})
	var runs atomic.Int32
	e.srv.SetIdempotencyHook(func() {
		if runs.Add(1) == 1 {
			close(entered)
			<-release
		}
	})

	body := `{"path":"/slow"}`
	type result struct {
		code           int
		replayed, body string
	}
	do := func() result {
		rec := e.do("POST", "/api/fs/mkdir", body, withKey("slow-1"))
		return result{rec.Code, rec.Header().Get("Idempotent-Replayed"), rec.Body.String()}
	}
	var wg sync.WaitGroup
	results := make([]result, 2)
	wg.Add(1)
	go func() { defer wg.Done(); results[0] = do() }()
	<-entered

	// same key while the first is running: it waits; a different request is refused at once
	wg.Add(1)
	waiterDone := make(chan struct{})
	go func() { defer wg.Done(); results[1] = do(); close(waiterDone) }()
	select {
	case <-waiterDone:
		t.Fatal("the repeat answered while the first request was still running")
	case <-time.After(150 * time.Millisecond):
	}
	expectCode(t, e.do("POST", "/api/fs/mkdir", `{"path":"/other"}`, withKey("slow-1")), http.StatusUnprocessableEntity, "idempotency_key_reuse")

	close(release)
	wg.Wait()
	if results[0].code != http.StatusOK || results[1].code != http.StatusOK || results[0].body != results[1].body {
		t.Fatalf("answers differ: %+v", results)
	}
	if results[0].replayed != "" || results[1].replayed != "true" {
		t.Fatalf("replayed flags: %q / %q", results[0].replayed, results[1].replayed)
	}
	if runs.Load() != 1 {
		t.Fatalf("the request ran %d times", runs.Load())
	}
	if n := len(e.feed(fmt.Sprintf("?since=%d", base)).Events); n != 1 {
		t.Fatalf("%d events for one request", n)
	}
}

func TestIdempotency_AFailedRunIsNotRememberedSoARepeatRunsAgain(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	var runs atomic.Int32
	e.srv.SetIdempotencyHook(func() {
		if runs.Add(1) == 1 {
			panic("boom") // a crash in the first attempt: Recover answers 500
		}
	})
	body := `{"path":"/retry"}`
	if rec := e.do("POST", "/api/fs/mkdir", body, withKey("r-1")); rec.Code != http.StatusInternalServerError {
		// the test recorder has no Recover in front of the hook, only the router's
		t.Fatalf("first attempt: HTTP %d, want 500", rec.Code)
	}
	rec := e.do("POST", "/api/fs/mkdir", body, withKey("r-1"))
	if rec.Code != http.StatusOK || rec.Header().Get("Idempotent-Replayed") != "" {
		t.Fatalf("retry: HTTP %d replayed=%q: %s", rec.Code, rec.Header().Get("Idempotent-Replayed"), rec.Body.String())
	}
	if runs.Load() != 2 {
		t.Fatalf("ran %d times, want 2", runs.Load())
	}
}

func TestIdempotency_ReplayWorksAfterAServerRestart(t *testing.T) {
	e := newFeedEnv(t, storage.Options{})
	body := `{"path":"/","name":"once.txt","type":"file","content":"x"}`
	first := e.do("POST", "/api/fs/new", body, withKey("queue-1"))
	if first.Code != http.StatusOK {
		t.Fatalf("first: HTTP %d: %s", first.Code, first.Body.String())
	}
	if ping := pingFeaturesOf(t, e); !contains(ping, "idempotency-persistent") {
		t.Fatalf("the persistent store is not announced: %v", ping)
	}
	if err := e.srv.CloseIdempotency(); err != nil {
		t.Fatal(err)
	}

	// A new server process on the same storage folder.
	cfg := config.DefaultConfig()
	cfg.MasterPassword = "correct-master-password"
	srv2, err := api.NewServer(api.ServerOptions{Storage: e.store, AuthManager: auth.NewManager(), Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv2.CloseIdempotency() })
	h2 := srv2.Routes()
	e2 := &feedEnv{t: t, srv: srv2, store: e.store, handler: h2, token: loginAndGetToken(t, h2, cfg.MasterPassword), root: e.root}

	again := e2.do("POST", "/api/fs/new", body, withKey("queue-1"))
	if again.Code != http.StatusOK || again.Body.String() != first.Body.String() || again.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("replay after restart: HTTP %d replayed=%q body %s, want %s", again.Code, again.Header().Get("Idempotent-Replayed"), again.Body.String(), first.Body.String())
	}
	if rec := e2.do("POST", "/api/fs/new", `{"path":"/","name":"other.txt","type":"file"}`, withKey("queue-1")); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("same key, other request after restart: HTTP %d, want 422", rec.Code)
	}
}

func pingFeaturesOf(t *testing.T, e *feedEnv) []string {
	t.Helper()
	var res struct {
		Features []string `json:"features"`
	}
	if err := json.Unmarshal(e.do("GET", "/api/ping", "", nil).Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	return res.Features
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
