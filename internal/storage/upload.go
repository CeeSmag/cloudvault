package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	UploadTempPrefix     = ".cv-upload-"
	reserveGuardInterval = 64 << 20
)

var (
	ValidUploadIDRegex  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	activeUploadsMu     sync.RWMutex
	activeUploads       = make(map[string]*ActiveUpload)
	activeUploadIdleTTL = 24 * time.Hour
)

// ActiveUpload tracks an ongoing or interrupted upload spool session.
type ActiveUpload struct {
	UploadID     string    `json:"upload_id"`
	TmpPath      string    `json:"tmp_path"`
	DestDir      string    `json:"dest_dir"`
	Filename     string    `json:"filename"`
	CreatedAt    time.Time `json:"created_at"`
	LastActivity time.Time `json:"last_activity"`
	BytesRcvd    int64     `json:"bytes_rcvd"`
	IfMatch      string    `json:"if_match,omitempty"`
	Mtimes       []string  `json:"mtimes,omitempty"`
	Conflict     string    `json:"conflict,omitempty"`
	// ExpectedSize and ExpectedSHA256 are what the client declared for the
	// finished file. Zero and empty mean it declared nothing.
	ExpectedSize   int64  `json:"expected_size,omitempty"`
	ExpectedSHA256 string `json:"expected_sha256,omitempty"`
	InProgress     int32  `json:"-"`

	// cancel stops the request that holds the session (see SetCancel).
	cancelMu sync.Mutex
	cancel   func()
}

// uploadHandoverWait is how long a new request for a busy session waits for
// the request it cancelled to let go of it.
var uploadHandoverWait = 5 * time.Second

// SetCancel registers what stops the request that is writing the session, for
// instance by ending its read of the request body. A new request for the same
// upload ID calls it, so a handler whose client has already given up does not
// keep the session busy until the dead connection times out.
func (u *ActiveUpload) SetCancel(fn func()) {
	u.cancelMu.Lock()
	u.cancel = fn
	u.cancelMu.Unlock()
}

// ClearCancel forgets the function set by SetCancel.
func (u *ActiveUpload) ClearCancel() { u.SetCancel(nil) }

// TakeOver cancels the request that holds the session and waits until it has
// let go. It reports false when the holder cannot be cancelled or does not
// stop within uploadHandoverWait.
func (u *ActiveUpload) TakeOver() bool {
	u.cancelMu.Lock()
	fn := u.cancel
	u.cancelMu.Unlock()
	if fn == nil {
		return false
	}
	fn()
	deadline := time.Now().Add(uploadHandoverWait)
	for atomic.LoadInt32(&u.InProgress) != 0 {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
	return true
}

// Acquire marks the session as being written. A session another request is
// still writing is taken from it: that request is cancelled and, once it has
// stopped, the caller gets the session. It reports false when that fails.
func (u *ActiveUpload) Acquire() bool {
	for range 2 {
		if atomic.CompareAndSwapInt32(&u.InProgress, 0, 1) {
			return true
		}
		if !u.TakeOver() {
			return false
		}
	}
	return false
}

func IsValidUploadID(id string) bool {
	return ValidUploadIDRegex.MatchString(id)
}

func (s *Storage) UploadSpoolDir() (string, error) {
	dir := filepath.Join(s.rootDir, ".cache", "uploads")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	return dir, nil
}

func uploadMetaPath(spoolDir, uploadID string) string {
	return filepath.Join(spoolDir, uploadID+".meta.json")
}

func (s *Storage) SaveUploadMeta(u *ActiveUpload) error {
	if u == nil || u.UploadID == "" || !IsValidUploadID(u.UploadID) {
		return nil
	}
	spoolDir, err := s.UploadSpoolDir()
	if err != nil {
		return err
	}
	data, err := json.Marshal(u)
	if err != nil {
		return err
	}
	return WriteFileAtomic(uploadMetaPath(spoolDir, u.UploadID), data, 0644)
}

func (s *Storage) LoadUploadMeta(uploadID string) (*ActiveUpload, error) {
	if !IsValidUploadID(uploadID) {
		return nil, ErrInvalidUploadID
	}
	spoolDir, err := s.UploadSpoolDir()
	if err != nil {
		return nil, err
	}
	metaPath := uploadMetaPath(spoolDir, uploadID)
	data, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, err
	}
	var u ActiveUpload
	if err := json.Unmarshal(data, &u); err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Storage) DeleteUploadMeta(uploadID string) {
	if !IsValidUploadID(uploadID) {
		return
	}
	if spoolDir, err := s.UploadSpoolDir(); err == nil {
		_ = os.Remove(uploadMetaPath(spoolDir, uploadID))
		_ = os.Remove(uploadMetaPath(spoolDir, uploadID) + ".tmp")
	}
}

