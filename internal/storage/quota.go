package storage

// Storage space.
//
// Two things bound what CloudVault stores:
//
//   - the disk: its free space minus the reserve (disk_reserve_mb), which is
//     never filled so a full storage folder cannot take the machine down;
//   - the storage limit (storage_limit_mb, 0 = none, "Max Storage"): what the
//     storage folder may hold, counting its files, its trash and the uploads
//     still arriving.
//
// Room is the smaller of the two. A write first reserves the bytes it will
// add (Reserve), so two uploads cannot both be promised the last free
// gigabyte, then reports what it wrote (Track) and gives back what it did not
// use (Release). There is no limit on the size of a single file: only the
// room is checked.
//
// What the folder holds is measured by a walk, which is slow on a big folder,
// so it is kept as a running total: every byte a write adds is counted at
// once, and a removal the server knows the size of is taken off at once.
// Other removals (deleting, emptying the trash) ask for a new walk, and a
// walk also runs every few minutes to catch files changed outside
// CloudVault. Until the first walk has finished only the disk is enforced.
//
// Every uncertainty errs on the side of counting too much: a total that is a
// little high refuses a write a moment early, one that is low would let the
// folder outgrow its limit.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ErrStorageFull is a write that does not fit under the storage limit.
var ErrStorageFull = errors.New("storage limit reached")

// ErrDiskUnreadable is a write refused because the free space of the disk
// cannot be read (the disk was unmounted, for instance). It is also an
// ErrReserveExhausted: without knowing the free space the reserve cannot be
// protected.
var ErrDiskUnreadable = fmt.Errorf("the free space of the storage disk cannot be read: %w", ErrReserveExhausted)

const (
	// diskCheckInterval is how much an upload may write between two looks
	// at the disk's free space, which other programs may be filling too.
	diskCheckInterval = 64 << 20
	// usageRewalkInterval is how often the folder is measured again.
	usageRewalkInterval = 10 * time.Minute
	// usageSettle is how long the worker waits after a removal before it
	// measures, so a burst of deletions costs one walk.
	usageSettle = 2 * time.Second
)

// usage is the running total of what the storage folder holds.
type usage struct {
	base     atomic.Int64 // what the last walk found, minus delta at its start
	delta    atomic.Int64 // bytes added minus bytes removed since the server started
	measured atomic.Bool  // a walk has finished

	mu      sync.Mutex // the room check and pending change together
	pending int64      // reserved by writes in progress, not written yet

	walkMu sync.Mutex    // one walk at a time
	dirty  chan struct{} // asks the worker for a walk
}

// SetQuotaLimits updates the storage limit and disk reserve live without restart.
func (s *Storage) SetQuotaLimits(limitMB, reserveMB int64) {
	s.storageLimitMB.Store(limitMB)
	s.diskReserveMB.Store(reserveMB)
}

// limitBytes is the storage limit in bytes, 0 for none.
func (s *Storage) limitBytes() int64 {
	mb := s.storageLimitMB.Load()
	if mb <= 0 {
		return 0
	}
	return mb << 20
}

// LimitBytes is the storage limit in bytes, 0 for Max Storage.
func (s *Storage) LimitBytes() int64 { return s.limitBytes() }

// ReserveBytes is the free disk space that is never used.
func (s *Storage) ReserveBytes() int64 {
	mb := s.diskReserveMB.Load()
	if mb <= 0 {
		return 0
	}
	return mb << 20
}

// DescribeReserve is the reserve for a log line, e.g. "1 GB".
func (s *Storage) DescribeReserve() string {
	mb := s.diskReserveMB.Load()
	if mb <= 0 {
		return "none"
	}
	return describeMB(mb)
}

// DescribeLimit is the storage limit for a log line.
func (s *Storage) DescribeLimit() string {
	mb := s.storageLimitMB.Load()
	if mb <= 0 {
		return "Max Storage (free disk space minus the reserve)"
	}
	return describeMB(mb)
}

func describeMB(mb int64) string {
	if mb%1024 == 0 {
		return fmt.Sprintf("%d GB", mb/1024)
	}
	return fmt.Sprintf("%d MB", mb)
}

