package storage

// The integrity scrub: a slow background pass that reads stored files again
// and compares them with the SHA-256 recorded for them, so silent disk damage
// is found without any client asking. It only ever looks at files that have a
// valid record; it never records a hash for a file that has none, because a
// scrub that did would vouch for whatever bytes are there.

import (
	"context"
	"io/fs"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"cloudvault/internal/storage/junk"
)

// ScrubOptions tunes the scrub. The zero value gives the production pace.
type ScrubOptions struct {
	// Interval is how long the scrub waits between looking for files that are
	// due (default 1 hour). StartDelay is the wait before the first look
	// (default 1 minute), so a restart does not begin with disk work.
	Interval, StartDelay time.Duration
	// MaxAge is how old a file's last verification may be before it is due
	// again (default 7 days).
	MaxAge time.Duration
	// MinPause is the least rest after a file (default 200 ms). After each file
	// the scrub also rests as long as reading it took, which keeps it at or
	// below half of the disk's time.
	MinPause time.Duration
	// OnDamaged is called once when a pass finds a file newly damaged.
	OnDamaged func(relPath string, res ChecksumResult)
	// Now and Sleep exist for tests; Sleep must return early when stop closes.
	Now   func() time.Time
	Sleep func(d time.Duration, stop <-chan struct{}) bool
}

func (o *ScrubOptions) fill() {
	if o.Interval <= 0 {
		o.Interval = time.Hour
	}
	if o.StartDelay <= 0 {
		o.StartDelay = time.Minute
	}
	if o.MaxAge <= 0 {
		o.MaxAge = 7 * 24 * time.Hour
	}
	if o.MinPause <= 0 {
		o.MinPause = 200 * time.Millisecond
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Sleep == nil {
		o.Sleep = sleepOrStop
	}
}

// sleepOrStop waits d and reports false when stop closed first.
func sleepOrStop(d time.Duration, stop <-chan struct{}) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-stop:
		return false
	}
}

// ScrubStatus is what the scrub knows, for the stats and the dashboard.
type ScrubStatus struct {
	Enabled bool
	Running bool // a pass is reading files right now
	// LastPass is the Unix time the last look at the vault finished; 0 until the first.
	LastPass int64
	// Recorded is how many files had a valid record at the last look, Due how
	// many of them were due, Checked how many were read in the current or last pass.
	Recorded, Due, Checked int
	// Damaged is how many files carried a damage mark at the last look or were
	// found damaged since. DamagedFiles lists up to ScrubListMax of them.
	Damaged      int
	DamagedFiles []string
}

// ScrubListMax bounds the list of damaged paths in a ScrubStatus.
const ScrubListMax = 50

type scrubState struct {
	mu      sync.Mutex
	status  ScrubStatus
	damaged map[string]struct{}
}

// ScrubStatus returns a copy of the current status.
func (s *Storage) ScrubStatus() ScrubStatus {
	s.scrub.mu.Lock()
	defer s.scrub.mu.Unlock()
	st := s.scrub.status
	st.DamagedFiles = append([]string(nil), st.DamagedFiles...)
	return st
}

// scrubCandidate is one file with a valid record.
type scrubCandidate struct {
	rel        string
	full       string
	verifiedAt int64
}

// StartScrubWorker runs the scrub until stop closes.
func (s *Storage) StartScrubWorker(stop <-chan struct{}, opts ScrubOptions) {
	opts.fill()
	s.scrub.mu.Lock()
	s.scrub.status.Enabled = true
	s.scrub.mu.Unlock()
	go func() {
		if !opts.Sleep(opts.StartDelay, stop) {
			return
		}
		for {
			if !s.ScrubOnce(stop, opts) {
				return
			}
			if !opts.Sleep(opts.Interval, stop) {
				return
			}
		}
	}()
}

