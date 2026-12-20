package auth

import (
	"bytes"
	"context"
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
	"sync/atomic"
	"syscall"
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

type derivedKey struct {
	pw  string
	key [sha256.Size]byte
}

// Manager handles session secrets, token issuance, revocation, and login rate-limiting.
type Manager struct {
	secret           []byte
	keyPath          string
	secretMu         sync.RWMutex
	cachedKey        atomic.Pointer[derivedKey]
	failedLoginsMu   sync.Mutex
	failedLogins     map[string][]time.Time
	lastLoginPrune   time.Time
	failedTokensMu   sync.Mutex
	failedTokens     map[[32]byte]time.Time
	lastTokenPrune   time.Time
	revokedMu        sync.Mutex
	revokedTokens    map[[32]byte]int64
	lastRevokedPrune time.Time
	revokedCount     atomic.Int64
	inFlightMu       sync.Mutex
	inFlightLogins   map[string]int
}

// NewManager creates a new authentication manager initialized with an ephemeral
// 32-byte random signing secret. Call Init() to load or persist a durable secret.
func NewManager() *Manager {
	secret := make([]byte, 32)
	_, _ = rand.Read(secret)
	return &Manager{
		secret:         secret,
		failedLogins:   make(map[string][]time.Time),
		failedTokens:   make(map[[32]byte]time.Time),
		revokedTokens:  make(map[[32]byte]int64),
		inFlightLogins: make(map[string]int),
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

	if info, err := os.Lstat(target); err == nil {
		if trustedKeyFile(info) {
			if data, rErr := os.ReadFile(target); rErr == nil && len(data) == 32 {
				m.secret = data
				m.keyPath = target
				m.cachedKey.Store(nil)
				return nil
			}
		} else {
			return fmt.Errorf("refusing untrusted session key file %s: must be a regular 0600 file owned by current user", target)
		}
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
	m.cachedKey.Store(nil)
	return nil
}

func trustedKeyFile(info os.FileInfo) bool {
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return false
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Uid == uint32(os.Getuid())
	}
	return true
}

// SetSecret sets the session secret directly (primarily for testing).
func (m *Manager) SetSecret(secret []byte) {
	m.secretMu.Lock()
	defer m.secretMu.Unlock()
	m.secret = secret
	m.cachedKey.Store(nil)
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
	maxFailedLogins        = 10
	loginWindowDur         = time.Minute
	maxTrackedIPs          = 10000
	maxTrackedTokens       = 10000
	pruneInterval          = 10 * time.Second
	maxInFlightLoginsPerIP = 2
)

// AcquireLoginSlot caps concurrent in-flight password verifications per client IP
// so a burst of parallel logins cannot bypass the per-IP rate limit and starve
// Argon2id slots.
func (m *Manager) AcquireLoginSlot(ip string) (func(), bool) {
	m.inFlightMu.Lock()
	if m.inFlightLogins == nil {
		m.inFlightLogins = make(map[string]int)
	}
	if m.inFlightLogins[ip] >= maxInFlightLoginsPerIP {
		m.inFlightMu.Unlock()
		return nil, false
	}
	m.inFlightLogins[ip]++
	m.inFlightMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			m.inFlightMu.Lock()
			if n := m.inFlightLogins[ip]; n <= 1 {
				delete(m.inFlightLogins, ip)
			} else {
				m.inFlightLogins[ip] = n - 1
			}
			m.inFlightMu.Unlock()
		})
	}, true
}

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

// RecordFailedLogin records a failed attempt for ip and amortizes stale-entry pruning.
func (m *Manager) RecordFailedLogin(ip string) {
	m.failedLoginsMu.Lock()
	defer m.failedLoginsMu.Unlock()
	now := time.Now()
	cutoff := now.Add(-loginWindowDur)
	if len(m.failedLogins) >= maxTrackedIPs || now.Sub(m.lastLoginPrune) >= pruneInterval {
		m.lastLoginPrune = now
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
		if len(m.failedLogins) >= maxTrackedIPs {
			for k := range m.failedLogins {
				if k != ip {
					delete(m.failedLogins, k)
					if len(m.failedLogins) < maxTrackedIPs {
						break
					}
				}
			}
		}
	}
	attempts := m.failedLogins[ip]
	valid := attempts[:0]
	for _, t := range attempts {
		if t.After(cutoff) {
			valid = append(valid, t)
		}
	}
	m.failedLogins[ip] = append(valid, now)
}

