package main

import (
	"bytes"
	"encoding/json"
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
