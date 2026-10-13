package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestSessionTokenDualMode(t *testing.T) {
	initAuth()

	token := createSessionToken(1 * time.Hour)
	if token == "" {
		t.Fatal("expected non-empty session token")
	}

	// 1. Valid via Cookie
	reqCookie, _ := http.NewRequest("GET", "/api/fs/list", nil)
	reqCookie.AddCookie(&http.Cookie{Name: "cv_session", Value: token})
	if !hasValidSession(reqCookie) {
		t.Error("expected hasValidSession=true for valid cv_session cookie")
	}

	// 2. Valid via Authorization: Bearer
	reqBearer, _ := http.NewRequest("GET", "/api/fs/list", nil)
	reqBearer.Header.Set("Authorization", "Bearer "+token)
	if !hasValidSession(reqBearer) {
		t.Error("expected hasValidSession=true for valid Authorization: Bearer header")
	}

	// 3. Valid via X-CloudVault-Token
	reqHeader, _ := http.NewRequest("GET", "/api/fs/list", nil)
	reqHeader.Header.Set("X-CloudVault-Token", token)
	if !hasValidSession(reqHeader) {
		t.Error("expected hasValidSession=true for valid X-CloudVault-Token header")
	}

	// 4. Invalid token
	reqInvalid, _ := http.NewRequest("GET", "/api/fs/list", nil)
	reqInvalid.Header.Set("Authorization", "Bearer invalid-token-xyz")
	if hasValidSession(reqInvalid) {
		t.Error("expected hasValidSession=false for invalid token")
	}

	// 5. Expired token
	expiredToken := createSessionToken(-1 * time.Hour)
	reqExpired, _ := http.NewRequest("GET", "/api/fs/list", nil)
	reqExpired.Header.Set("Authorization", "Bearer "+expiredToken)
	if hasValidSession(reqExpired) {
		t.Error("expected hasValidSession=false for expired token")
	}
}

func TestSessionSecretPersistence(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "cv-auth-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	origHome := os.Getenv("HOME")
	defer func() { _ = os.Setenv("HOME", origHome) }()
	_ = os.Setenv("HOME", tmpDir)

	// Step 1: Initialize auth; should generate and persist key
	initAuth()
	token := createSessionToken(1 * time.Hour)

	keyPath := sessionKeyPath()
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("session key file was not created at %s: %v", keyPath, err)
	}
	// Verify file permissions: only owner can read/write (0600)
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Errorf("expected session key file permission 0600, got %04o", perm)
	}

	// Step 2: Wipe sessionSecret variable in RAM
	sessionSecret = nil

	// Step 3: Re-initialize auth; must reload existing key file
	initAuth()

	// Step 4: Token created BEFORE restart MUST still verify!
	if !verifySessionToken(token) {
		t.Error("expected session token to remain valid across server reloads with persistent key")
	}
}

func TestLoginReturnsToken(t *testing.T) {
	initAuth()
	masterPassword = "test-secret-password-123"

	failedLoginsMu.Lock()
	failedLogins = make(map[string][]time.Time)
	failedLoginsMu.Unlock()

	body := []byte(`{"password":"test-secret-password-123"}`)
	req := httptest.NewRequest("POST", "/api/login", bytes.NewReader(body))
	req.RemoteAddr = "198.51.100.88:1234"
	rec := httptest.NewRecorder()

	handleLogin(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
		Token   string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse login response: %v", err)
	}

	if !resp.Success {
		t.Error("expected success=true")
	}
	if resp.Token == "" {
		t.Error("expected non-empty token in login JSON response for desktop clients")
	}
	if !verifySessionToken(resp.Token) {
		t.Error("expected token returned in JSON to be valid session token")
	}

	// Verify cookie is also set for web clients
	cookie := rec.Result().Cookies()
	foundCookie := false
	for _, c := range cookie {
		if c.Name == "cv_session" && c.Value == resp.Token {
			foundCookie = true
			break
		}
	}
	if !foundCookie {
		t.Error("expected cv_session cookie to also be set matching returned token")
	}
}

func TestExpiredTokenDoesNotTriggerBruteForceThrottle(t *testing.T) {
	initAuth()
	masterPassword = "test-secret-password-123"

	failedLoginsMu.Lock()
	failedLogins = make(map[string][]time.Time)
	failedLoginsMu.Unlock()

	expiredToken := createSessionToken(-1 * time.Hour)
	remoteIP := "198.51.100.77:4321"

	router := newRouter()

	// Send 15 requests with an expired token (exceeding the 10 failed login threshold).
	// Because the HMAC is genuine and the token is merely expired, NONE of them should count
	// toward the brute-force limiter, and every request must receive 401 with code token_expired.
	for i := 0; i < 15; i++ {
		req := httptest.NewRequest("GET", "/api/fs/list?path=/", nil)
		req.RemoteAddr = remoteIP
		req.Header.Set("Authorization", "Bearer "+expiredToken)
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401 Unauthorized, got %d (body: %s)", i, rec.Code, rec.Body.String())
		}
		var errResp struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
			t.Fatalf("attempt %d: invalid JSON: %v", i, err)
		}
		if errResp.Code != "token_expired" {
			t.Fatalf("attempt %d: expected code token_expired, got %q", i, errResp.Code)
		}
	}

	// Verify retryAfter is 0 (the IP is not locked out).
	if wait := loginRetryAfter("198.51.100.77"); wait > 0 {
		t.Fatalf("remote IP was throttled for %v, want 0", wait)
	}
}

