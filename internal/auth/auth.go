package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"cloudvault/internal/config"
)

// TokenStatus represents the state of a verified session token.
type TokenStatus int

const (
	TokenValid TokenStatus = iota
	TokenExpired
	TokenInvalid
)

// AuthStatus represents the overall authentication result of a request.
type AuthStatus int

const (
	StatusValid AuthStatus = iota
	StatusExpired
	StatusBadPassword
	StatusNoPassword
)

// AuthResult holds the outcome of authenticating a request or candidate.
type AuthResult struct {
	Status    AuthStatus
	ExpiresAt int64 // Unix millisecond epoch timestamp (if available)
}

// Manager handles session secrets, token issuance, revocation, and login rate-limiting.
type Manager struct {
	secret         []byte
	keyPath        string
	secretMu       sync.RWMutex
	failedLoginsMu sync.Mutex
	failedLogins   map[string][]time.Time
	failedTokensMu sync.Mutex
	failedTokens   map[[32]byte]time.Time
	revokedMu      sync.Mutex
	revokedTokens  map[[32]byte]int64
}

// NewManager creates a new authentication manager.
func NewManager() *Manager {
	return &Manager{
		failedLogins:  make(map[string][]time.Time),
		failedTokens:  make(map[[32]byte]time.Time),
		revokedTokens: make(map[[32]byte]int64),
	}
}

var defaultManager = NewManager()

// DefaultManager returns the global authentication manager.
func DefaultManager() *Manager {
	return defaultManager
}

// SessionKeyPath locates the session key file in $XDG_CONFIG_HOME/cloudvault-session.key
// (falling back to ~/.config, os.UserConfigDir or os.TempDir, never the working directory).
func SessionKeyPath() string {
	if cfgDir := config.ConfigDir(); cfgDir != "" {
		return filepath.Join(cfgDir, "cloudvault-session.key")
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		return filepath.Join(cfgDir, "cloudvault-session.key")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("cloudvault-session-%d.key", os.Getuid()))
}

// Init loads or generates the 32-byte session secret.
func (m *Manager) Init(keyPath ...string) error {
	m.secretMu.Lock()
	defer m.secretMu.Unlock()

	target := SessionKeyPath()
	if len(keyPath) > 0 && keyPath[0] != "" {
		target = keyPath[0]
	}

	if data, err := os.ReadFile(target); err == nil && len(data) == 32 {
		m.secret = data
		m.keyPath = target
		return nil
	}

	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return fmt.Errorf("failed to generate session secret: %w", err)
	}

	if err := config.WriteFileAtomic(target, secret, 0o600); err != nil {
		return fmt.Errorf("failed to save session secret: %w", err)
	}
	m.secret = secret
	m.keyPath = target
	return nil
}

// SetSecret sets the session secret directly (primarily for testing).
func (m *Manager) SetSecret(secret []byte) {
	m.secretMu.Lock()
	defer m.secretMu.Unlock()
	m.secret = secret
}

// GetSecret returns a copy of the current secret.
func (m *Manager) GetSecret() []byte {
	m.secretMu.RLock()
	defer m.secretMu.RUnlock()
	cp := make([]byte, len(m.secret))
	copy(cp, m.secret)
	return cp
}

const (
	maxFailedLogins = 10
	loginWindowDur  = time.Minute
)

// LoginRetryAfter returns how long ip must wait before trying a password again.
func (m *Manager) LoginRetryAfter(ip string) time.Duration {
	m.failedLoginsMu.Lock()
	defer m.failedLoginsMu.Unlock()

	now := time.Now()
	cutoff := now.Add(-loginWindowDur)
	attempts := m.failedLogins[ip]
	valid := attempts[:0]
	for _, t := range attempts {
		if t.After(cutoff) {
			valid = append(valid, t)
		}
	}
	if len(valid) == 0 {
		delete(m.failedLogins, ip)
		return 0
	}
	m.failedLogins[ip] = valid
	if len(valid) < maxFailedLogins {
		return 0
	}
	return valid[len(valid)-maxFailedLogins].Add(loginWindowDur).Sub(now)
}

// RecordFailedLogin records a failed attempt for ip and prunes stale IP entries.
func (m *Manager) RecordFailedLogin(ip string) {
	m.failedLoginsMu.Lock()
	defer m.failedLoginsMu.Unlock()
	now := time.Now()
	cutoff := now.Add(-loginWindowDur)
	for k, attempts := range m.failedLogins {
		valid := attempts[:0]
		for _, t := range attempts {
			if t.After(cutoff) {
				valid = append(valid, t)
			}
		}
		if len(valid) == 0 {
			delete(m.failedLogins, k)
		} else {
			m.failedLogins[k] = valid
		}
	}
	m.failedLogins[ip] = append(m.failedLogins[ip], now)
}

