package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/system"
)

// A login that was ended by logging out stays ended when the server starts again. The other
// logins go on.
func TestALogoutOutlivesARestart(t *testing.T) {
	cfg, _ := diskCloud(t)
	hash, err := config.HashPassword("test-password")
	if err != nil {
		t.Fatal(err)
	}
	cfg.MasterPassword = hash
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	var server http.Handler
	start := func() (stop func()) {
		t.Helper()
		st, _, err := initServerStorage(cfg)
		if err != nil {
			t.Fatal(err)
		}
		s, tailnet, err := buildServerRuntime(cfg, st)
		if err != nil {
			t.Fatalf("the server does not start: %v", err)
		}
		server = s.Routes()
		return func() { teardownServerResources(st, s, tailnet, make(chan struct{}), &sync.WaitGroup{}) }
	}
	ask := func(method, path, token, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		return w
	}
	login := func() string {
		t.Helper()
		var got struct{ Token string }
		if w := ask(http.MethodPost, "/api/login", "", `{"password":"test-password"}`); json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Token == "" {
			t.Fatalf("the login answers %d %s", w.Code, w.Body)
		}
		return got.Token
	}
	wants := func(when, token string, want int) {
		t.Helper()
		if w := ask(http.MethodGet, "/api/session", token, ""); w.Code != want {
			t.Errorf("%s: %d %s, want %d", when, w.Code, w.Body, want)
		}
	}

	logout := func(token string) {
		t.Helper()
		if w := ask(http.MethodPost, "/api/logout", token, ""); w.Code != http.StatusOK {
			t.Fatalf("logging out answers %d %s", w.Code, w.Body)
		}
		wants("logged out", token, http.StatusUnauthorized)
	}
	warned := func(want string) bool {
		return slices.ContainsFunc(diag.GetLogEntries(0, diag.LevelWarn, "AUTH", ""), func(e diag.LogEntry) bool { return strings.Contains(e.Message, want) })
	}

	diag.ClearLogs()
	stop := start()
	ended, other := login(), login()
	logout(ended)
	stop()

	stop = start()
	wants("logged out before the restart", ended, http.StatusUnauthorized)
	wants("not logged out", other, http.StatusOK)
	stop()
	if warned("") {
		t.Error("a warning without a reason")
	}

	// The note is damaged: everybody can go on, and the log says what that means.
	if err := os.WriteFile(config.LoggedOutPath(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	stop = start()
	wants("with a damaged note", other, http.StatusOK)
	if !warned("they are valid again until they expire") {
		t.Error("the log does not say that the note is damaged")
	}

	// It cannot be written: logging out works, and the log says for how long.
	state := config.StateDir()
	if err := errors.Join(os.Rename(state, state+".away"), os.WriteFile(state, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	logout(other)
	if !warned("after a restart the session is valid again") {
		t.Error("the log does not say that it could not be noted")
	}
	if err := errors.Join(os.Remove(state), os.Rename(state+".away", state)); err != nil {
		t.Fatal(err)
	}

	// Reset Configuration deletes the note.
	if err := system.RemoveSettingsFiles(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(config.LoggedOutPath()); !os.IsNotExist(err) {
		t.Errorf("after a reset the note is still there: %v", err)
	}
	stop()
}
