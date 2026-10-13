package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// serve sends a request through the full router and middleware chain, as if
// it came from remote (ip:port).
func serve(h http.Handler, method, path, remote string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = remote
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func withPassword(t *testing.T, pw string) http.Handler {
	t.Helper()
	old := masterPassword
	masterPassword = pw
	failedLoginsMu.Lock()
	failedLogins = make(map[string][]time.Time)
	failedLoginsMu.Unlock()
	t.Cleanup(func() {
		masterPassword = old
		failedLoginsMu.Lock()
		failedLogins = make(map[string][]time.Time)
		failedLoginsMu.Unlock()
	})
	if sessionSecret == nil {
		initAuth()
	}
	return newHTTPHandler(newRouter())
}

func errorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("not JSON: %s", w.Body)
	}
	if body["error"] == "" || body["request_id"] == "" {
		t.Fatalf("error format changed: %s", w.Body)
	}
	return body["code"]
}

func TestPingIsPublicAndMinimal(t *testing.T) {
	h := withPassword(t, "test-password")
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		w := serve(h, method, "/api/ping", "203.0.113.5:4000", nil) // remote, no credentials
		if w.Code != http.StatusOK {
			t.Fatalf("%s /api/ping: %d", method, w.Code)
		}
	}
	w := serve(h, http.MethodGet, "/api/ping", "203.0.113.5:4000", nil)
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["app"] != "cloudvault" {
		t.Fatalf("app = %v, want cloudvault", body["app"])
	}
	if body["version"] != Version {
		t.Fatalf("version = %v, want %v", body["version"], Version)
	}
	if body["auth_required"] != true {
		t.Fatalf("auth_required = %v, want true", body["auth_required"])
	}
	features, ok := body["features"].([]any)
	if !ok || len(features) == 0 {
		t.Fatalf("features missing or empty: %v", body["features"])
	}
	expectedFeatures := map[string]bool{
		"token-expired-code":         false,
		"token-expiry":               false,
		"not-found-codes":            false,
		"resume-if-match":            false,
		"upload-session-idle-expiry": false,
		"upload-session-persistent":  false,
		"cut-no-overwrite":           false,
	}
	for _, f := range features {
		if s, ok := f.(string); ok {
			if _, tracked := expectedFeatures[s]; tracked {
				expectedFeatures[s] = true
			}
		}
	}
	for feat, found := range expectedFeatures {
		if !found {
			t.Fatalf("features missing %q: %v", feat, features)
		}
	}
	if Commit != "" && body["commit"] != Commit {
		t.Fatalf("commit = %v, want %v", body["commit"], Commit)
	}
	raw := strings.ToLower(w.Body.String())
	for _, leak := range []string{"/home", "tailscale", "ts.net", "hostname", "user", rootDir} {
		if leak != "" && strings.Contains(raw, strings.ToLower(leak)) {
			t.Fatalf("ping leaks %q: %s", leak, raw)
		}
	}
	if w := serve(h, http.MethodPost, "/api/ping", "203.0.113.5:4000", nil); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/ping: %d", w.Code)
	}
}

func TestUnauthorizedCodes(t *testing.T) {
	h := withPassword(t, "test-password")
	remote := "203.0.113.7:5000"
	cases := []struct {
		name string
		hdr  map[string]string
		want string
	}{
		{"nothing sent", nil, "no_password"},
		{"wrong bearer", map[string]string{"Authorization": "Bearer nope"}, "bad_password"},
		{"wrong token header", map[string]string{"X-CloudVault-Token": "nope"}, "bad_password"},
		{"wrong api key", map[string]string{"X-API-Key": "nope"}, "bad_password"},
		{"stale cookie", map[string]string{"Cookie": "cv_session=expired.value"}, "bad_password"},
		{"expired bearer", map[string]string{"Authorization": "Bearer " + createSessionToken(-1*time.Hour)}, "token_expired"},
		{"expired cookie", map[string]string{"Cookie": "cv_session=" + createSessionToken(-1*time.Hour)}, "token_expired"},
	}
	for _, c := range cases {
		w := serve(h, http.MethodGet, "/api/fs/list?path=/", remote, c.hdr)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s: status %d", c.name, w.Code)
		}
		if got := errorCode(t, w); got != c.want {
			t.Errorf("%s: code %q, want %q", c.name, got, c.want)
		}
	}
	// Other errors keep the existing format (no code).
	w := serve(h, http.MethodGet, "/api/nope", remote, map[string]string{"Authorization": "Bearer test-password"})
	if w.Code != http.StatusNotFound || errorCode(t, w) != "" {
		t.Fatalf("404 format: %d %s", w.Code, w.Body)
	}
}

