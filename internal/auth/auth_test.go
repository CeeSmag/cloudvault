package auth

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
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
		mgr.RecordFailedPassword(ip)
	}
	if wait := mgr.LoginRetryAfter(ip); wait > 0 {
		t.Errorf("unexpected throttle at 9 attempts: %v", wait)
	}

	// 10th failed attempt: throttled
	mgr.RecordFailedPassword(ip)
	if wait := mgr.LoginRetryAfter(ip); wait <= 0 {
		t.Errorf("expected throttle at 10 attempts, got %v", wait)
	}

	// Burst deduplication for invalid session tokens
	ip2 := "192.0.2.101"
	invalidTok := base64.URLEncoding.EncodeToString([]byte("session:12345|badbadbad"))
	// Send 20 attempts with same invalid token within 1 minute
	for i := 0; i < 20; i++ {
		mgr.RecordFailedAuth(ip2, invalidTok)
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

	mgr.RecordFailedPassword("192.0.2.51")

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

func TestInitReloadAndRotateSecret(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "nested", "session.key")
	mgr := NewManager()
	if err := mgr.Init(keyPath); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	first := mgr.GetSecret()
	if len(first) != 32 {
		t.Fatalf("secret length = %d, want 32", len(first))
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat key file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("key permissions = %o, want 0600", perm)
	}

	// Reloading from disk returns the exact same 32-byte secret.
	mgr2 := NewManager()
	if err := mgr2.Init(keyPath); err != nil {
		t.Fatalf("second Init failed: %v", err)
	}
	if !bytes.Equal(first, mgr2.GetSecret()) {
		t.Fatalf("reloaded secret does not match saved key")
	}

	// Rotating replaces the key and invalidates previously issued tokens.
	tok, _ := mgr.CreateSessionToken(time.Hour, "test-password")
	if err := mgr.RotateSecret(keyPath); err != nil {
		t.Fatalf("RotateSecret failed: %v", err)
	}
	rotated := mgr.GetSecret()
	if bytes.Equal(first, rotated) {
		t.Fatalf("RotateSecret kept identical secret")
	}
	if st, _ := mgr.CheckSessionToken(tok, "test-password"); st != TokenInvalid {
		t.Fatalf("old token after rotation = %v, want TokenInvalid", st)
	}
}

func TestHeaderExtractorsAndAuthModes(t *testing.T) {
	mgr := NewManager()
	mgr.SetSecret([]byte("01234567890123456789012345678901"))
	pw := "test-password"
	tok, _ := mgr.CreateSessionToken(time.Hour, pw)

	// X-CloudVault-Token
	reqCV := httptest.NewRequest(http.MethodGet, "/", nil)
	reqCV.Header.Set("X-CloudVault-Token", tok)
	if !HasHeaderCredentials(reqCV) {
		t.Errorf("HasHeaderCredentials(X-CloudVault-Token) = false, want true")
	}
	if got := ExtractRequestToken(reqCV); got != tok {
		t.Errorf("ExtractRequestToken(X-CloudVault-Token) = %q, want %q", got, tok)
	}
	if got := ExtractHeaderCredential(reqCV); got != tok {
		t.Errorf("ExtractHeaderCredential(X-CloudVault-Token) = %q, want %q", got, tok)
	}
	if res := mgr.AuthenticateRequest(reqCV, pw); res.Status != StatusValid {
		t.Errorf("X-CloudVault-Token auth = %v, want StatusValid", res.Status)
	}

	// X-API-Key
	reqAPI := httptest.NewRequest(http.MethodGet, "/", nil)
	reqAPI.Header.Set("X-API-Key", tok)
	if !HasHeaderCredentials(reqAPI) {
		t.Errorf("HasHeaderCredentials(X-API-Key) = false, want true")
	}
	if got := ExtractRequestToken(reqAPI); got != tok {
		t.Errorf("ExtractRequestToken(X-API-Key) = %q, want %q", got, tok)
	}
	if got := ExtractHeaderCredential(reqAPI); got != tok {
		t.Errorf("ExtractHeaderCredential(X-API-Key) = %q, want %q", got, tok)
	}
	if res := mgr.AuthenticateRequest(reqAPI, pw); res.Status != StatusValid {
		t.Errorf("X-API-Key auth = %v, want StatusValid", res.Status)
	}

	// Cookie extraction
	reqCookie := httptest.NewRequest(http.MethodGet, "/", nil)
	reqCookie.AddCookie(&http.Cookie{Name: "cv_session", Value: tok})
	if HasHeaderCredentials(reqCookie) {
		t.Errorf("HasHeaderCredentials(cookie only) = true, want false")
	}
	if got := ExtractRequestToken(reqCookie); got != tok {
		t.Errorf("ExtractRequestToken(cookie) = %q, want %q", got, tok)
	}

	// Basic Auth with password in username field (empty password field)
	reqBasicUser := httptest.NewRequest(http.MethodGet, "/", nil)
	reqBasicUser.SetBasicAuth(pw, "")
	if got := ExtractHeaderCredential(reqBasicUser); got != pw {
		t.Errorf("ExtractHeaderCredential(basic user-only) = %q, want %q", got, pw)
	}
	if res := mgr.AuthenticateRequest(reqBasicUser, pw); res.Status != StatusValid {
		t.Errorf("Basic auth user-only = %v, want StatusValid", res.Status)
	}

	// Basic Auth with password in password field
	reqBasicPass := httptest.NewRequest(http.MethodGet, "/", nil)
	reqBasicPass.SetBasicAuth("user", pw)
	if got := ExtractHeaderCredential(reqBasicPass); got != pw {
		t.Errorf("ExtractHeaderCredential(basic pass) = %q, want %q", got, pw)
	}

	// Empty request
	reqEmpty := httptest.NewRequest(http.MethodGet, "/", nil)
	if got := ExtractRequestToken(reqEmpty); got != "" {
		t.Errorf("ExtractRequestToken(empty) = %q, want empty", got)
	}
	if got := ExtractHeaderCredential(reqEmpty); got != "" {
		t.Errorf("ExtractHeaderCredential(empty) = %q, want empty", got)
	}
	if res := mgr.AuthenticateRequest(reqEmpty, pw); res.Status != StatusNoPassword {
		t.Errorf("empty request auth = %v, want StatusNoPassword", res.Status)
	}

	// ClientIP
	reqIP := httptest.NewRequest(http.MethodGet, "/", nil)
	reqIP.RemoteAddr = "192.0.2.15:54321"
	if got := ClientIP(reqIP); got != "192.0.2.15" {
		t.Errorf("ClientIP(host:port) = %q, want 192.0.2.15", got)
	}
	reqIP.RemoteAddr = "192.0.2.16"
	if got := ClientIP(reqIP); got != "192.0.2.16" {
		t.Errorf("ClientIP(host only) = %q, want 192.0.2.16", got)
	}
}

