package storage

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// checksumAttr holds the SHA-256 recorded for a file together with the size
// and modification time it was computed for, so a changed file never reuses it.
const checksumAttr = "user.cloudvault.sha256"

// damagedAttr marks a file whose bytes no longer hash to its recorded SHA-256
// although its size and modification time are unchanged (silent damage). It
// holds the same size and mtime prefix as the record, the hash the damaged
// bytes gave and the Unix time it was found. Like the record it belongs to the
// file's inode, so replacing the file removes it, and the prefix makes it
// expire when the size or mtime changes.
const damagedAttr = "user.cloudvault.damaged"

// verifiedAttr holds when a read last confirmed that the file still hashes to
// its record: "<size and mtime prefix><unix seconds>". It is separate from the
// record on purpose: the record is read into a fixed-size expectation by older
// binaries, and a longer value would look like no record at all.
const verifiedAttr = "user.cloudvault.verified"

// ErrAcceptMismatch means the file does not hash to the value the caller asked
// to accept, so nothing was adopted.
var ErrAcceptMismatch = errors.New("the file does not hash to the checksum to accept")

// ErrFileChanged means the file changed while it was being read, so no verdict
// could be recorded.
var ErrFileChanged = errors.New("the file changed while it was being read")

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
	return hashReader(ctx, f)
}