// diskLeft is the free disk space above the reserve, which may be negative.
func (s *Storage) diskLeft() (int64, error) {
	_, avail, err := DiskUsage(s.rootDir)
	if err != nil {
		return 0, ErrDiskUnreadable
	}
	return clampUint64(avail) - s.ReserveBytes(), nil
}

// UsedBytes is what the storage folder holds as counted for the limit (files,
// trash and uploads arriving), and false until the first walk has finished.
func (s *Storage) UsedBytes() (int64, bool) {
	if !s.use.measured.Load() {
		return 0, false
	}
	return max(s.use.base.Load()+s.use.delta.Load(), 0), true
}

func (s *Storage) pendingBytes() int64 {
	s.use.mu.Lock()
	defer s.use.mu.Unlock()
	return s.use.pending
}

// roomWithDiskLocked computes the room left for new bytes using a pre-fetched
// diskLeft value. The caller holds use.mu.
func (s *Storage) roomWithDiskLocked(disk int64) (int64, error) {
	left, why := disk-s.use.pending, ErrReserveExhausted
	if limit := s.limitBytes(); limit > 0 {
		if used, ok := s.UsedBytes(); ok {
			if capLeft := limit - used - s.use.pending; capLeft < left {
				left, why = capLeft, ErrStorageFull
			}
		}
	}
	return left, why
}

// Room is how many more bytes can be stored right now (0 when none), and the
// error a write gets when it does not fit: ErrStorageFull when the storage
// limit is what is short, ErrReserveExhausted when the disk is.
func (s *Storage) Room() (int64, error) {
	disk, err := s.diskLeft()
	if err != nil {
		return 0, err
	}
	s.use.mu.Lock()
	left, why := s.roomWithDiskLocked(disk)
	s.use.mu.Unlock()
	return max(left, 0), why
}

// CacheRoom is the room left for the server's own temporary files (video
// segments, thumbnails): the free disk space above the reserve, minus what
// writes in progress have set aside. Those files do not count toward the
// storage limit, but they must not eat into the reserve. An unreadable disk
// has no room.
func (s *Storage) CacheRoom() int64 {
	disk, err := s.diskLeft()
	if err != nil {
		return 0
	}
	s.use.mu.Lock()
	pending := s.use.pending
	s.use.mu.Unlock()
	return max(disk-pending, 0)
}

// Reservation is room set aside for one write. It also checks the write as
// it goes (Track) and must be released when the write is done.
type Reservation struct {
	s         *Storage
	left      int64 // reserved and not written yet
	written   int64
	nextCheck int64
}

// Reserve sets n bytes aside for a write, or fails with ErrStorageFull or
// ErrReserveExhausted when they do not fit. n = 0 is a write of unknown size:
// it only needs some room to start, and Track checks it as it goes.
func (s *Storage) Reserve(n int64) (*Reservation, error) {
	n = max(n, 0)
	disk, err := s.diskLeft()
	if err != nil {
		return nil, err
	}
	s.use.mu.Lock()
	defer s.use.mu.Unlock()
	left, why := s.roomWithDiskLocked(disk)
	if n > left || left <= 0 {
		return nil, why
	}
	s.use.pending += n
	return &Reservation{s: s, left: n, nextCheck: diskCheckInterval}, nil
}

// Track counts n bytes the write has just stored. Bytes beyond the
// reservation are checked against the room, and the disk is looked at again
// every diskCheckInterval bytes. A nil Reservation tracks nothing.
func (r *Reservation) Track(n int) error {
	return r.TrackBytes(int64(n))
}

