package config

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	argon2Prefix     = "$argon2id$v=19$m=65536,t=1,p=4$"
	argon2Time       = 1
	argon2Memory     = 64 * 1024
	argon2Threads    = 4
	argon2KeyLen     = 32
	argon2SaltLen    = 16
	maxPasswordBytes = 4096
	minPasswordChars = 8
)

// CheckNewPassword says what is wrong with a master password that somebody sets now.
// One that is in use already stays valid, whatever its length.
func CheckNewPassword(password string) error {
	if utf8.RuneCountInString(password) < minPasswordChars {
		return fmt.Errorf("the password must have at least %d characters", minPasswordChars)
	}
	return nil
}

// argon2Slots caps how many Argon2id computations run at once. Each one
// allocates argon2Memory KiB (64 MiB), and logins and Basic-auth requests
// reach it before the per-IP throttle has counted them, so without a cap a
// burst of parallel requests could take gigabytes of memory.
var argon2Slots = make(chan struct{}, 2)

func argon2Key(ctx context.Context, password, salt []byte, keyLen uint32) ([]byte, error) {
	select {
	case argon2Slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-argon2Slots }()
	return argon2.IDKey(password, salt, argon2Time, argon2Memory, argon2Threads, keyLen), nil
}

// IsPasswordHash reports whether stored is an encoded Argon2id password hash.
func IsPasswordHash(stored string) bool {
	return strings.HasPrefix(stored, argon2Prefix)
}

// HashPassword hashes a plaintext password with Argon2id (or returns stored unchanged if already hashed or empty).
func HashPassword(password string) (string, error) {
	if password == "" || IsPasswordHash(password) {
		return password, nil
	}
	if len(password) > maxPasswordBytes {
		return "", fmt.Errorf("password exceeds maximum length (%d bytes)", maxPasswordBytes)
	}
	var salt [argon2SaltLen]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return "", fmt.Errorf("failed to generate password salt: %w", err)
	}
	key, err := argon2Key(context.Background(), []byte(password), salt[:], argon2KeyLen)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%s$%s",
		argon2Prefix,
		base64.RawStdEncoding.EncodeToString(salt[:]),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// VerifyPassword checks candidate against stored (supporting both Argon2id hashes and legacy plaintext).
func VerifyPassword(candidate, stored string) bool {
	ok, _ := VerifyPasswordContext(context.Background(), candidate, stored)
	return ok
}

// VerifyPasswordContext checks candidate against stored while honoring ctx
// cancellation if all Argon2id slots are currently busy.
func VerifyPasswordContext(ctx context.Context, candidate, stored string) (bool, error) {
	if candidate == "" || stored == "" || len(candidate) > maxPasswordBytes {
		return false, nil
	}
	if !IsPasswordHash(stored) {
		return subtle.ConstantTimeCompare([]byte(candidate), []byte(stored)) == 1, nil
	}
	rest := strings.TrimPrefix(stored, argon2Prefix)
	saltB64, keyB64, ok := strings.Cut(rest, "$")
	if !ok {
		return false, nil
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(saltB64)
	wantKey, err2 := base64.RawStdEncoding.DecodeString(keyB64)
	if err1 != nil || err2 != nil || len(salt) == 0 || len(wantKey) == 0 {
		return false, nil
	}
	gotKey, err := argon2Key(ctx, []byte(candidate), salt, uint32(len(wantKey)))
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(gotKey, wantKey) == 1, nil
}