func TestInvalidTokenBurstDeduplication(t *testing.T) {
	initAuth()
	masterPassword = "test-secret-password-123"

	failedLoginsMu.Lock()
	failedLogins = make(map[string][]time.Time)
	failedLoginsMu.Unlock()
	failedTokensMu.Lock()
	failedTokens = make(map[[32]byte]time.Time)
	failedTokensMu.Unlock()

	remoteIP := "198.51.100.88:4321"
	router := newRouter()

	staleToken := base64.URLEncoding.EncodeToString([]byte("session:9999999999|0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"))

	// 1. Send 15 requests with the exact same invalid token (simulating a client burst
	// when sessionSecret changed). Only 1 failure should be recorded.
	for i := 0; i < 15; i++ {
		req := httptest.NewRequest("GET", "/api/fs/list?path=/", nil)
		req.RemoteAddr = remoteIP
		req.Header.Set("Authorization", "Bearer "+staleToken)
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("burst attempt %d: expected 401 Unauthorized, got %d", i, rec.Code)
		}
	}

	// Because all 15 attempts used the same credential, only 1 was counted.
	if wait := loginRetryAfter("198.51.100.88"); wait > 0 {
		t.Fatalf("burst of identical invalid token caused throttling for %v, want 0", wait)
	}

	// 2. Now send 10 DISTINCT invalid tokens. This simulates a real dictionary attack
	// and MUST trigger rate limiting.
	for i := 0; i < maxFailedLogins; i++ {
		req := httptest.NewRequest("GET", "/api/fs/list?path=/", nil)
		req.RemoteAddr = remoteIP
		req.Header.Set("Authorization", fmt.Sprintf("Bearer attacker-guess-%d", i))
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)
	}

	// The IP must now be throttled (429).
	req := httptest.NewRequest("GET", "/api/fs/list?path=/", nil)
	req.RemoteAddr = remoteIP
	req.Header.Set("Authorization", "Bearer any-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 Too Many Requests after distinct brute force guesses, got %d", rec.Code)
	}
}

func TestSessionAndLoginExpiresAt(t *testing.T) {
	initAuth()
	masterPassword = "test-secret-password-123"

	// 1. Login returns expires_at in ms
	body := []byte(`{"password":"test-secret-password-123"}`)
	req := httptest.NewRequest("POST", "/api/login", bytes.NewReader(body))
	req.RemoteAddr = "198.51.100.99:1234"
	rec := httptest.NewRecorder()

	handleLogin(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("login: expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
	}

	var loginResp struct {
		Success   bool   `json:"success"`
		Token     string `json:"token"`
		ExpiresAt int64  `json:"expires_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &loginResp); err != nil {
		t.Fatalf("failed to parse login response: %v", err)
	}
	if loginResp.ExpiresAt <= time.Now().UnixMilli() {
		t.Fatalf("expected expires_at in the future, got %d", loginResp.ExpiresAt)
	}

	// 2. GET /api/session with the Bearer token returns expires_at
	router := newRouter()
	sessReq := httptest.NewRequest("GET", "/api/session", nil)
	sessReq.RemoteAddr = "198.51.100.99:1234"
	sessReq.Header.Set("Authorization", "Bearer "+loginResp.Token)
	sessRec := httptest.NewRecorder()

	router.ServeHTTP(sessRec, sessReq)

	if sessRec.Code != http.StatusOK {
		t.Fatalf("session check: expected 200 OK, got %d: %s", sessRec.Code, sessRec.Body.String())
	}

	var sessResp struct {
		Authenticated bool  `json:"authenticated"`
		ExpiresAt     int64 `json:"expires_at"`
	}
	if err := json.Unmarshal(sessRec.Body.Bytes(), &sessResp); err != nil {
		t.Fatalf("failed to parse session response: %v", err)
	}
	if !sessResp.Authenticated {
		t.Error("expected authenticated=true")
	}
	// ExpiresAt from /api/session should match the token's expiration
	if sessResp.ExpiresAt <= time.Now().UnixMilli() {
		t.Fatalf("expected session expires_at in the future, got %d", sessResp.ExpiresAt)
	}
}