// TrackBytes counts n bytes the write has just stored (int64 variant for
// kernel copy_file_range / reflink operations).
func (r *Reservation) TrackBytes(nn int64) error {
	if r == nil || r.s == nil || nn <= 0 {
		return nil
	}
	s := r.s
	r.written += nn
	s.use.delta.Add(nn)

	s.use.mu.Lock()
	take := min(nn, r.left)
	r.left -= take
	s.use.pending -= take
	overReserved := nn > take
	pending := s.use.pending
	s.use.mu.Unlock()

	if overReserved {
		// More than was reserved: the bytes are already counted, so any
		// room left below zero means they did not fit.
		if limit := s.limitBytes(); limit > 0 {
			if used, ok := s.UsedBytes(); ok && limit-used-pending < 0 {
				return ErrStorageFull
			}
		}
		disk, err := s.diskLeft()
		if err != nil {
			return err
		}
		if disk-pending < 0 {
			return ErrReserveExhausted
		}
	}

	if r.written >= r.nextCheck {
		r.nextCheck = r.written + diskCheckInterval
		if left, err := s.diskLeft(); err != nil {
			return err
		} else if left <= 0 {
			return ErrReserveExhausted
		}
	}
	return nil
}

// Release gives back what the write did not use. It may be called more than
// once.
func (r *Reservation) Release() {
	if r == nil || r.s == nil {
		return
	}
	r.s.use.mu.Lock()
	r.s.use.pending -= r.left
	r.left = 0
	r.s.use.mu.Unlock()
}

// GuardedWriter writes to W and counts what it wrote on G.
type GuardedWriter struct {
	W io.Writer
	G *Reservation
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

// usageAdded counts bytes a write stored without a reservation's Track.
func (s *Storage) usageAdded(n int64) {
	if n > 0 {
		s.use.delta.Add(n)
	}
}

// usageRemoved takes bytes the server removed off the total.
func (s *Storage) usageRemoved(n int64) {
	if n > 0 {
		s.use.delta.Add(-n)
	}
}

// RemoveSpool deletes an upload spool file and takes it off the total.
func (s *Storage) RemoveSpool(path string) {
	fi, err := os.Lstat(path)
	if err != nil {
		return
	}
	if os.Remove(path) == nil && fi.Mode().IsRegular() {
		s.usageRemoved(fi.Size())
	}
}

// UsageChanged says files went away without the server knowing their size;
// the usage worker measures the folder again shortly.
func (s *Storage) UsageChanged() {
	select {
	case s.use.dirty <- struct{}{}:
	default:
	}
}

// RefreshUsage measures what the storage folder holds now. Bytes written
// while it walks are kept: a file the walk saw and that was also counted as
// it arrived is counted twice until the next walk, which is the safe side.
func (s *Storage) RefreshUsage() int64 {
	s.use.walkMu.Lock()
	defer s.use.walkMu.Unlock()
	start := s.use.delta.Load()
	walked := s.measureFolder()
	s.use.base.Store(walked - start)
	s.use.measured.Store(true)
	used, _ := s.UsedBytes()
	return used
}

// measureFolder adds up the files of the storage folder, its trash and the
// upload spools; the rest of .cache (thumbnails, video segments) is not
// stored data and does not count.
func (s *Storage) measureFolder() int64 {
	var total int64
	spoolDir := filepath.Join(s.rootDir, ".cache", "uploads")
	cacheDir := filepath.Join(s.rootDir, ".cache")
	add := func(root string, skip func(path string) bool) {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if path != root && skip != nil && skip(path) {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type().IsRegular() {
				if info, err := d.Info(); err == nil {
					total += info.Size()
				}
			}
			return nil
		})
	}
	trashInside := s.trashDir == s.rootDir || strings.HasPrefix(s.trashDir, s.rootDir+string(filepath.Separator))
	add(s.rootDir, func(path string) bool { return path == cacheDir })
	add(spoolDir, nil)
	if !trashInside {
		add(s.trashDir, nil)
	}
	return total
}

// StartUsageWorker measures the storage folder now, again every few minutes,
// and shortly after files went away (UsageChanged).
func (s *Storage) StartUsageWorker(stopCh <-chan struct{}) {
	refresh := func(reason string) {
		started := time.Now()
		s.RefreshUsage()
		used, _ := s.UsedBytes()
		s.emitDebug("Usage refresh (%s): %d bytes in %s", reason, used, time.Since(started).Round(time.Millisecond))
	}
	go func() {
		refresh("startup")
		ticker := time.NewTicker(usageRewalkInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				refresh("periodic")
			case <-s.use.dirty:
				select {
				case <-stopCh:
					return
				case <-time.After(usageSettle):
				}
				refresh("dirty")
			}
		}
	}()
}