// LooksLikeSessionToken reports whether raw is shaped like an HMAC session token.
func LooksLikeSessionToken(raw string) bool {
	b, err := base64.URLEncoding.DecodeString(raw)
	if err != nil {
		return false
	}
	parts := strings.SplitN(string(b), "|", 2)
	return len(parts) == 2 && strings.HasPrefix(parts[0], "session:")
}

// RecordFailedCredentialLogin records a failed login attempt for ip, deduplicating bursts of identical invalid tokens.
func (m *Manager) RecordFailedCredentialLogin(ip, cred string) {
	if cred != "" && LooksLikeSessionToken(cred) {
		h := sha256.Sum256([]byte(cred))
		now := time.Now()
		m.failedTokensMu.Lock()
		last, seen := m.failedTokens[h]
		if seen && now.Sub(last) < loginWindowDur {
			m.failedTokensMu.Unlock()
			return
		}
		m.failedTokens[h] = now
		cutoff := now.Add(-loginWindowDur)
		for k, t := range m.failedTokens {
			if t.Before(cutoff) {
				delete(m.failedTokens, k)
			}
		}
		m.failedTokensMu.Unlock()
	}
	m.RecordFailedLogin(ip)
}

// ResetFailedLogins clears the failed logins map (for testing).
func (m *Manager) ResetFailedLogins() {
	m.failedLoginsMu.Lock()
	m.failedLogins = make(map[string][]time.Time)
	m.failedLoginsMu.Unlock()

	m.failedTokensMu.Lock()
	m.failedTokens = make(map[[32]byte]time.Time)
	m.failedTokensMu.Unlock()
}

// CreateSessionToken creates a signed HMAC session token with a unique random nonce.
// If masterPassword is provided, the signing key is bound to it so changing the
// master password invalidates previously issued tokens.
func (m *Manager) CreateSessionToken(duration time.Duration, masterPassword ...string) (string, int64) {
	pw := ""
	if len(masterPassword) > 0 {
		pw = masterPassword[0]
	}
	signingKey := m.effectiveSecret(pw)

	var nonce [16]byte
	_, _ = rand.Read(nonce[:])

	expires := time.Now().Add(duration).Unix()
	msg := fmt.Sprintf("session:%x:%d", nonce[:], expires)
	mac := hmac.New(sha256.New, signingKey)
	mac.Write([]byte(msg))
	sig := mac.Sum(nil)
	payload := fmt.Sprintf("%s|%x", msg, sig)
	token := base64.URLEncoding.EncodeToString([]byte(payload))
	return token, expires * 1000
}

func (m *Manager) effectiveSecret(masterPassword string) []byte {
	m.secretMu.RLock()
	secret := m.secret
	m.secretMu.RUnlock()
	if masterPassword == "" {
		return secret
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("cv-pw-bind:"))
	mac.Write([]byte(masterPassword))
	return mac.Sum(nil)
}

// RevokeToken invalidates a session token until its expiration time.
// Only a token this server signed (under masterPassword) and that has not
// expired is remembered: /api/logout is public, so an unverified token would
// let anyone grow the revocation list with made-up far-future expiries.
func (m *Manager) RevokeToken(token string, masterPassword ...string) {
	if token == "" {
		return
	}
	status, expiresMs := m.CheckSessionToken(token, masterPassword...)
	if status != TokenValid {
		return
	}
	expires := expiresMs / 1000
	now := time.Now().Unix()
	h := sha256.Sum256([]byte(token))
	m.revokedMu.Lock()
	for k, exp := range m.revokedTokens {
		if exp < now {
			delete(m.revokedTokens, k)
		}
	}
	m.revokedTokens[h] = expires
	m.revokedMu.Unlock()
}

func (m *Manager) isRevoked(token string) bool {
	h := sha256.Sum256([]byte(token))
	now := time.Now().Unix()
	m.revokedMu.Lock()
	defer m.revokedMu.Unlock()
	exp, ok := m.revokedTokens[h]
	if !ok {
		return false
	}
	if exp < now {
		delete(m.revokedTokens, h)
		return false
	}
	return true
}