var strictBase64URL = base64.URLEncoding.Strict()

func decodeTokenStrict(token string, buf []byte) ([]byte, bool) {
	if token == "" {
		return nil, false
	}
	if maxLen := strictBase64URL.DecodedLen(len(token)); maxLen <= len(buf) {
		n, err := strictBase64URL.Decode(buf, []byte(token))
		if err != nil {
			return nil, false
		}
		return buf[:n], true
	}
	b, err := strictBase64URL.DecodeString(token)
	if err != nil {
		return nil, false
	}
	return b, true
}

// LooksLikeSessionToken reports whether raw is shaped like a canonical HMAC session token.
func LooksLikeSessionToken(raw string) bool {
	var buf [256]byte
	b, ok := decodeTokenStrict(raw, buf[:])
	if !ok {
		return false
	}
	payload, _, hasPipe := bytes.Cut(b, []byte{'|'})
	return hasPipe && bytes.HasPrefix(payload, []byte("session:"))
}

// RecordFailedCredentialLogin records a failed login attempt for ip, deduplicating bursts of identical invalid tokens.
func (m *Manager) RecordFailedCredentialLogin(ip, cred string) {
	var buf [256]byte
	if cred != "" {
		if raw, ok := decodeTokenStrict(cred, buf[:]); ok {
			payload, _, hasPipe := bytes.Cut(raw, []byte{'|'})
			if hasPipe && bytes.HasPrefix(payload, []byte("session:")) {
				h := sha256.Sum256(raw)
				now := time.Now()
				m.failedTokensMu.Lock()
				last, seen := m.failedTokens[h]
				if seen && now.Sub(last) < loginWindowDur {
					m.failedTokensMu.Unlock()
					return
				}
				if len(m.failedTokens) >= maxTrackedTokens || now.Sub(m.lastTokenPrune) >= pruneInterval {
					m.lastTokenPrune = now
					cutoff := now.Add(-loginWindowDur)
					for k, t := range m.failedTokens {
						if t.Before(cutoff) {
							delete(m.failedTokens, k)
						}
					}
					if len(m.failedTokens) >= maxTrackedTokens {
						for k := range m.failedTokens {
							delete(m.failedTokens, k)
							if len(m.failedTokens) < maxTrackedTokens {
								break
							}
						}
					}
				}
				m.failedTokens[h] = now
				m.failedTokensMu.Unlock()
			}
		}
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
	signingKey, ok := m.effectiveSecret(pw)
	if !ok {
		return "", 0
	}

	var nonce [16]byte
	_, _ = rand.Read(nonce[:])

	expires := time.Now().Add(duration).Unix()
	var payloadBuf [140]byte
	p := append(payloadBuf[:0], "session:"...)
	var hexNonce [32]byte
	hex.Encode(hexNonce[:], nonce[:])
	p = append(p, hexNonce[:]...)
	p = append(p, ':')
	p = strconv.AppendInt(p, expires, 10)
	msgLen := len(p)

	mac := hmac.New(sha256.New, signingKey)
	mac.Write(p[:msgLen])
	var sig [sha256.Size]byte
	mac.Sum(sig[:0])

	p = append(p, '|')
	var hexSig [sha256.Size * 2]byte
	hex.Encode(hexSig[:], sig[:])
	p = append(p, hexSig[:]...)

	token := base64.URLEncoding.EncodeToString(p)
	return token, expires * 1000
}

func (m *Manager) effectiveSecret(masterPassword string) ([]byte, bool) {
	if masterPassword != "" {
		if dk := m.cachedKey.Load(); dk != nil && dk.pw == masterPassword {
			return dk.key[:], true
		}
	}
	m.secretMu.RLock()
	defer m.secretMu.RUnlock()
	if len(m.secret) == 0 {
		return nil, false
	}
	if masterPassword == "" {
		return m.secret, true
	}
	if dk := m.cachedKey.Load(); dk != nil && dk.pw == masterPassword {
		return dk.key[:], true
	}
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte("cv-pw-bind:"))
	mac.Write([]byte(masterPassword))
	dk := &derivedKey{pw: masterPassword}
	mac.Sum(dk.key[:0])
	m.cachedKey.Store(dk)
	return dk.key[:], true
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
	var rawBuf [256]byte
	raw, ok := decodeTokenStrict(token, rawBuf[:])
	if !ok {
		return
	}
	expires := expiresMs / 1000
	now := time.Now().Unix()
	h := sha256.Sum256(raw)
	m.revokedMu.Lock()
	if now-m.lastRevokedPrune.Unix() >= int64(pruneInterval.Seconds()) || len(m.revokedTokens) > 0 {
		m.lastRevokedPrune = time.Unix(now, 0)
		for k, exp := range m.revokedTokens {
			if exp < now {
				delete(m.revokedTokens, k)
			}
		}
	}
	m.revokedTokens[h] = expires
	m.revokedCount.Store(int64(len(m.revokedTokens)))
	m.revokedMu.Unlock()
}

