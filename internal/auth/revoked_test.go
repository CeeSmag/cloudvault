package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// started is the Manager of a server that starts with the files in dir.
func started(t *testing.T, dir string) (m *Manager, err error) {
	t.Helper()
	m = NewManager()
	if err := m.Init(filepath.Join(dir, "session.key")); err != nil {
		t.Fatal(err)
	}
	return m, m.KeepRevoked(filepath.Join(dir, "state", "logged-out.json"))
}

func mustStart(t *testing.T, dir string) *Manager {
	t.Helper()
	m, err := started(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func counts(m *Manager, token string) bool {
	status, _ := m.CheckSessionToken(token, "pw")
	return status == TokenValid
}

// noted is what the file in dir holds: the time when each token expires, by its fingerprint.
func noted(t *testing.T, dir string) (text string, entries map[string]int64) {
	t.Helper()
	file := filepath.Join(dir, "state", "logged-out.json")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatalf("%v in %s", err, data)
	}
	if info, err := os.Stat(file); err != nil || info.Mode() != 0o600 {
		t.Errorf("the file is %v, %v, want 0600", info.Mode(), err)
	}
	return string(data), entries
}

func fingerprintOf(t *testing.T, token string) string {
	t.Helper()
	raw, err := base64.URLEncoding.DecodeString(token)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func TestARevokedTokenStaysRevokedAfterARestart(t *testing.T) {
	dir := t.TempDir()
	m := mustStart(t, dir)
	ended, expires := m.CreateSessionToken(time.Hour, "pw")
	other, _ := m.CreateSessionToken(time.Hour, "pw")

	// Whoever has no login that counts writes nothing: the route is open to everybody.
	stranger, _ := NewManager().CreateSessionToken(time.Hour, "pw")
	old, _ := m.CreateSessionToken(-time.Minute, "pw")
	of, _ := m.CreateSessionToken(time.Hour, "the password before")
	for _, token := range []string{"", "x", stranger, old, of} {
		if err := m.RevokeToken(token, "pw"); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "state")); !os.IsNotExist(err) {
		t.Errorf("something was written for a token that does not count: %v", err)
	}

	for range 2 { // the second time it has ended already
		if err := m.RevokeToken(ended, "pw"); err != nil {
			t.Fatal(err)
		}
	}
	if text, entries := noted(t, dir); len(entries) != 1 || entries[fingerprintOf(t, ended)] != expires/1000 {
		t.Errorf("the file holds %s, want the fingerprint and when it expires, and nothing else", text)
	}
	for range 2 { // and after one more
		m = mustStart(t, dir)
		if counts(m, ended) || !counts(m, other) {
			t.Errorf("after a restart the ended login counts: %v, the other: %v", counts(m, ended), counts(m, other))
		}
	}
}

func TestExpiredEntriesLeaveTheFile(t *testing.T) {
	dir := t.TempDir()
	token, _ := mustStart(t, dir).CreateSessionToken(time.Hour, "pw")
	now := time.Now().Unix()
	entry := func(letter string, expires int64) string {
		return fmt.Sprintf("%q:%d", strings.Repeat(letter, 64), expires)
	}
	write := func(entries ...string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, "state"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "state", "logged-out.json"), []byte("{"+strings.Join(entries, ",")+"}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(entry("a", now-10))
	if m := mustStart(t, dir); m.revokedCount.Load() != 0 {
		t.Error("every check of a token looks for tokens that have expired")
	}
	write(entry("a", now-10), entry("b", now+1000))
	m := mustStart(t, dir)
	if err := m.RevokeToken(token, "pw"); err != nil {
		t.Fatal(err)
	}
	if text, entries := noted(t, dir); len(entries) != 2 || entries[strings.Repeat("a", 64)] != 0 {
		t.Errorf("the file holds %s, want the two that have not expired", text)
	}
}

// A file that cannot be read ends no login and keeps no server from starting, but it is said.
// The next one who logs out writes it anew.
func TestADamagedFileOfRevokedTokens(t *testing.T) {
	good := strings.Repeat("a", 64)
	for _, damaged := range []string{"", "{", "[1]", "\x00\x00", `{"abc":1}`, `{"` + good + `00":1}`, `{"` + strings.Repeat("z", 64) + `":1}`, `{"` + good + `":"x"}`} {
		dir := t.TempDir()
		token, _ := mustStart(t, dir).CreateSessionToken(time.Hour, "pw")
		if err := os.Mkdir(filepath.Join(dir, "state"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "state", "logged-out.json"), []byte(damaged), 0o600); err != nil {
			t.Fatal(err)
		}
		m, err := started(t, dir)
		if err == nil || !counts(m, token) {
			t.Errorf("%q: the error is %v, and the login counts: %v", damaged, err, counts(m, token))
		}
		if err := m.RevokeToken(token, "pw"); err != nil {
			t.Errorf("%q: %v", damaged, err)
		}
		if counts(mustStart(t, dir), token) {
			t.Errorf("%q: a login that was ended since counts again", damaged)
		}
	}
}

func TestARevokedTokenThatCannotBeWritten(t *testing.T) {
	dir := t.TempDir()
	m := mustStart(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "state"), nil, 0o600); err != nil { // no folder can be there
		t.Fatal(err)
	}
	token, _ := m.CreateSessionToken(time.Hour, "pw")
	if err := m.RevokeToken(token, "pw"); err == nil || counts(m, token) {
		t.Errorf("the error is %v, and the ended login counts: %v", err, counts(m, token))
	}
	if m, err := started(t, dir); err == nil || !counts(m, token) {
		t.Errorf("unreadable: the error is %v, and the login counts: %v", err, counts(m, token))
	}
}

// Whoever writes last writes all of them. In each round a lost one would be seen.
func TestManyRevokedAtOnce(t *testing.T) {
	dir := t.TempDir()
	m := mustStart(t, dir)
	for round := range 30 {
		tokens, begin := make([]string, 8), make(chan struct{})
		var wg sync.WaitGroup
		for i := range tokens {
			tokens[i], _ = m.CreateSessionToken(time.Hour, "pw")
			wg.Go(func() {
				<-begin
				if err := m.RevokeToken(tokens[i], "pw"); err != nil {
					t.Error(err)
				}
				_ = counts(m, tokens[0]) // somebody works meanwhile
			})
		}
		close(begin)
		wg.Wait()
		_, entries := noted(t, dir)
		for _, token := range tokens {
			if entries[fingerprintOf(t, token)] == 0 {
				t.Fatalf("one was lost in round %d; the file holds %d", round, len(entries))
			}
		}
	}
}