func (s *Storage) GetActiveUpload(uploadID string) *ActiveUpload {
	if !IsValidUploadID(uploadID) {
		return nil
	}
	activeUploadsMu.RLock()
	u, ok := activeUploads[uploadID]
	activeUploadsMu.RUnlock()
	if ok {
		if time.Since(u.LastActivity) > activeUploadIdleTTL {
			s.RemoveActiveUpload(uploadID)
			_ = os.Remove(u.TmpPath)
			return nil
		}
		return u
	}

	// Try recovering from sidecar file
	if recovered, err := s.LoadUploadMeta(uploadID); err == nil && recovered != nil {
		if time.Since(recovered.LastActivity) > activeUploadIdleTTL {
			s.DeleteUploadMeta(uploadID)
			_ = os.Remove(recovered.TmpPath)
			return nil
		}
		if s.reconcileSpool(recovered) {
			s.RegisterActiveUpload(recovered)
			return recovered
		}
		s.DeleteUploadMeta(uploadID)
	}
	return nil
}

// reconcileSpool makes the spool file of a session recovered from its sidecar
// agree with the sidecar. The sidecar is only written after the spool data it
// counts was flushed, so a longer spool holds a tail that may not have reached
// the disk before the crash: that tail is cut off and the client resends it.
// A spool shorter than the sidecar says has lost data, so the session is dropped
// and the client starts over. It reports whether the session is usable.
func (s *Storage) reconcileSpool(u *ActiveUpload) bool {
	fi, err := os.Stat(u.TmpPath)
	if err != nil {
		return false
	}
	switch {
	case fi.Size() == u.BytesRcvd:
		return true
	case fi.Size() > u.BytesRcvd:
		if err := os.Truncate(u.TmpPath, u.BytesRcvd); err != nil {
			_ = os.Remove(u.TmpPath)
			return false
		}
		if err := SyncFile(u.TmpPath); err != nil {
			_ = os.Remove(u.TmpPath)
			return false
		}
		return true
	default:
		_ = os.Remove(u.TmpPath)
		return false
	}
}

// StartUpload registers u as the session for its upload ID and takes it for
// the caller (InProgress is set). A session left idle by an interrupted attempt
// is replaced and its spool file deleted. One that is still being written is
// taken over when its request can be cancelled (SetCancel); otherwise this
// fails with ErrUploadInProgress.
func (s *Storage) StartUpload(u *ActiveUpload) error {
	if u == nil || !IsValidUploadID(u.UploadID) {
		return ErrInvalidUploadID
	}
	// Loads a session that only exists as a sidecar into memory first.
	_ = s.GetActiveUpload(u.UploadID)

	for {
		activeUploadsMu.Lock()
		old, ok := activeUploads[u.UploadID]
		if ok && old != u && atomic.LoadInt32(&old.InProgress) != 0 {
			// The lock is released first: the request being cancelled
			// checkpoints the session on its way out.
			activeUploadsMu.Unlock()
			if !old.TakeOver() {
				return ErrUploadInProgress
			}
			continue
		}
		if ok && old.TmpPath != u.TmpPath {
			_ = os.Remove(old.TmpPath)
		}
		atomic.StoreInt32(&u.InProgress, 1)
		activeUploads[u.UploadID] = u
		err := s.SaveUploadMeta(u)
		activeUploadsMu.Unlock()
		return err
	}
}

