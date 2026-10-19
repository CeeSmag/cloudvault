package storage

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// checksumAttr holds the SHA-256 recorded for a file together with the size
// and modification time it was computed for, so a changed file never reuses it.
const checksumAttr = "user.cloudvault.sha256"

// hashSlots bounds how many whole-file hashes run at once, so a client asking
// for the checksum of many big files cannot saturate the disk.
var hashSlots = make(chan struct{}, 2)

// NormalizeSHA256 returns s as lowercase hex, or ErrInvalidChecksum.
func NormalizeSHA256(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) != sha256.Size*2 {
		return "", ErrInvalidChecksum
	}
	if _, err := hex.DecodeString(s); err != nil {
		return "", ErrInvalidChecksum
	}
	return s, nil
}

// ReprDigest formats a hex SHA-256 as the value of an RFC 9530 Repr-Digest
// header ("sha-256=:<base64>:").
func ReprDigest(sumHex string) string {
	raw, err := hex.DecodeString(sumHex)
	if err != nil {
		return ""
	}
	return "sha-256=:" + base64.StdEncoding.EncodeToString(raw) + ":"
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// HashFile streams the file at path through SHA-256 and returns the hex digest.
// It stops early when ctx is cancelled.
func HashFile(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("failed to open file for hashing: %w", err)
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	if _, err := io.CopyBuffer(h, ctxReader{ctx: ctx, r: f}, buf); err != nil {
		return "", fmt.Errorf("failed to hash file: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func checksumRecord(info os.FileInfo, sum string) string {
	return fmt.Sprintf("v1:%d:%d:%s", info.Size(), info.ModTime().UnixNano(), sum)
}

// CachedSHA256 returns the recorded SHA-256 of the file when it is still valid
// for the file's current size and modification time. It never reads the file.
func CachedSHA256(fullPath string, info os.FileInfo) (string, bool) {
	buf := make([]byte, 128)
	n, err := unix.Getxattr(fullPath, checksumAttr, buf)
	if err != nil || n <= 0 {
		return "", false
	}
	val := string(buf[:n])
	prefix := checksumRecord(info, "")
	if !strings.HasPrefix(val, prefix) {
		return "", false
	}
	sum, err := NormalizeSHA256(strings.TrimPrefix(val, prefix))
	if err != nil {
		return "", false
	}
	return sum, true
}

// RecordSHA256 stores sum as the checksum of the file as it is now. Filesystems
// without extended attributes simply do not cache.
func RecordSHA256(fullPath, sum string) {
	info, err := os.Stat(fullPath)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	_ = unix.Setxattr(fullPath, checksumAttr, []byte(checksumRecord(info, sum)), 0)
}

// FileSHA256 returns the SHA-256 of the file at fullPath. A valid recorded
// checksum is returned without reading the file (cached is true) unless
// refresh asks for it to be computed again.
func FileSHA256(ctx context.Context, fullPath string, refresh bool) (sum string, cached bool, err error) {
	info, err := os.Stat(fullPath)
	if err != nil {
		return "", false, fmt.Errorf("failed to stat file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", false, ErrNotAFile
	}
	if !refresh {
		if sum, ok := CachedSHA256(fullPath, info); ok {
			return sum, true, nil
		}
	}

	select {
	case hashSlots <- struct{}{}:
		defer func() { <-hashSlots }()
	case <-ctx.Done():
		return "", false, ctx.Err()
	}

	sum, err = HashFile(ctx, fullPath)
	if err != nil {
		return "", false, err
	}
	// Only record the result when the file did not change while it was read.
	if after, statErr := os.Stat(fullPath); statErr == nil &&
		after.Size() == info.Size() && after.ModTime().Equal(info.ModTime()) {
		_ = unix.Setxattr(fullPath, checksumAttr, []byte(checksumRecord(info, sum)), 0)
	}
	return sum, false, nil
}

// VerifySpool checks a completely received upload against what the client
// declared: its length (when expectedSize is above zero) and its SHA-256 (when
// expectedSHA is set). It returns the SHA-256 when it had to compute it.
func VerifySpool(ctx context.Context, tmpPath string, expectedSize int64, expectedSHA string) (string, error) {
	info, err := os.Stat(tmpPath)
	if err != nil {
		return "", fmt.Errorf("failed to stat upload: %w", err)
	}
	if expectedSize > 0 && info.Size() != expectedSize {
		return "", fmt.Errorf("%w: received %d bytes, declared %d", ErrSizeMismatch, info.Size(), expectedSize)
	}
	if expectedSHA == "" {
		return "", nil
	}
	select {
	case hashSlots <- struct{}{}:
		defer func() { <-hashSlots }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	sum, err := HashFile(ctx, tmpPath)
	if err != nil {
		return "", err
	}
	if sum != expectedSHA {
		return "", ErrChecksumMismatch
	}
	return sum, nil
}