func (m *Manager) isRevokedRaw(raw []byte) bool {
	if m.revokedCount.Load() == 0 {
		return false
	}
	h := sha256.Sum256(raw)
	now := time.Now().Unix()
	m.revokedMu.Lock()
	defer m.revokedMu.Unlock()
	exp, ok := m.revokedTokens[h]
	if !ok {
		return false
	}
	if exp < now {
		delete(m.revokedTokens, h)
		m.revokedCount.Store(int64(len(m.revokedTokens)))
		return false
	}
	return true
}

func (m *Manager) isRevoked(token string) bool {
	var rawBuf [256]byte
	raw, ok := decodeTokenStrict(token, rawBuf[:])
	if !ok {
		return m.isRevokedRaw([]byte(token))
	}
	return m.isRevokedRaw(raw)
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
	m.cachedKey.Store(nil)
	return nil
}

// parseSessionPayload extracts the expiry unix timestamp from "session:<nonce>:<expires>" or legacy "session:<expires>".
func parseSessionPayload(msg string) (expires int64, ok bool) {
	return parseSessionPayloadBytes([]byte(msg))
}

// parseSessionPayloadBytes extracts the expiry unix timestamp from "session:<nonce>:<expires>" or legacy "session:<expires>".
func parseSessionPayloadBytes(msg []byte) (expires int64, ok bool) {
	if !bytes.HasPrefix(msg, []byte("session:")) {
		return 0, false
	}
	rest := msg[len("session:"):]
	if idx := bytes.LastIndexByte(rest, ':'); idx >= 0 {
		nonceHex, expBytes := rest[:idx], rest[idx+1:]
		if len(nonceHex) == 0 || len(nonceHex)%2 != 0 || !isLowerHexBytes(nonceHex) {
			return 0, false
		}
		exp, err := parseDecimalInt64(expBytes)
		if err != nil {
			return 0, false
		}
		return exp, true
	}
	exp, err := parseDecimalInt64(rest)
	if err != nil {
		return 0, false
	}
	return exp, true
}