// CheckpointUpload records that size bytes of the session's spool file have
// been flushed to disk. Callers sync the spool file first: the sidecar must
// never claim more than the disk holds.
func (s *Storage) CheckpointUpload(u *ActiveUpload, size int64) error {
	activeUploadsMu.Lock()
	defer activeUploadsMu.Unlock()
	u.BytesRcvd = size
	u.LastActivity = time.Now()
	return s.SaveUploadMeta(u)
}

func (s *Storage) RegisterActiveUpload(u *ActiveUpload) {
	if u == nil || u.UploadID == "" || !IsValidUploadID(u.UploadID) {
		return
	}
	activeUploadsMu.Lock()
	activeUploads[u.UploadID] = u
	_ = s.SaveUploadMeta(u)
	activeUploadsMu.Unlock()
}

func (s *Storage) RemoveActiveUpload(uploadID string) {
	if !IsValidUploadID(uploadID) {
		return
	}
	activeUploadsMu.Lock()
	delete(activeUploads, uploadID)
	s.DeleteUploadMeta(uploadID)
	activeUploadsMu.Unlock()
}

// ReapStaleUploadSpools removes idle expired active uploads (>24h) and orphaned spool files in .cache/uploads (>30m).
func (s *Storage) ReapStaleUploadSpools() {
	now := time.Now()

	// 1. In-memory active uploads cleanup
	activeUploadsMu.Lock()
	for id, u := range activeUploads {
		if now.Sub(u.LastActivity) > activeUploadIdleTTL {
			_ = os.Remove(u.TmpPath)
			s.DeleteUploadMeta(id)
			delete(activeUploads, id)
		}
	}
	activeUploadsMu.Unlock()

	// 2. Orphaned spool files in .cache/uploads (>30m and unclaimed)
	spoolDir, err := s.UploadSpoolDir()
	if err != nil {
		return
	}
	entries, err := os.ReadDir(spoolDir)
	if err != nil {
		return
	}

	for _, entry := range entries {
		name := entry.Name()
		if strings.HasSuffix(name, ".meta.json") {
			continue
		}
		fi, err := entry.Info()
		if err != nil {
			continue
		}
		if now.Sub(fi.ModTime()) <= 30*time.Minute {
			continue
		}

		claimed := false
		activeUploadsMu.RLock()
		for _, u := range activeUploads {
			if filepath.Base(u.TmpPath) == name {
				claimed = true
				break
			}
		}
		activeUploadsMu.RUnlock()

		if !claimed {
			_ = os.Remove(filepath.Join(spoolDir, name))
		}
	}
}

// DiskUsage reports filesystem total and available bytes. Package variable for testing mocks.
var DiskUsage = func(path string) (total, avail uint64, err error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, 0, err
	}
	return stat.Blocks * uint64(stat.Bsize), stat.Bavail * uint64(stat.Bsize), nil
}

