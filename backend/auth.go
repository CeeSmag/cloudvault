package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	sessionSecret  []byte
	failedLoginsMu sync.Mutex
	failedLogins   = make(map[string][]time.Time)
)

func sessionKeyPath() string {
	home := getUserHome()
	if home != "" && home != "/home" {
		return filepath.Join(home, ".config", "cloudvault-session.key")
	}
	return "cloudvault-session.key"
}

func initAuth() {
	keyPath := sessionKeyPath()
	if data, err := os.ReadFile(keyPath); err == nil && len(data) == 32 {
		sessionSecret = data
		return
	}

	sessionSecret = make([]byte, 32)
	if _, err := rand.Read(sessionSecret); err != nil {
		panic("Failed to generate secure random session secret: " + err.Error())
	}

	// Persist session key with owner-only (0600) permissions
	_ = os.MkdirAll(filepath.Dir(keyPath), 0700)
	_ = os.WriteFile(keyPath, sessionSecret, 0600)
}

// Failed sign-ins allowed per IP within loginWindowDur.
const (
	maxFailedLogins = 10
	loginWindowDur  = time.Minute
)

// loginRetryAfter returns how long ip must wait before trying a password
// again (0 when it may try now). The /api/login and API-header failures
// all count in this one per-IP limiter.
func loginRetryAfter(ip string) time.Duration {
	failedLoginsMu.Lock()
	defer failedLoginsMu.Unlock()
	now := time.Now()
	cutoff := now.Add(-loginWindowDur)
	attempts := failedLogins[ip]
	valid := attempts[:0]
	for _, t := range attempts {
		if t.After(cutoff) {
			valid = append(valid, t)
		}
	}
	if len(valid) == 0 {
		delete(failedLogins, ip)
		return 0
	}
	failedLogins[ip] = valid
	if len(valid) < maxFailedLogins {
		return 0
	}
	// Allowed again once the oldest counted failure leaves the window.
	return valid[len(valid)-maxFailedLogins].Add(loginWindowDur).Sub(now)
}

// clientIP is the request's remote IP (without the port).
func clientIP(r *http.Request) string {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || ip == "" {
		return r.RemoteAddr
	}
	return ip
}

// headerCredentials reports whether the request sent a password or token in
// a header (Authorization, X-CloudVault-Token, X-API-Key).
func headerCredentials(r *http.Request) bool {
	return strings.TrimSpace(r.Header.Get("Authorization")) != "" ||
		strings.TrimSpace(r.Header.Get("X-CloudVault-Token")) != "" ||
		strings.TrimSpace(r.Header.Get("X-API-Key")) != ""
}

func recordFailedLogin(ip string) {
	failedLoginsMu.Lock()
	defer failedLoginsMu.Unlock()
	failedLogins[ip] = append(failedLogins[ip], time.Now())
}

func createSessionToken(duration time.Duration) string {
	expires := time.Now().Add(duration).Unix()
	msg := fmt.Sprintf("session:%d", expires)
	mac := hmac.New(sha256.New, sessionSecret)
	mac.Write([]byte(msg))
	sig := mac.Sum(nil)
	payload := fmt.Sprintf("%s|%x", msg, sig)
	return base64.URLEncoding.EncodeToString([]byte(payload))
}

func verifySessionToken(token string) bool {
	raw, err := base64.URLEncoding.DecodeString(token)
	if err != nil {
		return false
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 {
		return false
	}
	mac := hmac.New(sha256.New, sessionSecret)
	mac.Write([]byte(parts[0]))
	expectedSig := fmt.Sprintf("%x", mac.Sum(nil))
	if !hmac.Equal([]byte(parts[1]), []byte(expectedSig)) {
		return false
	}
	var expires int64
	if _, err := fmt.Sscanf(parts[0], "session:%d", &expires); err != nil {
		return false
	}
	return time.Now().Unix() <= expires
}

func handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if serverLocked.Load() || masterPassword == "" {
		writeError(w, r, http.StatusServiceUnavailable, lockedMessage)
		return
	}

	clientIP, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || clientIP == "" {
		clientIP = r.RemoteAddr
	}

	if wait := loginRetryAfter(clientIP); wait > 0 {
		writeRateLimited(w, r, wait, "Too many failed login attempts. Please wait 1 minute before retrying.")
		return
	}

	// Limit login payload size
	r.Body = http.MaxBytesReader(w, r.Body, 1024*64)
	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid request payload")
		return
	}

	// Constant-time password check prevents timing side-channel attacks
	if subtle.ConstantTimeCompare([]byte(req.Password), []byte(masterPassword)) != 1 {
		recordFailedLogin(clientIP)
		time.Sleep(300 * time.Millisecond) // Throttle rapid brute-force dictionary attempts
		writeError(w, r, http.StatusUnauthorized, "Invalid password")
		return
	}

	isHTTPS := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
	token := createSessionToken(7 * 24 * time.Hour)
	http.SetCookie(w, &http.Cookie{
		Name:     "cv_session",
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   isHTTPS,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   7 * 86400,
	})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Authenticated successfully",
		"token":   token,
	})
}

func handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     "cv_session",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
	})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Logged out successfully",
	})
}

// handleSession is a cheap "am I signed in?" probe for the web UI. It sits
// behind authMiddleware, so reaching it means the session is valid.
func handleSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"authenticated":true}`))
}

func authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serverLocked.Load() {
			writeError(w, r, http.StatusServiceUnavailable, lockedMessage)
			return
		}
		// Passwords sent in headers (Bearer, X-CloudVault-Token, X-API-Key)
		// share /api/login's per-IP limit, so the master password cannot be
		// brute-forced through the API. The dashboard on this machine is
		// exempt (a stale password must not lock it out); cookies are not
		// counted (an expired browser session is not a guess).
		ip := clientIP(r)
		throttled := headerCredentials(r) && !isDirectLocalRequest(r)
		if throttled {
			if wait := loginRetryAfter(ip); wait > 0 {
				writeRateLimited(w, r, wait, "Too many failed sign-in attempts. Please wait before retrying.")
				return
			}
		}
		if !hasValidSession(r) {
			code := "bad_password"
			if !headerCredentials(r) {
				if _, err := r.Cookie("cv_session"); err != nil {
					code = "no_password"
				}
			}
			if throttled {
				recordFailedLogin(ip)
			}
			writeErrorCode(w, r, http.StatusUnauthorized, "Unauthorized: authentication required", code)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// masterPasswordMatches reports whether pass is the master password, in
// constant time so the comparison leaks nothing about it. An unset master
// password matches nothing.
func masterPasswordMatches(pass string) bool {
	return masterPassword != "" && subtle.ConstantTimeCompare([]byte(pass), []byte(masterPassword)) == 1
}

// hasValidSession checks if the incoming HTTP request carries a verified session via:
// 1. Authorization: Bearer <token or master_password> header (standard API / desktop client)
// 2. X-CloudVault-Token / X-API-Key headers (alternative client headers)
// 3. cv_session cookie (browser web app)
func hasValidSession(r *http.Request) bool {
	// 1. Authorization: Bearer <token or master_password>
	authHeader := r.Header.Get("Authorization")
	if strings.HasPrefix(authHeader, "Bearer ") {
		token := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
		if token != "" {
			if verifySessionToken(token) {
				return true
			}
			if masterPassword != "" && subtle.ConstantTimeCompare([]byte(token), []byte(masterPassword)) == 1 {
				return true
			}
		}
	}

	// 2. X-CloudVault-Token / X-API-Key
	if token := strings.TrimSpace(r.Header.Get("X-CloudVault-Token")); token != "" {
		if verifySessionToken(token) || (masterPassword != "" && subtle.ConstantTimeCompare([]byte(token), []byte(masterPassword)) == 1) {
			return true
		}
	}
	if key := strings.TrimSpace(r.Header.Get("X-API-Key")); key != "" {
		if masterPassword != "" && subtle.ConstantTimeCompare([]byte(key), []byte(masterPassword)) == 1 {
			return true
		}
	}

	// 3. Browser session cookie: cv_session
	cookie, err := r.Cookie("cv_session")
	return err == nil && verifySessionToken(cookie.Value)
}

// handlePing serves GET/HEAD /api/ping without authentication so clients
// (VaultDrive) can tell a CloudVault server from any other web server. It
// reveals only the app name and version: no host, paths, users or Tailscale
// details.
func handlePing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"app":           "cloudvault",
		"version":       Version,
		"auth_required": true,
	})
}
