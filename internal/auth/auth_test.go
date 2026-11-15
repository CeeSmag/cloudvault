package auth

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cloudvault/internal/config"
)

func TestTokenLifecycle(t *testing.T) {
	mgr := NewManager()
	mgr.SetSecret([]byte("01234567890123456789012345678901"))

	// Valid token
	tok, exp := mgr.CreateSessionToken(time.Hour)
	if tok == "" || exp <= 0 {
		t.Fatalf("CreateSessionToken returned invalid token=%q exp=%d", tok, exp)
	}

	status, expGot := mgr.CheckSessionToken(tok)
	if status != TokenValid {
		t.Errorf("expected TokenValid, got %v", status)
	}
	if expGot != exp {
		t.Errorf("expGot = %d, want %d", expGot, exp)
	}

	// Expired token
	tokExp, expExp := mgr.CreateSessionToken(-time.Minute)
	statusExp, expExpGot := mgr.CheckSessionToken(tokExp)
	if statusExp != TokenExpired {
		t.Errorf("expected TokenExpired, got %v", statusExp)
	}
	if expExpGot != expExp {
		t.Errorf("expExpGot = %d, want %d", expExpGot, expExp)
	}

	// Invalid token
	statusBad, _ := mgr.CheckSessionToken("invalid-base64-or-sig")
	if statusBad != TokenInvalid {
		t.Errorf("expected TokenInvalid, got %v", statusBad)
	}
}

func TestAuthenticateCandidate(t *testing.T) {
	mgr := NewManager()
	mgr.SetSecret([]byte("01234567890123456789012345678901"))
	masterPw := "correct-master-password"

	// 1. Correct master password
	res := mgr.AuthenticateCandidate(masterPw, masterPw)
	if res.Status != StatusValid {
		t.Errorf("master password authenticate status = %v, want StatusValid", res.Status)
	}

	// 2. Wrong master password
	resWrong := mgr.AuthenticateCandidate("wrong-password", masterPw)
	if resWrong.Status != StatusBadPassword {
		t.Errorf("wrong password authenticate status = %v, want StatusBadPassword", resWrong.Status)
	}

	// 3. Valid session token
	tok, _ := mgr.CreateSessionToken(time.Hour, masterPw)
	resTok := mgr.AuthenticateCandidate(tok, masterPw)
	if resTok.Status != StatusValid || resTok.ExpiresAt <= 0 {
		t.Errorf("valid token authenticate status = %v, expires = %d", resTok.Status, resTok.ExpiresAt)
	}

	// 4. Expired session token
	tokExp, _ := mgr.CreateSessionToken(-time.Minute, masterPw)
	resExp := mgr.AuthenticateCandidate(tokExp, masterPw)
	if resExp.Status != StatusExpired || resExp.ExpiresAt <= 0 {
		t.Errorf("expired token authenticate status = %v, expires = %d", resExp.Status, resExp.ExpiresAt)
	}

	// 5. Empty candidate
	resEmpty := mgr.AuthenticateCandidate("", masterPw)
	if resEmpty.Status != StatusNoPassword {
		t.Errorf("empty authenticate status = %v, want StatusNoPassword", resEmpty.Status)
	}
}

func TestAuthenticateRequest(t *testing.T) {
	mgr := NewManager()
	mgr.SetSecret([]byte("01234567890123456789012345678901"))
	masterPw := "my-master-password"

	// 1. Bearer header with raw password must be rejected
	reqRaw := httptest.NewRequest(http.MethodGet, "/", nil)
	reqRaw.Header.Set("Authorization", "Bearer "+masterPw)
	if res := mgr.AuthenticateRequest(reqRaw, masterPw); res.Status != StatusBadPassword {
		t.Errorf("Bearer raw masterPw status = %v, want StatusBadPassword", res.Status)
	}

	// 2. Bearer header with valid session token succeeds
	tok, _ := mgr.CreateSessionToken(time.Hour, masterPw)
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	req1.Header.Set("Authorization", "Bearer "+tok)
	if res := mgr.AuthenticateRequest(req1, masterPw); res.Status != StatusValid {
		t.Errorf("Bearer session token status = %v, want StatusValid", res.Status)
	}

	// 3. Basic Auth still accepts master password
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.SetBasicAuth("admin", masterPw)
	if res := mgr.AuthenticateRequest(req2, masterPw); res.Status != StatusValid {
		t.Errorf("Basic auth status = %v, want StatusValid", res.Status)
	}

	// 4. Cookie with session token
	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3.AddCookie(&http.Cookie{Name: "cv_session", Value: tok})
	if res := mgr.AuthenticateRequest(req3, masterPw); res.Status != StatusValid {
		t.Errorf("Cookie auth status = %v, want StatusValid", res.Status)
	}

	// 5. Revoking the token invalidates subsequent Bearer and Cookie requests
	mgr.RevokeToken(tok, masterPw)
	if res := mgr.AuthenticateRequest(req1, masterPw); res.Status != StatusBadPassword {
		t.Errorf("revoked Bearer token status = %v, want StatusBadPassword", res.Status)
	}
	if res := mgr.AuthenticateRequest(req3, masterPw); res.Status != StatusBadPassword {
		t.Errorf("revoked Cookie token status = %v, want StatusBadPassword", res.Status)
	}

	// 6. Changing the master password invalidates tokens issued under the old password
	tokBeforeChange, _ := mgr.CreateSessionToken(time.Hour, masterPw)
	reqBefore := httptest.NewRequest(http.MethodGet, "/", nil)
	reqBefore.Header.Set("Authorization", "Bearer "+tokBeforeChange)
	if res := mgr.AuthenticateRequest(reqBefore, "new-master-password"); res.Status != StatusBadPassword {
		t.Errorf("token after password change status = %v, want StatusBadPassword", res.Status)
	}
}