func clampUint64(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

func (s *Storage) ReserveBytes() int64 {
	if s.diskReserveMB <= 0 {
		return 0
	}
	return s.diskReserveMB * 1024 * 1024
}

func (s *Storage) UploadAvailableBytes() int64 {
	_, avail, err := DiskUsage(s.rootDir)
	if err != nil {
		return -1
	}
	free := clampUint64(avail)
	reserve := s.ReserveBytes()
	if free <= reserve {
		return 0
	}
	return free - reserve
}

func (s *Storage) ConfiguredUploadBytes() int64 {
	if s.maxUploadMB <= 0 {
		return 0
	}
	return s.maxUploadMB * 1024 * 1024
}

func (s *Storage) UploadLimit() (effective, available int64) {
	available = s.UploadAvailableBytes()
	configured := s.ConfiguredUploadBytes()
	if configured <= 0 {
		return available, available
	}
	if available >= 0 && available < configured {
		return available, available
	}
	return configured, available
}

func describeMB(mb int64) string {
	if mb%1024 == 0 {
		return fmt.Sprintf("%d GB", mb/1024)
	}
	return fmt.Sprintf("%d MB", mb)
}

func (s *Storage) DescribeReserve() string {
	if s.diskReserveMB <= 0 {
		return "none"
	}
	return describeMB(s.diskReserveMB)
}

func (s *Storage) DescribeUploadLimit() string {
	eff, avail := s.UploadLimit()
	if eff < 0 {
		return "unlimited"
	}
	cfg := s.ConfiguredUploadBytes()
	if cfg > 0 && avail >= 0 && avail < cfg {
		return fmt.Sprintf("%s (limited by free space: %s left)", describeMB(eff/(1024*1024)), describeMB(avail/(1024*1024)))
	}
	if s.maxUploadMB <= 0 {
		return fmt.Sprintf("%s (limited by free space)", describeMB(eff/(1024*1024)))
	}
	return describeMB(s.maxUploadMB)
}

// ReserveGuard monitors written bytes during upload to prevent reserve exhaustion.
type ReserveGuard struct {
	storage    *Storage
	written    int64
	nextCheck  int64
	freeBefore int64
}

func (s *Storage) NewReserveGuard() *ReserveGuard {
	free := s.UploadAvailableBytes()
	return &ReserveGuard{
		storage:    s,
		nextCheck:  reserveGuardInterval,
		freeBefore: free,
	}
}

func (g *ReserveGuard) Track(n int) error {
	if g == nil || g.storage == nil {
		return nil
	}
	g.written += int64(n)
	if g.freeBefore >= 0 && g.written > g.freeBefore {
		return ErrReserveExhausted
	}
	if g.written < g.nextCheck {
		return nil
	}
	g.nextCheck = g.written + reserveGuardInterval
	free := g.storage.UploadAvailableBytes()
	if free == 0 {
		return ErrReserveExhausted
	}
	g.freeBefore = g.written + free
	return nil
}

type GuardedWriter struct {
	W io.Writer
	G *ReserveGuard
}

func (gw GuardedWriter) Write(p []byte) (int, error) {
	n, err := gw.W.Write(p)
	if err != nil {
		return n, err
	}
	if trackErr := gw.G.Track(n); trackErr != nil {
		return n, trackErr
	}
	return n, nil
}

// MoveUploadIntoPlace publishes a finished spool file as destFile. The data is
// flushed before the rename and the directory after it, so a crash leaves the
// upload either fully in place or not there at all, never empty or truncated.
func (s *Storage) MoveUploadIntoPlace(tmpPath, destFile string, guard *ReserveGuard) error {
	if err := SyncFile(tmpPath); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0644); err != nil {
		return fmt.Errorf("failed to set upload mode: %w", err)
	}
	err := os.Rename(tmpPath, destFile)
	if err == nil {
		return syncRenameDirs(tmpPath, destFile)
	}
	if !errors.Is(err, syscall.EXDEV) {
		return err
	}

	src, err := os.Open(tmpPath)
	if err != nil {
		return err
	}
	defer src.Close()

	out, err := os.CreateTemp(filepath.Dir(destFile), UploadTempPrefix+"*")
	if err != nil {
		return err
	}
	tmpCopy := out.Name()
	_, copyErr := io.Copy(GuardedWriter{W: out, G: guard}, src)
	if copyErr == nil {
		copyErr = out.Sync()
	}
	closeErr := out.Close()
	if copyErr == nil {
		copyErr = closeErr
	}
	if copyErr == nil {
		copyErr = os.Chmod(tmpCopy, 0644)
	}
	if copyErr == nil {
		copyErr = os.Rename(tmpCopy, destFile)
	}
	if copyErr != nil {
		_ = os.Remove(tmpCopy)
		return copyErr
	}
	_ = os.Remove(tmpPath)
	return SyncDir(filepath.Dir(destFile))
}

// syncRenameDirs flushes the directories a rename touched.
func syncRenameDirs(from, to string) error {
	if err := SyncDir(filepath.Dir(to)); err != nil {
		return err
	}
	if filepath.Dir(from) != filepath.Dir(to) {
		return SyncDir(filepath.Dir(from))
	}
	return nil
}