// ScrubOnce looks at the whole vault once and reads the files that are due,
// oldest verification first. It returns false when stop closed meanwhile.
func (s *Storage) ScrubOnce(stop <-chan struct{}, opts ScrubOptions) bool {
	opts.fill()
	cands, damaged := s.scrubCandidates()
	now := opts.Now()
	due := cands[:0:0]
	for _, c := range cands {
		if c.verifiedAt == 0 || now.Sub(time.Unix(c.verifiedAt, 0)) >= opts.MaxAge {
			due = append(due, c)
		}
	}
	sort.SliceStable(due, func(i, j int) bool { return due[i].verifiedAt < due[j].verifiedAt })

	s.scrub.mu.Lock()
	s.scrub.damaged = damaged
	s.scrub.status.Running = len(due) > 0
	s.scrub.status.Recorded, s.scrub.status.Due, s.scrub.status.Checked = len(cands), len(due), 0
	s.publishDamagedLocked()
	s.scrub.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-stop:
			cancel()
		case <-ctx.Done():
		}
	}()

	finish := func() {
		s.scrub.mu.Lock()
		s.scrub.status.Running = false
		s.scrub.status.LastPass = opts.Now().Unix()
		s.scrub.mu.Unlock()
	}
	for _, c := range due {
		started := time.Now()
		res, err := CheckFile(ctx, c.full, CheckOptions{Refresh: true})
		if ctx.Err() != nil {
			finish()
			return false
		}
		s.scrub.mu.Lock()
		s.scrub.status.Checked++
		if err == nil && res.Damaged {
			s.scrub.damaged[c.rel] = struct{}{}
			s.publishDamagedLocked()
		}
		s.scrub.mu.Unlock()
		if err == nil && res.NewlyDamaged && opts.OnDamaged != nil {
			opts.OnDamaged(c.rel, res)
		}
		pause := max(time.Since(started), opts.MinPause)
		if !opts.Sleep(pause, stop) {
			finish()
			return false
		}
	}
	finish()
	return true
}

// NoteDamaged records that the file at relPath was found damaged outside a
// scrub pass (by a client's refresh), so the counts do not wait for the next
// pass. ClearDamaged takes it out again (accepted, or the good bytes are back).
func (s *Storage) NoteDamaged(relPath string) {
	s.scrub.mu.Lock()
	defer s.scrub.mu.Unlock()
	if s.scrub.damaged == nil {
		s.scrub.damaged = map[string]struct{}{}
	}
	s.scrub.damaged[relPath] = struct{}{}
	s.publishDamagedLocked()
}

// ClearDamaged is the counterpart of NoteDamaged.
func (s *Storage) ClearDamaged(relPath string) {
	s.scrub.mu.Lock()
	defer s.scrub.mu.Unlock()
	if _, ok := s.scrub.damaged[relPath]; !ok {
		return
	}
	delete(s.scrub.damaged, relPath)
	s.publishDamagedLocked()
}

// publishDamagedLocked copies the damaged set into the status.
func (s *Storage) publishDamagedLocked() {
	names := make([]string, 0, len(s.scrub.damaged))
	for rel := range s.scrub.damaged {
		names = append(names, rel)
	}
	sort.Strings(names)
	s.scrub.status.Damaged = len(names)
	if len(names) > ScrubListMax {
		names = names[:ScrubListMax]
	}
	s.scrub.status.DamagedFiles = names
}

// scrubCandidates walks the vault like VaultTotals does (no trash, cache,
// junk or temporary files) and returns the files that have a valid record,
// and the set of those that already carry a damage mark.
func (s *Storage) scrubCandidates() ([]scrubCandidate, map[string]struct{}) {
	var cands []scrubCandidate
	damaged := map[string]struct{}{}
	root := filepath.Clean(s.rootDir)
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if filepath.Clean(path) == root {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if name == ".trash" || name == ".cache" || junk.IsOSJunk(name) {
				return filepath.SkipDir
			}
			return nil
		}
		if junk.IsOSJunk(name) || isTempName(name) || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rec := RecordedChecksum(path, info)
		if rec.SHA256 == "" {
			return nil
		}
		rel := s.ToRelPath(path)
		cands = append(cands, scrubCandidate{rel: rel, full: path, verifiedAt: rec.VerifiedAt})
		if rec.Damaged {
			damaged[rel] = struct{}{}
		}
		return nil
	})
	return cands, damaged
}
