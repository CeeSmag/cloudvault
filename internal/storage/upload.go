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

const UploadTempPrefix = ".cv-upload-"

var (
	ValidUploadIDRegex  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	activeUploadIdleTTL = 24 * time.Hour
)

// uploadRegistry holds instance-scoped active resumable upload sessions so
// multiple Storage instances (including parallel tests) never share global state.
type uploadRegistry struct {
	mu     sync.RWMutex
	active map[string]*ActiveUpload
}

func (r *uploadRegistry) init() {
	r.mu.Lock()
	if r.active == nil {
		r.active = make(map[string]*ActiveUpload)
	}
	r.mu.Unlock()
}

func (r *uploadRegistry) ensureMapLocked() {
	if r.active == nil {
		r.active = make(map[string]*ActiveUpload)
	}
}

// ActiveUpload tracks an ongoing or interrupted upload spool session.
type ActiveUpload struct {
	UploadID string `json:"upload_id"`
	TmpPath  string `json:"tmp_path"`
	DestDir  string `json:"dest_dir"`
	Filename string `json:"filename"`
	// ParentID, FileID and TargetName are the target of a session that was
	// started with item IDs (`ops-by-id`): the folder to put the file in, or an
	// existing file to overwrite, and the name inside the folder. They are kept in
	// the sidecar and resolved again when the file is published, so a folder
	// renamed during the upload still gets the file. DestDir is empty then.
	ParentID     string    `json:"parent_id,omitempty"`
	FileID       string    `json:"file_id,omitempty"`
	TargetName   string    `json:"target_name,omitempty"`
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

// Target is the target of a session started with item IDs (see ParentID);
// the zero value for a session that names a path.
func (u *ActiveUpload) Target() UploadTarget {
	return UploadTarget{ParentID: u.ParentID, ID: u.FileID, Name: u.TargetName}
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
	fn := u.waitForCancel()
	if fn == nil {
		return atomic.LoadInt32(&u.InProgress) == 0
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

// uploadCancelGrace is how long TakeOver waits for a request that has just
// started a session to register its cancel function: the session is visible
// (and busy) a moment before the handler calls SetCancel.
var uploadCancelGrace = 250 * time.Millisecond

// waitForCancel returns the cancel function of the request holding the session.
// It is nil when the session is free or its holder does not register one within
// uploadCancelGrace.
func (u *ActiveUpload) waitForCancel() func() {
	deadline := time.Now().Add(uploadCancelGrace)
	for {
		u.cancelMu.Lock()
		fn := u.cancel
		u.cancelMu.Unlock()
		if fn != nil || atomic.LoadInt32(&u.InProgress) == 0 || time.Now().After(deadline) {
			return fn
		}
		time.Sleep(2 * time.Millisecond)
	}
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

const maxActiveUploads = 1024

func (s *Storage) validSpoolPath(p string) bool {
	if p == "" {
		return false
	}
	spoolDir := filepath.Clean(filepath.Join(s.rootDir, ".cache", "uploads"))
	clean := filepath.Clean(p)
	return clean != spoolDir && IsWithin(clean, spoolDir)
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
	if !s.validSpoolPath(u.TmpPath) {
		return nil, ErrInvalidPath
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
	if u, found := s.lookupActiveUpload(uploadID); found {
		return u
	}
	return s.recoverActiveUpload(uploadID)
}

func (s *Storage) lookupActiveUpload(uploadID string) (*ActiveUpload, bool) {
	s.uploads.mu.RLock()
	u, ok := s.uploads.active[uploadID]
	var expired bool
	var staleTmp string
	if ok {
		expired = time.Since(u.LastActivity) > activeUploadIdleTTL
		staleTmp = u.TmpPath
	}
	s.uploads.mu.RUnlock()
	if !ok {
		return nil, false
	}
	if expired {
		s.RemoveActiveUpload(uploadID)
		s.RemoveSpool(staleTmp)
		return nil, true
	}
	return u, true
}

func (s *Storage) recoverActiveUpload(uploadID string) *ActiveUpload {
	s.uploads.mu.Lock()
	s.uploads.ensureMapLocked()
	if u, ok := s.uploads.active[uploadID]; ok {
		expired := time.Since(u.LastActivity) > activeUploadIdleTTL
		staleTmp := u.TmpPath
		s.uploads.mu.Unlock()
		if expired {
			s.RemoveActiveUpload(uploadID)
			s.RemoveSpool(staleTmp)
			return nil
		}
		return u
	}
	recovered, err := s.LoadUploadMeta(uploadID)
	if err != nil || recovered == nil {
		s.uploads.mu.Unlock()
		return nil
	}
	if time.Since(recovered.LastActivity) > activeUploadIdleTTL {
		s.DeleteUploadMeta(uploadID)
		s.uploads.mu.Unlock()
		s.RemoveSpool(recovered.TmpPath)
		return nil
	}
	if s.reconcileSpool(recovered) {
		s.evictUploadsLocked(time.Now())
		s.uploads.active[recovered.UploadID] = recovered
		_ = s.SaveUploadMeta(recovered)
		s.uploads.mu.Unlock()
		return recovered
	}
	s.DeleteUploadMeta(uploadID)
	s.uploads.mu.Unlock()
	return nil
}

func (s *Storage) evictUploadsLocked(now time.Time) {
	if len(s.uploads.active) < maxActiveUploads {
		return
	}
	for id, u := range s.uploads.active {
		if now.Sub(u.LastActivity) > activeUploadIdleTTL {
			s.RemoveSpool(u.TmpPath)
			s.DeleteUploadMeta(id)
			delete(s.uploads.active, id)
		}
	}
}

// reconcileSpool makes the spool file of a session recovered from its sidecar
// agree with the sidecar. The sidecar is only written after the spool data it
// counts was flushed, so a longer spool holds a tail that may not have reached
// the disk before the crash: that tail is cut off and the client resends it.
// A spool shorter than the sidecar says has lost data, so the session is dropped
// and the client starts over. It reports whether the session is usable.
func (s *Storage) reconcileSpool(u *ActiveUpload) bool {
	if !s.validSpoolPath(u.TmpPath) {
		return false
	}
	fi, err := os.Stat(u.TmpPath)
	if err != nil {
		return false
	}
	switch {
	case fi.Size() == u.BytesRcvd:
		return true
	case fi.Size() > u.BytesRcvd:
		if err := os.Truncate(u.TmpPath, u.BytesRcvd); err != nil {
			s.RemoveSpool(u.TmpPath)
			return false
		}
		s.usageRemoved(fi.Size() - u.BytesRcvd)
		if err := SyncFile(u.TmpPath); err != nil {
			s.RemoveSpool(u.TmpPath)
			return false
		}
		return true
	default:
		s.RemoveSpool(u.TmpPath)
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
		s.uploads.mu.Lock()
		s.uploads.ensureMapLocked()
		old, ok := s.uploads.active[u.UploadID]
		if ok && old != u && atomic.LoadInt32(&old.InProgress) != 0 {
			// The lock is released first: the request being cancelled
			// checkpoints the session on its way out.
			s.uploads.mu.Unlock()
			if !old.TakeOver() {
				return ErrUploadInProgress
			}
			continue
		}
		if ok && old.TmpPath != u.TmpPath {
			s.RemoveSpool(old.TmpPath)
		}
		atomic.StoreInt32(&u.InProgress, 1)
		s.uploads.active[u.UploadID] = u
		err := s.SaveUploadMeta(u)
		s.uploads.mu.Unlock()
		return err
	}
}

// CheckpointUpload records that size bytes of the session's spool file have
// been flushed to disk. Callers sync the spool file first: the sidecar must
// never claim more than the disk holds.
func (s *Storage) CheckpointUpload(u *ActiveUpload, size int64) error {
	s.uploads.mu.Lock()
	defer s.uploads.mu.Unlock()
	u.BytesRcvd = size
	u.LastActivity = time.Now()
	return s.SaveUploadMeta(u)
}

func (s *Storage) RegisterActiveUpload(u *ActiveUpload) {
	if u == nil || u.UploadID == "" || !IsValidUploadID(u.UploadID) {
		return
	}
	s.uploads.mu.Lock()
	s.uploads.ensureMapLocked()
	s.evictUploadsLocked(time.Now())
	s.uploads.active[u.UploadID] = u
	_ = s.SaveUploadMeta(u)
	s.uploads.mu.Unlock()
}

func (s *Storage) RemoveActiveUpload(uploadID string) {
	if !IsValidUploadID(uploadID) {
		return
	}
	s.uploads.mu.Lock()
	delete(s.uploads.active, uploadID)
	s.DeleteUploadMeta(uploadID)
	s.uploads.mu.Unlock()
}

// ReapStaleUploadSpools removes idle expired active uploads (>24h) and orphaned spool files in .cache/uploads (>30m).
func (s *Storage) ReapStaleUploadSpools() {
	now := time.Now()
	s.reapExpiredActiveUploads(now)

	spoolDir, err := s.UploadSpoolDir()
	if err != nil {
		return
	}
	entries, err := os.ReadDir(spoolDir)
	if err != nil {
		return
	}
	claimedSpools := s.collectClaimedSpools(spoolDir, entries, now)
	s.reapOrphanSpoolFiles(spoolDir, entries, claimedSpools, now)
}

func (s *Storage) reapExpiredActiveUploads(now time.Time) {
	s.uploads.mu.Lock()
	for id, u := range s.uploads.active {
		if now.Sub(u.LastActivity) > activeUploadIdleTTL {
			s.RemoveSpool(u.TmpPath)
			s.DeleteUploadMeta(id)
			delete(s.uploads.active, id)
		}
	}
	s.uploads.mu.Unlock()
}

func (s *Storage) collectClaimedSpools(spoolDir string, entries []os.DirEntry, now time.Time) map[string]struct{} {
	claimed := make(map[string]struct{}, len(entries))
	s.uploads.mu.RLock()
	for _, u := range s.uploads.active {
		claimed[filepath.Base(u.TmpPath)] = struct{}{}
	}
	s.uploads.mu.RUnlock()

	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".meta.json") {
			continue
		}
		uploadID := strings.TrimSuffix(name, ".meta.json")
		meta, err := s.LoadUploadMeta(uploadID)
		if err != nil {
			if fi, sErr := entry.Info(); sErr == nil && now.Sub(fi.ModTime()) > activeUploadIdleTTL {
				_ = os.Remove(filepath.Join(spoolDir, name))
			}
			continue
		}
		if now.Sub(meta.LastActivity) > activeUploadIdleTTL {
			s.RemoveSpool(meta.TmpPath)
			s.DeleteUploadMeta(uploadID)
			continue
		}
		claimed[filepath.Base(meta.TmpPath)] = struct{}{}
	}
	return claimed
}

func (s *Storage) reapOrphanSpoolFiles(spoolDir string, entries []os.DirEntry, claimed map[string]struct{}, now time.Time) {
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasSuffix(name, ".meta.json") {
			continue
		}
		fi, err := entry.Info()
		if err != nil || now.Sub(fi.ModTime()) <= 30*time.Minute {
			continue
		}
		if _, ok := claimed[name]; !ok {
			s.RemoveSpool(filepath.Join(spoolDir, name))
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

// MoveUploadIntoPlace publishes a finished spool file as destFile. The data is
// flushed before the rename and the directory after it, so a crash leaves the
// upload either fully in place or not there at all, never empty or truncated.
//
// The spool's bytes were counted while they arrived, so moving them changes
// nothing in the storage folder's total; a file the upload replaces is taken
// off it.
//
// The new file carries the item ID of the file it replaces, else a new one. The
// ID is put on the spool file before it is flushed, so it is on disk before the
// file is visible under its name.
func (s *Storage) MoveUploadIntoPlace(tmpPath, destFile string) error {
	_, err := s.PlaceUpload(tmpPath, destFile)
	return err
}

// PlaceUpload is MoveUploadIntoPlace that also reports the IDs of the file it
// placed (empty while item IDs are off): the ID the operation itself put on the
// file, read under the namespace lock right after the row was written, so an
// answer built from it cannot name another item that took the name since.
func (s *Storage) PlaceUpload(tmpPath, destFile string) (ref ItemRef, err error) {
	ref, _, err = s.placeUpload(tmpPath, destFile, nil)
	return ref, err
}

// placeUpload is PlaceUpload. When pick is not nil it runs under the namespace
// lock and says where the file goes (an upload that named its target by ID);
// destFile is then only a guess, used to carry the ID of the file being
// replaced onto the spool before the lock is taken. It returns the final path.
func (s *Storage) placeUpload(tmpPath, destFile string, pick func() (string, error)) (ref ItemRef, final string, err error) {
	defer func() {
		if err != nil && destFile != "" {
			s.noteChurn(destFile) // a copy across file systems leaves its temp file here for a moment
		}
	}()
	id := s.uploadID(tmpPath, destFile)
	if err := SyncFile(tmpPath); err != nil {
		return ItemRef{}, "", err
	}
	if err := os.Chmod(tmpPath, 0644); err != nil {
		return ItemRef{}, "", fmt.Errorf("failed to set upload mode: %w", err)
	}
	ref, final, replaced, ok, err := s.tryPlaceUploadRename(tmpPath, destFile, id, pick)
	if ok || err != nil {
		if final != "" {
			destFile = final
		}
		return ref, final, err
	}
	return s.placeUploadEXDEV(tmpPath, final, id, replaced)
}

func (s *Storage) tryPlaceUploadRename(tmpPath, destFile, id string, pick func() (string, error)) (ref ItemRef, final string, replaced int64, done bool, err error) {
	s.nsMu.Lock()
	if pick != nil {
		picked, perr := pick()
		if perr != nil {
			s.nsMu.Unlock()
			return ItemRef{}, "", 0, true, perr
		}
		destFile = picked
	}
	if old, lerr := os.Lstat(destFile); lerr == nil && old.Mode().IsRegular() {
		replaced = old.Size()
	}
	if id, err = s.recheckUploadID(tmpPath, destFile, id); err != nil {
		s.nsMu.Unlock()
		return ItemRef{}, destFile, replaced, true, err
	}
	err = s.rename(tmpPath, destFile)
	if err == nil {
		s.usageRemoved(replaced)
		s.idxPlaceAs(destFile, id)
		ref = s.placedRef(destFile, id)
		s.nsMu.Unlock()
		return ref, destFile, replaced, true, syncRenameDirs(tmpPath, destFile)
	}
	s.nsMu.Unlock()
	if !errors.Is(err, syscall.EXDEV) {
		return ItemRef{}, destFile, replaced, true, err
	}
	return ItemRef{}, destFile, replaced, false, nil
}

func (s *Storage) placeUploadEXDEV(tmpPath, destFile, id string, replaced int64) (ref ItemRef, final string, err error) {
	src, err := os.Open(tmpPath)
	if err != nil {
		return ItemRef{}, "", err
	}
	defer src.Close()
	// Across file systems the upload is copied, so for a moment it is on the
	// disk twice; the copy must fit above the reserve.
	if fi, err := src.Stat(); err == nil {
		if left, err := s.diskLeft(); err != nil || fi.Size() > left-s.pendingBytes() {
			return ItemRef{}, "", ErrReserveExhausted
		}
	}

	out, err := os.CreateTemp(filepath.Dir(destFile), UploadTempPrefix+"*")
	if err != nil {
		return ItemRef{}, "", err
	}
	tmpCopy := out.Name()
	s.idxTagAs(tmpCopy, id)
	_, copyErr := io.Copy(out, src)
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
		s.nsMu.Lock()
		if id, copyErr = s.recheckUploadID(tmpCopy, destFile, id); copyErr == nil {
			if copyErr = s.rename(tmpCopy, destFile); copyErr == nil {
				s.idxPlaceAs(destFile, id)
				ref = s.placedRef(destFile, id)
			}
		}
		s.nsMu.Unlock()
	}
	if copyErr != nil {
		_ = os.Remove(tmpCopy)
		return ItemRef{}, "", copyErr
	}
	_ = os.Remove(tmpPath)
	s.usageRemoved(replaced)
	return ref, destFile, SyncDir(filepath.Dir(destFile))
}

// uploadID puts the item ID the upload will have on its spool file and returns
// it: the ID of the file at destFile when the upload replaces one, else a new
// one. "" when item IDs are off.
func (s *Storage) uploadID(tmpPath, destFile string) string {
	if s.ix() == nil {
		return ""
	}
	if old, err := os.Lstat(destFile); err == nil && old.Mode().IsRegular() {
		if id := s.idBefore(destFile); id != "" {
			s.idxTagAs(tmpPath, id)
			return id
		}
	}
	return s.idxTagFresh(tmpPath)
}

// recheckUploadID is called under the namespace lock just before the spool file
// is renamed over destFile, and returns the ID the new file will have. An ID is
// carried only from the file that is at the name NOW: when that file has another
// ID than the one the spool carries (it was renamed or replaced since uploadID
// looked) the spool takes that file's ID; when nothing is at the name any more
// (the file was trashed, deleted or moved away) and the ID the spool carries
// belongs to a row of the index, the spool gets a new ID. Either way the spool
// is re-tagged and flushed again.
func (s *Storage) recheckUploadID(tmpPath, destFile, id string) (string, error) {
	x := s.ix()
	if x == nil {
		return id, nil
	}
	want := id
	if old, err := os.Lstat(destFile); err == nil && old.Mode().IsRegular() {
		if now := s.idBefore(destFile); now != "" {
			want = now
		}
	} else if id != "" {
		if _, found, err := x.Get(id); err != nil || found {
			want = x.NewID()
		}
	}
	if want == id {
		return id, nil
	}
	s.idxTagAs(tmpPath, want)
	if err := SyncFile(tmpPath); err != nil {
		return id, err
	}
	return want, nil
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

// UploadTarget names where an upload goes by item ID (`ops-by-id`): the folder
// (ParentID) and the file name in it (Name, else the uploaded file's name), or
// an existing file to overwrite (ID).
type UploadTarget struct {
	ParentID string
	ID       string
	Name     string
}

// IsSet reports whether the target names anything.
func (t UploadTarget) IsSet() bool { return t.ParentID != "" || t.ID != "" }

// PlacedUpload is what PlaceUploadByTarget stored.
type PlacedUpload struct {
	ItemRef
	// Path is the file's path in the storage folder, Name its final name.
	Path string
	Name string
	// Replaced: the upload replaced a file that was at the name.
	Replaced bool
	// Skipped: conflict=skip and the name was taken; nothing was stored and the
	// spool file is still there.
	Skipped bool
}

// errUploadSkipped is conflict=skip found the name taken.
var errUploadSkipped = errors.New("upload skipped")

// PlaceUploadByTarget publishes a finished spool file at a target named by item
// ID. The folder (or file) is found, the If-Match and the conflict mode are
// applied and the file is renamed into place in one critical section under the
// namespace lock, so a folder renamed a moment ago cannot make the path stale.
// An ID that cannot be resolved (not_found, in_trash, id_stale, ...) fails the
// call with that error and leaves the spool file where it is.
func (s *Storage) PlaceUploadByTarget(tmpPath string, t UploadTarget, filename, conflict, ifMatch string) (PlacedUpload, error) {
	var name string
	var replaced bool
	pick := func() (string, error) {
		dir, n, err := s.uploadTargetLocked(t, filename)
		if err != nil {
			return "", err
		}
		if ifMatch != "" {
			if _, ok := MatchETag(ifMatch, filepath.Join(dir, n)); !ok {
				return "", ErrETagMismatch
			}
		}
		dest, final, ok := ResolveConflictFilename(dir, n, conflict)
		if !ok {
			return "", errUploadSkipped
		}
		name = final
		_, statErr := os.Lstat(dest)
		replaced = statErr == nil
		return dest, nil
	}
	// the path as it is now, only to carry the ID of the file being replaced
	var guess string
	if dir, n, err := s.uploadTargetOutsideLock(t, filename); err == nil {
		guess = filepath.Join(dir, n)
	}
	ref, final, err := s.placeUpload(tmpPath, guess, pick)
	if errors.Is(err, errUploadSkipped) {
		return PlacedUpload{Skipped: true}, nil
	}
	if err != nil {
		return PlacedUpload{}, err
	}
	return PlacedUpload{ItemRef: ref, Path: s.ToRelPath(final), Name: name, Replaced: replaced}, nil
}

// uploadTargetLocked resolves an upload target to a folder and a file name.
// The caller holds nsMu.
func (s *Storage) uploadTargetLocked(t UploadTarget, filename string) (dir, name string, err error) {
	if t.ID != "" {
		full, err := s.resolveLocked(ItemRefPath(t.ID))
		if err != nil {
			return "", "", err
		}
		if fi, err := os.Lstat(full); err != nil || !fi.Mode().IsRegular() {
			return "", "", ErrNotAFile
		}
		return filepath.Dir(full), filepath.Base(full), nil
	}
	dir, err = s.resolveLocked(ItemRefDest(t.ParentID, ""))
	if err != nil {
		return "", "", err
	}
	name = t.Name
	if name == "" {
		name = filename
	}
	if !ValidItemName(name) {
		return "", "", ErrInvalidPath
	}
	return dir, name, nil
}

func (s *Storage) uploadTargetOutsideLock(t UploadTarget, filename string) (dir, name string, err error) {
	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	return s.uploadTargetLocked(t, filename)
}

// CheckUploadTarget reports whether the target can be resolved right now (the
// folder or file exists, is not in the trash, and the index agrees with the
// disk), so that an upload can be refused before its data is received.
func (s *Storage) CheckUploadTarget(t UploadTarget, filename string) error {
	_, _, err := s.uploadTargetOutsideLock(t, filename)
	return err
}

// UploadTargetPath returns the path the target has right now, for the If-Match
// check that precedes the data of a resumed upload.
func (s *Storage) UploadTargetPath(t UploadTarget, filename string) (full string, err error) {
	dir, n, err := s.uploadTargetOutsideLock(t, filename)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, n), nil
}