func hashReader(ctx context.Context, r io.Reader) (string, error) {
	h := sha256.New()
	buf := make([]byte, 1<<20)
	if _, err := io.CopyBuffer(h, ctxReader{ctx: ctx, r: r}, buf); err != nil {
		return "", fmt.Errorf("failed to hash file: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func checksumRecord(info os.FileInfo, sum string) string {
	return fmt.Sprintf("v1:%d:%d:%s", info.Size(), info.ModTime().UnixNano(), sum)
}

// getAttr reads an extended attribute of the open file f. The value's size is
// asked for first, so a value longer than any fixed buffer is still read.
func getAttr(f *os.File, name string) ([]byte, bool) {
	fd := int(f.Fd())
	for range 2 { // the value may grow between the size query and the read
		n, err := unix.Fgetxattr(fd, name, nil)
		if err != nil || n <= 0 {
			return nil, false
		}
		buf := make([]byte, n)
		n, err = unix.Fgetxattr(fd, name, buf)
		if err == nil && n > 0 {
			return buf[:n], true
		}
		if !errors.Is(err, unix.ERANGE) {
			return nil, false
		}
	}
	return nil, false
}

// checksumState is what the attributes of one file say, for the file as it is
// now: the recorded hash (if valid) and the damage mark (if valid).
type checksumState struct {
	sum        string // recorded SHA-256; empty without a valid record
	damaged    bool
	damagedSum string // the hash the damaged bytes gave
	damagedAt  int64  // Unix seconds
	verifiedAt int64  // Unix seconds of the last read that confirmed the record
}

func readChecksumState(f *os.File, info os.FileInfo) checksumState {
	var st checksumState
	prefix := checksumRecord(info, "")
	if val, ok := getAttr(f, checksumAttr); ok && strings.HasPrefix(string(val), prefix) {
		if sum, err := NormalizeSHA256(strings.TrimPrefix(string(val), prefix)); err == nil {
			st.sum = sum
		}
	}
	// "<prefix><observed sha>:<unix seconds>"
	if val, ok := getAttr(f, damagedAttr); ok && st.sum != "" && strings.HasPrefix(string(val), prefix) {
		sum, at, found := strings.Cut(strings.TrimPrefix(string(val), prefix), ":")
		if norm, err := NormalizeSHA256(sum); err == nil && found {
			st.damaged, st.damagedSum = true, norm
			st.damagedAt, _ = strconv.ParseInt(at, 10, 64)
		}
	}
	if val, ok := getAttr(f, verifiedAttr); ok && st.sum != "" && strings.HasPrefix(string(val), prefix) {
		st.verifiedAt, _ = strconv.ParseInt(strings.TrimPrefix(string(val), prefix), 10, 64)
	}
	return st
}

func setVerified(f *os.File, info os.FileInfo, at time.Time) {
	_ = unix.Fsetxattr(int(f.Fd()), verifiedAttr, []byte(checksumRecord(info, "")+strconv.FormatInt(at.Unix(), 10)), 0)
}

func damagedRecord(info os.FileInfo, observed string, at time.Time) string {
	return checksumRecord(info, observed) + ":" + strconv.FormatInt(at.Unix(), 10)
}

func setRecord(f *os.File, info os.FileInfo, sum string) {
	_ = unix.Fsetxattr(int(f.Fd()), checksumAttr, []byte(checksumRecord(info, sum)), 0)
}

func clearDamaged(f *os.File) {
	_ = unix.Fremovexattr(int(f.Fd()), damagedAttr)
}

// ChecksumInfo is what is recorded about a file without reading it.
type ChecksumInfo struct {
	SHA256     string // empty when nothing valid is recorded
	Damaged    bool
	DamagedSum string // the hash the damaged bytes gave
	DamagedAt  int64  // Unix seconds
	VerifiedAt int64  // Unix seconds of the last read that confirmed the record; 0 = never
}

// RecordedChecksum returns what is recorded for the file as it is now. It
// never reads the file's content.
func RecordedChecksum(fullPath string, info os.FileInfo) ChecksumInfo {
	f, err := os.Open(fullPath)
	if err != nil {
		return ChecksumInfo{}
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !os.SameFile(fi, info) {
		return ChecksumInfo{}
	}
	st := readChecksumState(f, info)
	return ChecksumInfo{SHA256: st.sum, Damaged: st.damaged, DamagedSum: st.damagedSum, DamagedAt: st.damagedAt, VerifiedAt: st.verifiedAt}
}

// CachedSHA256 returns the recorded SHA-256 of the file when it is still valid
// for the file's current size and modification time. It never reads the file.
func CachedSHA256(fullPath string, info os.FileInfo) (string, bool) {
	rec := RecordedChecksum(fullPath, info)
	return rec.SHA256, rec.SHA256 != ""
}

// RecordSHA256 stores sum as the checksum of the file as it is now. Filesystems
// without extended attributes simply do not cache.
func RecordSHA256(fullPath, sum string) {
	f, err := os.Open(fullPath)
	if err != nil {
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	setRecord(f, info, sum)
}

// CheckOptions says what CheckFile may do.
type CheckOptions struct {
	// Refresh reads the file again even though a valid record exists.
	Refresh bool
	// Accept (with Refresh) adopts the hash of the bytes on disk as the new
	// record and clears the damage mark.
	Accept bool
	// Expect, with Accept, is the hash the caller means to keep: when the
	// file hashes to anything else nothing is adopted (ErrAcceptMismatch).
	Expect string
}

// ChecksumResult is the outcome of CheckFile.
type ChecksumResult struct {
	SHA256 string // the recorded hash, or the hash of the bytes on disk after a read
	Cached bool   // answered from the record without reading the file
	// Changed: the bytes on disk hash differently than the record, though size
	// and mtime are unchanged. Previous is then the recorded hash, which stays.
	Changed      bool
	Previous     string // the hash that was recorded and differs from SHA256
	Damaged      bool   // the file carries a damage mark
	NewlyDamaged bool   // the mark was written by this call
	DamagedSum   string
	DamagedAt    int64
	Accepted     bool
}

// CheckFile returns the SHA-256 of the file at fullPath.
//
//   - Without Refresh a valid record is returned as it is (Cached), together
//     with any damage mark; the file is not read.
//   - With Refresh the file is read. If it hashes like the record all is well
//     (a stale mark is cleared). If it hashes differently while its size and
//     mtime are unchanged, the record is NOT overwritten: the file is marked
//     damaged and the result says Changed, with the recorded hash as Previous.
//   - With Refresh and Accept the hash of the bytes on disk replaces the
//     record and the mark is cleared.
//
// A file with no valid record is hashed and the result recorded.
func CheckFile(ctx context.Context, fullPath string, opts CheckOptions) (ChecksumResult, error) {
	f, err := os.Open(fullPath)
	if err != nil {
		return ChecksumResult{}, fmt.Errorf("failed to open file: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ChecksumResult{}, fmt.Errorf("failed to stat file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return ChecksumResult{}, ErrNotAFile
	}
	st := readChecksumState(f, info)

	if st.sum != "" && !opts.Refresh && !opts.Accept {
		return ChecksumResult{SHA256: st.sum, Cached: true, Damaged: st.damaged,
			DamagedSum: st.damagedSum, DamagedAt: st.damagedAt}, nil
	}

	select {
	case hashSlots <- struct{}{}:
		defer func() { <-hashSlots }()
	case <-ctx.Done():
		return ChecksumResult{}, ctx.Err()
	}
	sum, err := hashReader(ctx, io.NewSectionReader(f, 0, info.Size()))
	if err != nil {
		return ChecksumResult{}, err
	}
	// The verdict only counts when the file did not change while it was read.
	after, statErr := os.Stat(fullPath)
	stable := statErr == nil && os.SameFile(after, info) &&
		after.Size() == info.Size() && after.ModTime().Equal(info.ModTime())

	res := ChecksumResult{SHA256: sum}
	switch {
	case opts.Accept:
		if opts.Expect != "" && sum != opts.Expect {
			return ChecksumResult{}, ErrAcceptMismatch
		}
		if !stable {
			return ChecksumResult{}, ErrFileChanged
		}
		if st.sum != "" && st.sum != sum {
			res.Changed, res.Previous = true, st.sum
		}
		setRecord(f, info, sum)
		clearDamaged(f)
		setVerified(f, info, time.Now())
		res.Accepted = true
	case st.sum == "":
		if stable {
			setRecord(f, info, sum)
			clearDamaged(f)
		}
	case sum == st.sum:
		if stable {
			if st.damaged {
				clearDamaged(f) // the good bytes are back
			}
			setVerified(f, info, time.Now())
		}
	case !stable:
		// The file changed while it was read: no verdict either way.
	case st.damaged && st.damagedSum == sum:
		// Already marked with these very bytes: keep the time it was found.
		res.Changed, res.Previous, res.Damaged = true, st.sum, true
		res.DamagedSum, res.DamagedAt = sum, st.damagedAt
	default:
		// Damage: other bytes under the same size and mtime. Keep the record.
		now := time.Now()
		res.Changed, res.Previous, res.Damaged, res.NewlyDamaged = true, st.sum, true, true
		res.DamagedSum, res.DamagedAt = sum, now.Unix()
		_ = unix.Fsetxattr(int(f.Fd()), damagedAttr, []byte(damagedRecord(info, sum, now)), 0)
	}
	return res, nil
}

// FileSHA256 returns the SHA-256 of the file at fullPath. A valid recorded
// checksum is returned without reading the file (cached is true) unless
// refresh asks for the file to be read again. See CheckFile for what a refresh
// does when the bytes no longer match the record.
func FileSHA256(ctx context.Context, fullPath string, refresh bool) (sum string, cached bool, err error) {
	res, err := CheckFile(ctx, fullPath, CheckOptions{Refresh: refresh})
	if err != nil {
		return "", false, err
	}
	return res.SHA256, res.Cached, nil
}

// CarryChecksum re-stamps the checksum record and damage mark of the file at
// fullPath after its modification time was changed in place (old describes the
// file before, now after). Changing the time does not change the content, so
// what was recorded about it still holds; without this the record would expire
// and the next hash would bless damaged bytes.
func CarryChecksum(fullPath string, old, now os.FileInfo) {
	f, err := os.Open(fullPath)
	if err != nil {
		return
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !os.SameFile(fi, now) || !now.Mode().IsRegular() {
		return
	}
	st := readChecksumState(f, old)
	if st.sum == "" {
		return
	}
	setRecord(f, now, st.sum)
	if st.verifiedAt > 0 {
		setVerified(f, now, time.Unix(st.verifiedAt, 0))
	}
	if st.damaged {
		_ = unix.Fsetxattr(int(f.Fd()), damagedAttr,
			[]byte(damagedRecord(now, st.damagedSum, time.Unix(st.damagedAt, 0))), 0)
	}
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