// RotateSecret generates and saves a fresh 32-byte session secret, invalidating all active tokens.
// When called without an explicit keyPath, it rotates the key file previously
// passed to Init (falling back to SessionKeyPath only if Init was never called).
func (m *Manager) RotateSecret(keyPath ...string) error {
	m.secretMu.Lock()
	defer m.secretMu.Unlock()

	target := m.keyPath
	if len(keyPath) > 0 && keyPath[0] != "" {
		target = keyPath[0]
	}
	if target == "" {
		target = SessionKeyPath()
	}

	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return fmt.Errorf("failed to generate session secret: %w", err)
	}
	if err := config.WriteFileAtomic(target, secret, 0o600); err != nil {
		return fmt.Errorf("failed to save session secret: %w", err)
	}
	m.secret = secret
	m.keyPath = target
	return nil
}

// parseSessionPayload extracts the expiry unix timestamp from "session:<nonce>:<expires>" or legacy "session:<expires>".
func parseSessionPayload(msg string) (expires int64, ok bool) {
	if !strings.HasPrefix(msg, "session:") {
		return 0, false
	}
	rest := strings.TrimPrefix(msg, "session:")
	if idx := strings.LastIndexByte(rest, ':'); idx >= 0 {
		nonceHex, expStr := rest[:idx], rest[idx+1:]
		if len(nonceHex) == 0 {
			return 0, false
		}
		if _, err := hex.DecodeString(nonceHex); err != nil {
			return 0, false
		}
		exp, err := strconv.ParseInt(expStr, 10, 64)
		if err != nil {
			return 0, false
		}
		return exp, true
	}
	exp, err := strconv.ParseInt(rest, 10, 64)
	if err != nil {
		return 0, false
	}
	return exp, true
}

// CheckSessionToken validates the signature, revocation state, and expiry of a session token.
func (m *Manager) CheckSessionToken(token string, masterPassword ...string) (TokenStatus, int64) {
	raw, err := base64.URLEncoding.DecodeString(token)
	if err != nil {
		return TokenInvalid, 0
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 {
		return TokenInvalid, 0
	}

	pw := ""
	if len(masterPassword) > 0 {
		pw = masterPassword[0]
	}
	mac := hmac.New(sha256.New, m.effectiveSecret(pw))
	mac.Write([]byte(parts[0]))
	expectedSig := fmt.Sprintf("%x", mac.Sum(nil))
	if !hmac.Equal([]byte(parts[1]), []byte(expectedSig)) {
		return TokenInvalid, 0
	}
	if m.isRevoked(token) {
		return TokenInvalid, 0
	}
	expires, ok := parseSessionPayload(parts[0])
	if !ok {
		return TokenInvalid, 0
	}
	expiresMs := expires * 1000
	if time.Now().Unix() > expires {
		return TokenExpired, expiresMs
	}
	return TokenValid, expiresMs
}

// VerifyMasterPassword checks a plaintext password against the configured master password (hashed or legacy).
func (m *Manager) VerifyMasterPassword(candidate, masterPassword string) bool {
	return config.VerifyPassword(candidate, masterPassword)
}

// AuthenticateToken checks a candidate strictly as a signed HMAC session token.
func (m *Manager) AuthenticateToken(candidate string, masterPassword ...string) AuthResult {
	if candidate == "" {
		return AuthResult{Status: StatusNoPassword}
	}
	status, expiresMs := m.CheckSessionToken(candidate, masterPassword...)
	if status == TokenValid {
		return AuthResult{Status: StatusValid, ExpiresAt: expiresMs}
	}
	if status == TokenExpired {
		return AuthResult{Status: StatusExpired, ExpiresAt: expiresMs}
	}
	return AuthResult{Status: StatusBadPassword}
}

// AuthenticateCandidate checks a credential against the master password or as an HMAC session token.
func (m *Manager) AuthenticateCandidate(candidate, masterPassword string) AuthResult {
	if candidate == "" {
		return AuthResult{Status: StatusNoPassword}
	}
	// The token check is a cheap HMAC; the password check is an Argon2id
	// hash, so a session token never pays for one.
	if LooksLikeSessionToken(candidate) {
		if res := m.AuthenticateToken(candidate, masterPassword); res.Status != StatusBadPassword {
			return res
		}
	}
	if config.VerifyPassword(candidate, masterPassword) {
		return AuthResult{Status: StatusValid}
	}
	return AuthResult{Status: StatusBadPassword}
}

// AuthenticateRequest inspects cookies and authorization headers of an HTTP request.
// Bearer tokens, API keys, and cookies must be signed session tokens (not the raw password);
// HTTP Basic Auth accepts either a session token or the master password.
func (m *Manager) AuthenticateRequest(r *http.Request, masterPassword string) AuthResult {
	// 1. Authorization: Bearer <session_token>
	authHeader := r.Header.Get("Authorization")
	if strings.HasPrefix(authHeader, "Bearer ") {
		token := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
		if token != "" {
			return m.AuthenticateToken(token, masterPassword)
		}
	}

	// 2. HTTP Basic Auth
	if user, pass, ok := r.BasicAuth(); ok {
		res := m.AuthenticateCandidate(pass, masterPassword)
		if res.Status == StatusValid {
			return res
		}
		if user != "" && res.Status == StatusNoPassword {
			return m.AuthenticateCandidate(user, masterPassword)
		}
		return res
	}

	// 3. X-CloudVault-Token / X-API-Key
	if token := strings.TrimSpace(r.Header.Get("X-CloudVault-Token")); token != "" {
		return m.AuthenticateToken(token, masterPassword)
	}
	if token := strings.TrimSpace(r.Header.Get("X-API-Key")); token != "" {
		return m.AuthenticateToken(token, masterPassword)
	}

	// 4. cv_session cookie
	if cookie, err := r.Cookie("cv_session"); err == nil && cookie.Value != "" {
		return m.AuthenticateToken(cookie.Value, masterPassword)
	}

	return AuthResult{Status: StatusNoPassword}
}

// ExtractRequestToken returns the session token from Bearer, X-CloudVault-Token, X-API-Key, or cv_session cookie.
func ExtractRequestToken(r *http.Request) string {
	authHeader := r.Header.Get("Authorization")
	if strings.HasPrefix(authHeader, "Bearer ") {
		if tok := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer ")); tok != "" {
			return tok
		}
	}
	if tok := strings.TrimSpace(r.Header.Get("X-CloudVault-Token")); tok != "" {
		return tok
	}
	if tok := strings.TrimSpace(r.Header.Get("X-API-Key")); tok != "" {
		return tok
	}
	if cookie, err := r.Cookie("cv_session"); err == nil && cookie.Value != "" {
		return cookie.Value
	}
	return ""
}