func TestParseSessionPayloadEdgeCases(t *testing.T) {
	cases := []struct {
		in     string
		wantOK bool
		want   int64
	}{
		{"session:deadbeef:1700000000", true, 1700000000},
		{"session:1700000000", true, 1700000000},
		{"other:deadbeef:1700000000", false, 0},
		{"session::1700000000", false, 0},
		{"session:nothex!:1700000000", false, 0},
		{"session:deadbeef:notanumber", false, 0},
		{"session:notanumber", false, 0},
	}
	for _, tc := range cases {
		got, ok := parseSessionPayload(tc.in)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("parseSessionPayload(%q) = (%d, %v), want (%d, %v)", tc.in, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestResetFailedLoginsAndVerifyMasterPassword(t *testing.T) {
	mgr := NewManager()
	ip := "192.0.2.200"
	for range 12 {
		mgr.RecordFailedPassword(ip)
	}
	if mgr.LoginRetryAfter(ip) <= 0 {
		t.Fatalf("expected ip to be throttled before reset")
	}
	mgr.ResetFailedLogins()
	if wait := mgr.LoginRetryAfter(ip); wait != 0 {
		t.Fatalf("LoginRetryAfter after reset = %v, want 0", wait)
	}
	if !mgr.VerifyMasterPassword("test-password", "test-password") {
		t.Errorf("VerifyMasterPassword(matching) = false, want true")
	}
	if mgr.VerifyMasterPassword("wrong", "test-password") {
		t.Errorf("VerifyMasterPassword(wrong) = true, want false")
	}
}

func TestConcurrentTokenOperations(t *testing.T) {
	mgr := NewManager()
	mgr.SetSecret([]byte("01234567890123456789012345678901"))
	pw := "test-password"

	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			tok, _ := mgr.CreateSessionToken(time.Hour, pw)
			if st, _ := mgr.CheckSessionToken(tok, pw); st != TokenValid {
				t.Errorf("worker %d: expected valid token, got %v", id, st)
			}
			mgr.RevokeToken(tok, pw)
			if st, _ := mgr.CheckSessionToken(tok, pw); st != TokenInvalid {
				t.Errorf("worker %d: expected revoked token, got %v", id, st)
			}
			ip := fmt.Sprintf("192.0.2.%d", (id%10)+1)
			mgr.RecordFailedAuth(ip, "bad-pass")
			_ = mgr.LoginRetryAfter(ip)
		}(i)
	}
	wg.Wait()
}