func isLowerHexBytes(b []byte) bool {
	for _, c := range b {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func parseDecimalInt64(b []byte) (int64, error) {
	if len(b) == 0 {
		return 0, strconv.ErrSyntax
	}
	neg := false
	i := 0
	if b[0] == '-' {
		neg = true
		i = 1
		if len(b) == 1 {
			return 0, strconv.ErrSyntax
		}
	}
	var v uint64
	for ; i < len(b); i++ {
		c := b[i]
		if c < '0' || c > '9' {
			return 0, strconv.ErrSyntax
		}
		d := uint64(c - '0')
		if v > (1<<63-1)/10 {
			return strconv.ParseInt(string(b), 10, 64)
		}
		v = v*10 + d
	}
	if neg {
		if v > 1<<63 {
			return 0, strconv.ErrRange
		}
		return -int64(v), nil
	}
	if v > 1<<63-1 {
		return 0, strconv.ErrRange
	}
	return int64(v), nil
}

// CheckSessionToken validates the signature, revocation state, and expiry of a session token.
func (m *Manager) CheckSessionToken(token string, masterPassword ...string) (TokenStatus, int64) {
	var rawBuf [256]byte
	raw, ok := decodeTokenStrict(token, rawBuf[:])
	if !ok {
		return TokenInvalid, 0
	}
	payload, sigHex, hasPipe := bytes.Cut(raw, []byte{'|'})
	if !hasPipe || len(sigHex) != sha256.Size*2 {
		return TokenInvalid, 0
	}
	var gotSig [sha256.Size]byte
	if _, err := hex.Decode(gotSig[:], sigHex); err != nil {
		return TokenInvalid, 0
	}
	// Reject uppercase hex so signature encoding stays canonical (matches CreateSessionToken).
	for _, c := range sigHex {
		if c >= 'A' && c <= 'F' {
			return TokenInvalid, 0
		}
	}

	pw := ""
	if len(masterPassword) > 0 {
		pw = masterPassword[0]
	}
	signingKey, hasSecret := m.effectiveSecret(pw)
	if !hasSecret {
		return TokenInvalid, 0
	}
	mac := hmac.New(sha256.New, signingKey)
	mac.Write(payload)
	var expectedSig [sha256.Size]byte
	mac.Sum(expectedSig[:0])
	if !hmac.Equal(gotSig[:], expectedSig[:]) {
		return TokenInvalid, 0
	}
	if m.isRevokedRaw(raw) {
		return TokenInvalid, 0
	}
	expires, ok := parseSessionPayloadBytes(payload)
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

// VerifyMasterPasswordContext checks a plaintext password while honoring ctx cancellation.
func (m *Manager) VerifyMasterPasswordContext(ctx context.Context, candidate, masterPassword string) (bool, error) {
	return config.VerifyPasswordContext(ctx, candidate, masterPassword)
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
	return m.AuthenticateCandidateContext(context.Background(), candidate, masterPassword)
}

// AuthenticateCandidateContext checks a credential while honoring ctx cancellation during Argon2id verification.
func (m *Manager) AuthenticateCandidateContext(ctx context.Context, candidate, masterPassword string) AuthResult {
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
	if ok, _ := config.VerifyPasswordContext(ctx, candidate, masterPassword); ok {
		return AuthResult{Status: StatusValid}
	}
	return AuthResult{Status: StatusBadPassword}
}

// AuthenticateRequest inspects cookies and authorization headers of an HTTP request.
// Bearer tokens, API keys, and cookies must be signed session tokens (not the raw password);
// HTTP Basic Auth accepts either a session token or the master password.
func (m *Manager) AuthenticateRequest(r *http.Request, masterPassword string) AuthResult {
	return m.AuthenticateRequestContext(r.Context(), r, masterPassword)
}

// AuthenticateRequestContext inspects cookies and authorization headers while honoring ctx cancellation.
func (m *Manager) AuthenticateRequestContext(ctx context.Context, r *http.Request, masterPassword string) AuthResult {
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
		res := m.AuthenticateCandidateContext(ctx, pass, masterPassword)
		if res.Status == StatusValid {
			return res
		}
		if user != "" && res.Status == StatusNoPassword {
			return m.AuthenticateCandidateContext(ctx, user, masterPassword)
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

// ExtractRequestToken returns the session token from Bearer, Basic Auth (if token-shaped),
// X-CloudVault-Token, X-API-Key, or cv_session cookie.
func ExtractRequestToken(r *http.Request) string {
	authHeader := r.Header.Get("Authorization")
	if strings.HasPrefix(authHeader, "Bearer ") {
		if tok := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer ")); tok != "" {
			return tok
		}
	}
	if user, pass, ok := r.BasicAuth(); ok {
		if LooksLikeSessionToken(pass) {
			return pass
		}
		if pass == "" && LooksLikeSessionToken(user) {
			return user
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