// ClientIP extracts the remote client IP without the port.
func ClientIP(r *http.Request) string {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || ip == "" {
		return r.RemoteAddr
	}
	return ip
}

// HeaderCredentials reports whether the request sent authentication credentials in headers.
func HeaderCredentials(r *http.Request) bool {
	return strings.TrimSpace(r.Header.Get("Authorization")) != "" ||
		strings.TrimSpace(r.Header.Get("X-CloudVault-Token")) != "" ||
		strings.TrimSpace(r.Header.Get("X-API-Key")) != ""
}

// ExtractHeaderCredential returns the raw credential presented in request headers.
func ExtractHeaderCredential(r *http.Request) string {
	authHeader := r.Header.Get("Authorization")
	if strings.HasPrefix(authHeader, "Bearer ") {
		if tok := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer ")); tok != "" {
			return tok
		}
	}
	if user, pass, ok := r.BasicAuth(); ok {
		if pass != "" {
			return pass
		}
		return user
	}
	if tok := strings.TrimSpace(r.Header.Get("X-CloudVault-Token")); tok != "" {
		return tok
	}
	if tok := strings.TrimSpace(r.Header.Get("X-API-Key")); tok != "" {
		return tok
	}
	return ""
}

// Global convenience wrappers that delegate to DefaultManager
func Init(keyPath ...string) error { return defaultManager.Init(keyPath...) }
func CreateSessionToken(dur time.Duration, masterPassword ...string) (string, int64) {
	return defaultManager.CreateSessionToken(dur, masterPassword...)
}
func CheckSessionToken(token string, masterPassword ...string) (TokenStatus, int64) {
	return defaultManager.CheckSessionToken(token, masterPassword...)
}
func RevokeToken(token string, masterPassword ...string) {
	defaultManager.RevokeToken(token, masterPassword...)
}
func AuthenticateCandidate(c, pw string) AuthResult {
	return defaultManager.AuthenticateCandidate(c, pw)
}
func AuthenticateRequest(r *http.Request, pw string) AuthResult {
	return defaultManager.AuthenticateRequest(r, pw)
}
func LoginRetryAfter(ip string) time.Duration { return defaultManager.LoginRetryAfter(ip) }
func RecordFailedLogin(ip string)             { defaultManager.RecordFailedLogin(ip) }
func RecordFailedCredentialLogin(ip, cred string) {
	defaultManager.RecordFailedCredentialLogin(ip, cred)
}