func TestBearerBruteForceIsThrottled(t *testing.T) {
	h := withPassword(t, "test-password")
	attacker, other, local := "198.51.100.9:6000", "198.51.100.20:6000", "127.0.0.1:7000"

	for i := 0; i < maxFailedLogins; i++ {
		w := serve(h, http.MethodGet, "/api/fs/list?path=/", attacker, map[string]string{"Authorization": "Bearer guess-" + strconv.Itoa(i)})
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i, w.Code)
		}
	}
	// Limit reached: 429 with Retry-After, even for the right password from
	// that IP (no oracle), and on /api/login too (one shared limiter).
	for _, hdr := range []map[string]string{{"Authorization": "Bearer guess-x"}, {"Authorization": "Bearer test-password"}} {
		w := serve(h, http.MethodGet, "/api/fs/list?path=/", attacker, hdr)
		if w.Code != http.StatusTooManyRequests || errorCode(t, w) != "rate_limited" {
			t.Fatalf("after the limit: %d %s", w.Code, w.Body)
		}
		if ra, err := strconv.Atoi(w.Header().Get("Retry-After")); err != nil || ra < 1 || ra > 60 {
			t.Fatalf("Retry-After = %q", w.Header().Get("Retry-After"))
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"test-password"}`))
	req.RemoteAddr = attacker
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("/api/login shares the limit: %d", w.Code)
	}

	// Another IP with the right password still works, and its success does
	// not reset the attacker's counter.
	if w := serve(h, http.MethodGet, "/api/session", other, map[string]string{"Authorization": "Bearer test-password"}); w.Code != http.StatusOK {
		t.Fatalf("other IP, right password: %d %s", w.Code, w.Body)
	}
	if w := serve(h, http.MethodGet, "/api/session", attacker, map[string]string{"Authorization": "Bearer test-password"}); w.Code != http.StatusTooManyRequests {
		t.Fatalf("another IP's success reset the attacker's limit: %d", w.Code)
	}

	// The dashboard on this machine is never locked out, even after many
	// wrong (stale) passwords.
	for i := 0; i < maxFailedLogins*2; i++ {
		serve(h, http.MethodGet, "/api/session", local, map[string]string{"Authorization": "Bearer stale"})
	}
	if w := serve(h, http.MethodGet, "/api/session", local, map[string]string{"Authorization": "Bearer test-password"}); w.Code != http.StatusOK {
		t.Fatalf("local dashboard locked out: %d", w.Code)
	}
	// A local proxy (forwarded headers) is not "this machine".
	for i := 0; i < maxFailedLogins; i++ {
		serve(h, http.MethodGet, "/api/session", "127.0.0.1:7100", map[string]string{"Authorization": "Bearer guess", "X-Forwarded-For": "203.0.113.50"})
	}
	if w := serve(h, http.MethodGet, "/api/session", "127.0.0.1:7100", map[string]string{"Authorization": "Bearer guess", "X-Forwarded-For": "203.0.113.50"}); w.Code != http.StatusTooManyRequests {
		t.Fatalf("proxied requests must be throttled: %d", w.Code)
	}
}

func TestLoginRetryAfter(t *testing.T) {
	failedLoginsMu.Lock()
	failedLogins = map[string][]time.Time{}
	now := time.Now()
	for i := 0; i < maxFailedLogins; i++ {
		failedLogins["192.0.2.1"] = append(failedLogins["192.0.2.1"], now.Add(-50*time.Second+time.Duration(i)*time.Second))
	}
	failedLogins["192.0.2.2"] = []time.Time{now.Add(-2 * time.Minute)} // expired
	failedLoginsMu.Unlock()
	t.Cleanup(func() {
		failedLoginsMu.Lock()
		failedLogins = make(map[string][]time.Time)
		failedLoginsMu.Unlock()
	})

	if wait := loginRetryAfter("192.0.2.1"); wait < 9*time.Second || wait > 11*time.Second {
		t.Fatalf("wait = %s, want about 10s (oldest attempt leaves the window)", wait)
	}
	if loginRetryAfter("192.0.2.2") != 0 {
		t.Fatal("expired attempts must not count")
	}
	failedLoginsMu.Lock()
	_, kept := failedLogins["192.0.2.2"]
	failedLoginsMu.Unlock()
	if kept {
		t.Fatal("expired entries must be dropped (no unbounded growth)")
	}
}
