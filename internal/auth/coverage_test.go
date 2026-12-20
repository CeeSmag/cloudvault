package auth

import (
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAuth_DefaultWrappersAndRevocationExpiry(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	if DefaultManager() == nil {
		t.Fatal("DefaultManager() returned nil")
	}

	keyPath := filepath.Join(home, "keys", "session.key")
	if err := Init(keyPath); err != nil {
		t.Fatalf("Init: %v", err)
	}
	tok, exp := CreateSessionToken(time.Minute, "pw")
	if tok == "" || exp <= 0 {
		t.Fatalf("CreateSessionToken = (%q, %d)", tok, exp)
	}
	if st, _ := CheckSessionToken(tok, "pw"); st != TokenValid {
		t.Fatalf("CheckSessionToken = %v, want TokenValid", st)
	}
	if res := AuthenticateCandidate(tok, "pw"); res.Status != StatusValid {
		t.Fatalf("AuthenticateCandidate failed: %+v", res)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	if res := AuthenticateRequest(req, "pw"); res.Status != StatusValid {
		t.Fatalf("AuthenticateRequest failed: %+v", res)
	}
	RevokeToken(tok, "pw")
	if st, _ := CheckSessionToken(tok, "pw"); st != TokenInvalid {
		t.Fatalf("revoked token status = %v, want TokenInvalid", st)
	}

	// Global throttle wrappers
	ip := "192.0.2.99"
	RecordFailedLogin(ip)
	RecordFailedCredentialLogin(ip, "bad-token")
	_ = LoginRetryAfter(ip)
}

func TestAuth_RevokeAndInitErrorEdges(t *testing.T) {
	m := NewManager()
	m.SetSecret([]byte("01234567890123456789012345678901"))

	// Empty token is a no-op.
	m.RevokeToken("", "pw")

	// Seed an already-expired entry in revokedTokens so both RevokeToken and isRevoked prune it.
	expiredTok := "expired-synthetic-token"
	expiredHash := sha256.Sum256([]byte(expiredTok))
	m.revokedMu.Lock()
	m.revokedTokens[expiredHash] = time.Now().Unix() - 10
	m.revokedCount.Store(int64(len(m.revokedTokens)))
	m.revokedMu.Unlock()

	if m.isRevoked(expiredTok) {
		t.Fatal("expired revoked token should be pruned and return false")
	}

	// Re-seed expired entry and verify RevokeToken sweeps it.
	m.revokedMu.Lock()
	m.revokedTokens[expiredHash] = time.Now().Unix() - 10
	m.revokedCount.Store(int64(len(m.revokedTokens)))
	m.revokedMu.Unlock()
	tok, _ := m.CreateSessionToken(time.Minute, "pw")
	m.RevokeToken(tok, "pw")
	m.revokedMu.Lock()
	_, stillThere := m.revokedTokens[expiredHash]
	m.revokedMu.Unlock()
	if stillThere {
		t.Fatal("expired revoked entry was not swept during RevokeToken")
	}

	// Init / RotateSecret errors when parent dir is a regular file or target is a directory.
	tmp := t.TempDir()
	blocker := filepath.Join(tmp, "file-blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.Init(filepath.Join(blocker, "session.key")); err == nil {
		t.Fatal("expected Init MkdirAll error")
	}
	if err := m.RotateSecret(filepath.Join(blocker, "session.key")); err == nil {
		t.Fatal("expected RotateSecret MkdirAll error")
	}
	dirTarget := filepath.Join(tmp, "dir-target")
	if err := os.MkdirAll(dirTarget, 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.Init(dirTarget); err == nil {
		t.Fatal("expected Init WriteFile error on directory target")
	}
	if err := m.RotateSecret(dirTarget); err == nil {
		t.Fatal("expected RotateSecret WriteFile error on directory target")
	}
}