func TestRateLimitingAndBurstDeduplication(t *testing.T) {
	mgr := NewManager()
	ip := "192.0.2.100"

	// 9 failed attempts: not yet throttled
	for i := 0; i < 9; i++ {
		mgr.RecordFailedLogin(ip)
	}
	if wait := mgr.LoginRetryAfter(ip); wait > 0 {
		t.Errorf("unexpected throttle at 9 attempts: %v", wait)
	}

	// 10th failed attempt: throttled
	mgr.RecordFailedLogin(ip)
	if wait := mgr.LoginRetryAfter(ip); wait <= 0 {
		t.Errorf("expected throttle at 10 attempts, got %v", wait)
	}

	// Burst deduplication for invalid session tokens
	ip2 := "192.0.2.101"
	invalidTok := base64.URLEncoding.EncodeToString([]byte("session:12345|badbadbad"))
	// Send 20 attempts with same invalid token within 1 minute
	for i := 0; i < 20; i++ {
		mgr.RecordFailedCredentialLogin(ip2, invalidTok)
	}
	// Should only be counted once, so not throttled
	if wait := mgr.LoginRetryAfter(ip2); wait > 0 {
		t.Errorf("identical invalid token burst was not deduplicated: wait=%v", wait)
	}
}

func TestTokensIssuedInSameSecondAreDistinct(t *testing.T) {
	mgr := NewManager()
	mgr.SetSecret([]byte("01234567890123456789012345678901"))

	tok1, _ := mgr.CreateSessionToken(time.Hour)
	tok2, _ := mgr.CreateSessionToken(time.Hour)
	if tok1 == tok2 {
		t.Fatalf("expected distinct tokens when issued in the same second, got identical %q", tok1)
	}
}

func TestFailedLoginsPrunesStaleIPs(t *testing.T) {
	mgr := NewManager()
	staleIP := "192.0.2.50"
	mgr.failedLoginsMu.Lock()
	mgr.failedLogins[staleIP] = []time.Time{time.Now().Add(-2 * loginWindowDur)}
	mgr.failedLoginsMu.Unlock()

	mgr.RecordFailedLogin("192.0.2.51")

	mgr.failedLoginsMu.Lock()
	_, exists := mgr.failedLogins[staleIP]
	mgr.failedLoginsMu.Unlock()
	if exists {
		t.Fatalf("expected stale IP %s to be pruned from failedLogins map", staleIP)
	}
}

func TestSessionKeyPathNeverFallsBackToCWD(t *testing.T) {
	t.Setenv("HOME", "/home")
	t.Setenv("XDG_CONFIG_HOME", "")
	p := SessionKeyPath()
	if p == "cloudvault-session.key" {
		t.Fatalf("SessionKeyPath fell back to relative current directory file: %q", p)
	}
}

func TestRevokeTokenIgnoresTokensItDidNotSign(t *testing.T) {
	mgr := NewManager()
	mgr.SetSecret([]byte("01234567890123456789012345678901"))
	// /api/logout is public: a made-up token with a far-future expiry must
	// not be stored, or anyone could grow the revocation list without bound.
	for i := range 100 {
		forged := base64.URLEncoding.EncodeToString([]byte(fmt.Sprintf("session:%032x:99999999999|%064x", i, i)))
		mgr.RevokeToken(forged, "pw")
	}
	mgr.RevokeToken("not-a-token", "pw")
	expired, _ := mgr.CreateSessionToken(-time.Minute, "pw")
	mgr.RevokeToken(expired, "pw")
	mgr.revokedMu.Lock()
	n := len(mgr.revokedTokens)
	mgr.revokedMu.Unlock()
	if n != 0 {
		t.Fatalf("revocation list holds %d tokens this server did not sign or that had expired", n)
	}

	tok, _ := mgr.CreateSessionToken(time.Hour, "pw")
	mgr.RevokeToken(tok, "pw")
	if st, _ := mgr.CheckSessionToken(tok, "pw"); st != TokenInvalid {
		t.Fatalf("revoked token status = %v, want TokenInvalid", st)
	}
}

func TestAuthenticateCandidateChecksATokenBeforeThePassword(t *testing.T) {
	mgr := NewManager()
	mgr.SetSecret([]byte("01234567890123456789012345678901"))
	hash, err := config.HashPassword("test-password")
	if err != nil {
		t.Fatal(err)
	}
	tok, exp := mgr.CreateSessionToken(time.Hour, hash)
	// ExpiresAt is only set on the token path, so it shows no Argon2id ran.
	if res := mgr.AuthenticateCandidate(tok, hash); res.Status != StatusValid || res.ExpiresAt != exp {
		t.Fatalf("token as candidate = %+v, want valid with ExpiresAt %d", res, exp)
	}
	if res := mgr.AuthenticateCandidate("test-password", hash); res.Status != StatusValid {
		t.Fatalf("password as candidate = %+v, want valid", res)
	}
	if res := mgr.AuthenticateCandidate("wrong-password", hash); res.Status != StatusBadPassword {
		t.Fatalf("wrong password = %+v, want bad password", res)
	}
}
