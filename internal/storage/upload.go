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
	InProgress   int32     `json:"-"`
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
	metaPath := uploadMetaPath(spoolDir, u.UploadID)
	tmpFile := metaPath + ".tmp"
	if err := os.WriteFile(tmpFile, data, 0644); err != nil {
		return err
	}
	return os.Rename(tmpFile, metaPath)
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
		if _, statErr := os.Stat(recovered.TmpPath); statErr == nil {
			s.RegisterActiveUpload(recovered)
			return recovered
		}
		s.DeleteUploadMeta(uploadID)
	}
	return nil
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

func (s *Storage) MoveUploadIntoPlace(tmpPath, destFile string, guard *ReserveGuard) error {
	err := os.Rename(tmpPath, destFile)
	if err == nil || !errors.Is(err, syscall.EXDEV) {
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
	return nil
}
