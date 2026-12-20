package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSecurity_NonCanonicalBase64CannotBypassRevocation(t *testing.T) {
	m := NewManager()
	m.SetSecret([]byte("01234567890123456789012345678901"))

	tok, _ := m.CreateSessionToken(time.Hour, "pw-hash")
	if st, _ := m.CheckSessionToken(tok, "pw-hash"); st != TokenValid {
		t.Fatalf("fresh token status = %v, want TokenValid", st)
	}

	// Flip the unused trailing bits of the final base64url character before '='.
	const b64url = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	eqIdx := strings.IndexByte(tok, '=')
	if eqIdx <= 0 {
		t.Fatalf("expected padded base64url token, got %q", tok)
	}
	origChar := tok[eqIdx-1]
	origVal := strings.IndexByte(b64url, origChar)
	if origVal < 0 {
		t.Fatalf("unexpected char %q", origChar)
	}
	mutated := tok[:eqIdx-1] + string(b64url[origVal^1]) + tok[eqIdx:]
	if mutated == tok {
		t.Fatal("mutation did not alter token")
	}

	// Non-canonical encoding must be rejected even BEFORE revocation.
	if st, _ := m.CheckSessionToken(mutated, "pw-hash"); st != TokenInvalid {
		t.Fatalf("non-canonical token accepted before revocation: status = %v", st)
	}

	m.RevokeToken(tok, "pw-hash")
	if st, _ := m.CheckSessionToken(tok, "pw-hash"); st != TokenInvalid {
		t.Fatalf("revoked token status = %v, want TokenInvalid", st)
	}
	if st, _ := m.CheckSessionToken(mutated, "pw-hash"); st != TokenInvalid {
		t.Fatalf("mutated revoked token bypassed revocation: status = %v", st)
	}
}

func TestSecurity_EmptySecretFailsClosed(t *testing.T) {
	m := NewManager()
	if len(m.GetSecret()) != 32 {
		t.Fatalf("NewManager should initialize a 32-byte ephemeral secret, got %d bytes", len(m.GetSecret()))
	}
	m.SetSecret(nil)
	tok, exp := m.CreateSessionToken(time.Hour, "pw")
	if tok != "" || exp != 0 {
		t.Fatalf("empty secret issued token (%q, %d)", tok, exp)
	}
	if st, _ := m.CheckSessionToken("c2Vzc2lvbjoxfDAw", "pw"); st != TokenInvalid {
		t.Fatalf("empty secret accepted token: %v", st)
	}
}

func TestSecurity_InitRejectsWorldReadableKeyFile(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "session.key")
	if err := os.WriteFile(keyPath, make([]byte, 32), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewManager()
	if err := m.Init(keyPath); err == nil {
		t.Fatal("Init accepted world-readable 0644 session key file")
	}
}

func TestSecurity_ExtractRequestTokenIncludesBasicAuthToken(t *testing.T) {
	m := NewManager()
	m.SetSecret([]byte("01234567890123456789012345678901"))
	tok, _ := m.CreateSessionToken(time.Hour, "pw")

	req := httptest.NewRequest(http.MethodPost, "/api/logout", nil)
	req.SetBasicAuth("user", tok)
	if got := ExtractRequestToken(req); got != tok {
		t.Fatalf("ExtractRequestToken(BasicAuth) = %q, want %q", got, tok)
	}
}

func TestSecurity_AcquireLoginSlotAndContextCancel(t *testing.T) {
	m := NewManager()
	rel1, ok1 := m.AcquireLoginSlot("192.0.2.50")
	rel2, ok2 := m.AcquireLoginSlot("192.0.2.50")
	_, ok3 := m.AcquireLoginSlot("192.0.2.50")
	if !ok1 || !ok2 || ok3 {
		t.Fatalf("slots = (%v, %v, %v), want (true, true, false)", ok1, ok2, ok3)
	}
	rel1()
	rel3, ok4 := m.AcquireLoginSlot("192.0.2.50")
	if !ok4 {
		t.Fatal("expected slot available after release")
	}
	rel2()
	rel3()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ok, _ := m.VerifyMasterPasswordContext(ctx, "wrong", "plain")
	if ok {
		t.Fatal("wrong password verified true")
	}
}
