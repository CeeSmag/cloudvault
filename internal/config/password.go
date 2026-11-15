package config

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	argon2Prefix  = "$argon2id$v=19$m=65536,t=1,p=4$"
	argon2Time    = 1
	argon2Memory  = 64 * 1024
	argon2Threads = 4
	argon2KeyLen  = 32
	argon2SaltLen = 16
)

// IsPasswordHash reports whether stored is an encoded Argon2id password hash.
func IsPasswordHash(stored string) bool {
	return strings.HasPrefix(stored, argon2Prefix)
}

// HashPassword hashes a plaintext password with Argon2id (or returns stored unchanged if already hashed or empty).
func HashPassword(password string) (string, error) {
	if password == "" || IsPasswordHash(password) {
		return password, nil
	}
	var salt [argon2SaltLen]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return "", fmt.Errorf("failed to generate password salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt[:], argon2Time, argon2Memory, argon2Threads, argon2KeyLen)
	return fmt.Sprintf("%s%s$%s",
		argon2Prefix,
		base64.RawStdEncoding.EncodeToString(salt[:]),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// VerifyPassword checks candidate against stored (supporting both Argon2id hashes and legacy plaintext).
func VerifyPassword(candidate, stored string) bool {
	if candidate == "" || stored == "" {
		return false
	}
	if !IsPasswordHash(stored) {
		return subtle.ConstantTimeCompare([]byte(candidate), []byte(stored)) == 1
	}
	rest := strings.TrimPrefix(stored, argon2Prefix)
	saltB64, keyB64, ok := strings.Cut(rest, "$")
	if !ok {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(saltB64)
	wantKey, err2 := base64.RawStdEncoding.DecodeString(keyB64)
	if err1 != nil || err2 != nil || len(salt) == 0 || len(wantKey) == 0 {
		return false
	}
	gotKey := argon2.IDKey([]byte(candidate), salt, argon2Time, argon2Memory, argon2Threads, uint32(len(wantKey)))
	return subtle.ConstantTimeCompare(gotKey, wantKey) == 1
}
