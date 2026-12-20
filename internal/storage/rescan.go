package storage

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Files can also be put into or taken out of the storage folder on the machine
// itself, where no API call sees it. To get those changes into the journal the
// server remembers what each folder looked like when a client last listed it
// (a snapshot: name, kind, size, time per entry) and, now and then, reads the
// folders that were listed within the last hour again. What differs becomes
// add, change and remove events.
//
// The snapshots follow the API too: every journaled change updates them, so a
// change the API already recorded is not found a second time. A rescan that
// raced with an API change leaves that entry alone for this round.
const (
	// DefaultRescanInterval is how often the listed folders are read again.
	DefaultRescanInterval = 5 * time.Minute

	rescanListedWithin = time.Hour
	rescanMaxDirs      = 2000
	rescanMaxEntries   = 400_000
	// A folder with more entries than this is not watched.
	rescanMaxDirEntries = 100_000
	rescanBatch         = 200
	rescanPause         = 5 * time.Millisecond
	rescanMaxYield      = 2 * time.Second
	rescanYieldStep     = 20 * time.Millisecond
)

type snapEntry struct {
	isDir   bool
	size    int64
	mtimeMs int64
	// gone marks an entry the API removed: it is kept (until the next rescan of
	// the folder) so that a read taken just before the removal is not mistaken
	// for a file that appeared outside the API.
	gone bool
	// gen is the API generation that last set the entry; 0 for what a listing saw.
	gen uint64
}

type dirSnap struct {
	entries   map[string]snapEntry
	listedAt  time.Time
	scannedAt time.Time
}

type snapshots struct {
	mu    sync.Mutex
	dirs  map[string]*dirSnap
	total int
	// gen counts journaled changes; a snapshot entry carries the one that set it.
	gen uint64
	// touched[dir] is the gen of the last journaled change that altered the
	// folder dir; a listing that began before it may be older than the
	// snapshot. Bounded: when it grows too big it is dropped and touchedFloor
	// makes every listing that began before then count as overlapped.
	touched      map[string]uint64
	touchedFloor uint64
}

const rescanMaxTouched = 4096

func (sn *snapshots) touchLocked(dir string, gen uint64) {
	if sn.touched == nil || len(sn.touched) >= rescanMaxTouched {
		sn.touched = make(map[string]uint64)
		sn.touchedFloor = gen
	}
	sn.touched[dir] = gen
}

func (sn *snapshots) generation() uint64 {
	sn.mu.Lock()
	defer sn.mu.Unlock()
	return sn.gen
}

// BeginOp marks the start of a short API request. The rescan waits while any
// are running; call the returned function when the request is done.
func (s *Storage) BeginOp() (done func()) {
	s.activeOps.Add(1)
	return func() { s.activeOps.Add(-1) }
}

// observeListing remembers a full listing of dir as the baseline the clients
// now have. gen is the snapshot generation when the listing began. A listing
// that overlapped a journaled change in this folder may be older than the
// snapshot's entries, so then only the listing time is noted.
func (s *Storage) observeListing(dir string, items []FileInfo, gen uint64) {
	if len(items) > rescanMaxDirEntries {
		return
	}
	sn := &s.snap
	now := time.Now()
	sn.mu.Lock()
	defer sn.mu.Unlock()
	if sn.dirs == nil {
		sn.dirs = make(map[string]*dirSnap)
	}
	ds := sn.dirs[dir]
	if gen < sn.touchedFloor || sn.touched[dir] > gen {
		if ds != nil {
			ds.listedAt = now
		}
		return
	}
	if ds == nil {
		ds = &dirSnap{}
		sn.dirs[dir] = ds
	} else {
		sn.total -= len(ds.entries)
	}
	ds.entries = make(map[string]snapEntry, len(items))
	for _, it := range items {
		ds.entries[it.Name] = snapEntry{isDir: it.IsDir, size: it.SizeBytes, mtimeMs: it.ModifiedAt}
	}
	ds.listedAt = now
	sn.total += len(ds.entries)
	sn.evictLocked()
}

// touchListed notes that a client was just told its listing of dir is current.
func (s *Storage) touchListed(dir string) {
	sn := &s.snap
	sn.mu.Lock()
	if ds := sn.dirs[dir]; ds != nil {
		ds.listedAt = time.Now()
	}
	sn.mu.Unlock()
}

// evictLocked keeps the snapshots within their bounds, dropping the folders
// listed longest ago first.
func (sn *snapshots) evictLocked() {
	if len(sn.dirs) <= rescanMaxDirs && sn.total <= rescanMaxEntries {
		return
	}
	order := make([]string, 0, len(sn.dirs))
	for d := range sn.dirs {
		order = append(order, d)
	}
	sort.Slice(order, func(i, j int) bool { return sn.dirs[order[i]].listedAt.Before(sn.dirs[order[j]].listedAt) })
	for _, d := range order {
		if len(sn.dirs) <= rescanMaxDirs && sn.total <= rescanMaxEntries {
			return
		}
		sn.total -= len(sn.dirs[d].entries)
		delete(sn.dirs, d)
	}
}

func (sn *snapshots) setLocked(p string, e snapEntry) {
	if p == "/" {
		return
	}
	ds := sn.dirs[parentDir(p)]
	if ds == nil {
		return
	}
	name := path.Base(p)
	if _, had := ds.entries[name]; !had {
		sn.total++
	}
	ds.entries[name] = e
}

func (sn *snapshots) dropTreeLocked(p string) {
	prefix := p + "/"
	for d, ds := range sn.dirs {
		if d == p || len(d) > len(prefix) && d[:len(prefix)] == prefix {
			sn.total -= len(ds.entries)
			delete(sn.dirs, d)
		}
	}
}

// moveTreeLocked renames the snapshots of a moved folder and everything below.
func (sn *snapshots) moveTreeLocked(from, to string) {
	prefix := from + "/"
	moved := map[string]*dirSnap{}
	for d, ds := range sn.dirs {
		switch {
		case d == from:
			moved[to] = ds
			delete(sn.dirs, d)
		case len(d) > len(prefix) && d[:len(prefix)] == prefix:
			moved[to+d[len(from):]] = ds
			delete(sn.dirs, d)
		}
	}
	for d, ds := range moved {
		if old := sn.dirs[d]; old != nil {
			sn.total -= len(old.entries)
		}
		sn.dirs[d] = ds
	}
}

// applySnapshots brings the snapshots up to date with a journaled change, so
// that the next rescan does not report it again. It runs before the event is
// numbered, like the cache invalidation.
//
// touch says the change may be newer than a listing that is being made right now
// (every change but the ones a listing announces itself, see emitAnswer): such
// a listing then does not become the folder's baseline.
func (s *Storage) applySnapshots(ev ChangeEvent, touch bool) {
	sn := &s.snap
	sn.mu.Lock()
	sn.gen++
	gen := sn.gen
	if touch {
		sn.touchEventLocked(ev, gen)
	}
	if len(sn.dirs) == 0 {
		sn.mu.Unlock()
		return
	}
	sn.applyEventEntryLocked(ev, gen)
	refresh := sn.collectParentRefreshesLocked(ev)
	sn.mu.Unlock()

	s.refreshSnapshotDirs(refresh)
}

func (sn *snapshots) touchEventLocked(ev ChangeEvent, gen uint64) {
	for _, p := range []string{ev.Path, ev.From} {
		if p == "" {
			continue
		}
		sn.touchLocked(parentDir(p), gen)
		if ev.IsDir {
			sn.touchLocked(p, gen)
		}
	}
}

func (sn *snapshots) applyEventEntryLocked(ev ChangeEvent, gen uint64) {
	entry := snapEntry{isDir: ev.IsDir, size: ev.Size, mtimeMs: ev.MtimeMs, gen: gen}
	switch ev.Op {
	case OpAdd, OpChange:
		sn.setLocked(ev.Path, entry)
		if ev.IsDir && ev.Op == OpAdd {
			sn.dropTreeLocked(ev.Path) // a merge may have changed anything below
		}
	case OpRemove:
		sn.setLocked(ev.Path, snapEntry{gone: true, gen: gen})
		sn.dropTreeLocked(ev.Path)
	case OpRename:
		sn.setLocked(ev.From, snapEntry{gone: true, gen: gen})
		sn.setLocked(ev.Path, entry)
		if ev.IsDir {
			sn.moveTreeLocked(ev.From, ev.Path)
		}
	}
}

func (sn *snapshots) collectParentRefreshesLocked(ev ChangeEvent) []string {
	var refresh []string
	for _, p := range []string{ev.Path, ev.From} {
		if p == "" {
			continue
		}
		d := parentDir(p)
		if d == "/" {
			continue
		}
		if g := sn.dirs[parentDir(d)]; g != nil {
			if _, ok := g.entries[path.Base(d)]; ok {
				refresh = append(refresh, d)
			}
		}
	}
	return refresh
}

func (s *Storage) refreshSnapshotDirs(dirs []string) {
	sn := &s.snap
	for _, d := range dirs {
		full := filepath.Join(s.rootDir, filepath.FromSlash(d))
		info, err := os.Stat(full)
		if err != nil {
			continue
		}
		sn.mu.Lock()
		sn.gen++
		sn.touchLocked(parentDir(d), sn.gen)
		sn.setLocked(d, snapEntry{isDir: info.IsDir(), size: info.Size(), mtimeMs: info.ModTime().UnixMilli(), gen: sn.gen})
		sn.mu.Unlock()
	}
}

// RescanResult says what one rescan round did.
type RescanResult struct {
	Dirs   int // folders read
	Events int // events recorded for changes found
}

// pendingScan is a difference between a folder and its snapshot.
type pendingScan struct {
	op    string
	name  string
	entry snapEntry
	// old is what the snapshot held (a change or a remove).
	old  snapEntry
	info os.FileInfo
}

// waitIdle lets running API requests finish before the rescan reads more.
func (s *Storage) waitIdle(ctx context.Context) bool {
	deadline := time.Now().Add(rescanMaxYield)
	for s.activeOps.Load() > 0 && time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(rescanYieldStep):
		}
	}
	return ctx.Err() == nil
}

// RescanOnce reads the folders that were listed within the last hour and
// records the differences from what clients were shown. It works in small
// batches and steps aside while API requests run.
func (s *Storage) RescanOnce(ctx context.Context) RescanResult {
	var res RescanResult
	sn := &s.snap
	rd := s.newRescanRound()

	sn.mu.Lock()
	cutoff := time.Now().Add(-rescanListedWithin)
	var dirs []string
	for d, ds := range sn.dirs {
		if ds.listedAt.Before(cutoff) {
			sn.total -= len(ds.entries)
			delete(sn.dirs, d)
			continue
		}
		dirs = append(dirs, d)
	}
	// longest-waiting first; a parent before its subfolders when they tie, so a
	// removed folder is reported once, by the listing that held it
	sort.Slice(dirs, func(i, j int) bool {
		a, b := sn.dirs[dirs[i]].scannedAt, sn.dirs[dirs[j]].scannedAt
		if !a.Equal(b) {
			return a.Before(b)
		}
		return dirs[i] < dirs[j]
	})
	sn.mu.Unlock()

	for _, dir := range dirs {
		if !s.waitIdle(ctx) {
			return res
		}
		n, ok := s.rescanDir(ctx, dir, rd)
		if ok {
			res.Dirs++
			res.Events += n
		}
		select {
		case <-ctx.Done():
			return res
		case <-time.After(rescanPause):
		}
	}
	// With IDs the removals were held back until every folder was read, so that
	// a move between two folders is one rename whichever folder came first.
	res.Events += s.rescanFlushRemoves(ctx, rd)
	return res
}

// rescanDir compares one folder with its snapshot. ok is false when the folder
// was skipped (not watched any more, or an API change overlapped the read).
// With IDs (rd.x set) the removals are left in rd for the end of the round.
func (s *Storage) rescanDir(ctx context.Context, dir string, rd *rescanRound) (events int, ok bool) {
	sn := &s.snap
	full, err := s.SafePath(dir)
	if err != nil {
		return 0, false
	}
	genBefore := sn.generation()

	current, dirMissing, ok := s.readRescanDirEntries(ctx, dir, full)
	if !ok {
		return 0, false
	}
	if s.rescanAfterRead != nil {
		s.rescanAfterRead()
	}

	found, dirGone, watched := sn.diffRescanDir(dir, current, dirMissing, genBefore)
	if !watched {
		return 0, false
	}
	if dirGone {
		return s.handleRescanDirGone(dir, rd)
	}
	return s.applyRescanDiffs(dir, found, genBefore, rd), true
}

func (s *Storage) readRescanDirEntries(ctx context.Context, dir, full string) (current map[string]pendingScan, dirMissing, ok bool) {
	entries, readErr := os.ReadDir(full)
	if readErr != nil {
		if os.IsNotExist(readErr) {
			return nil, true, true
		}
		return nil, false, false
	}
	current = make(map[string]pendingScan, len(entries))
	for i, e := range entries {
		if i > 0 && i%rescanBatch == 0 && !s.rescanYield(ctx) {
			return nil, false, false
		}
		name := e.Name()
		if s.shouldSkipEntry(dir == "/", name) {
			continue
		}
		info, err := s.StatFull(filepath.Join(full, name))
		if err != nil {
			continue
		}
		current[name] = pendingScan{name: name, info: info, entry: snapEntry{
			isDir: info.IsDir(), size: info.Size(), mtimeMs: info.ModTime().UnixMilli(),
		}}
	}
	return current, false, true
}

func (s *Storage) rescanYield(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(rescanPause):
	}
	return s.waitIdle(ctx)
}

func (sn *snapshots) diffRescanDir(dir string, current map[string]pendingScan, dirMissing bool, genBefore uint64) (found []pendingScan, dirGone, watched bool) {
	sn.mu.Lock()
	defer sn.mu.Unlock()
	ds := sn.dirs[dir]
	if ds == nil {
		return nil, false, false
	}
	if dirMissing {
		return nil, true, true
	}
	for name, cur := range current {
		old, had := ds.entries[name]
		switch {
		case had && old.gen > genBefore:
		case !had || old.gone:
			found = append(found, pendingScan{op: OpAdd, name: name, entry: cur.entry, info: cur.info})
		case old.isDir != cur.entry.isDir || old.size != cur.entry.size || old.mtimeMs != cur.entry.mtimeMs:
			found = append(found, pendingScan{op: OpChange, name: name, entry: cur.entry, old: old, info: cur.info})
		}
	}
	for name, old := range ds.entries {
		if _, there := current[name]; there || old.gen > genBefore {
			continue
		}
		if old.gone {
			delete(ds.entries, name)
			sn.total--
			continue
		}
		found = append(found, pendingScan{op: OpRemove, name: name, entry: old, old: old})
	}
	ds.scannedAt = time.Now()
	return found, false, true
}

func (s *Storage) handleRescanDirGone(dir string, rd *rescanRound) (int, bool) {
	if rd.x != nil {
		rd.removes = append(rd.removes, rescanRemove{dir: dir, old: snapEntry{isDir: true}, dirGone: true})
		return 0, true
	}
	// Only report it if the API did not: a removed folder has no snapshot left.
	s.rescanEmit(OpRemove, dir, snapEntry{isDir: true}, nil)
	return 1, true
}

func (s *Storage) applyRescanDiffs(dir string, found []pendingScan, genBefore uint64, rd *rescanRound) int {
	sort.Slice(found, func(i, j int) bool { return found[i].name < found[j].name })
	if rd.x == nil {
		for _, f := range found {
			s.rescanEmit(f.op, path.Join(dir, f.name), f.entry, f.info)
		}
		return len(found)
	}
	events := 0
	for _, f := range found {
		if f.op == OpRemove {
			rd.removes = append(rd.removes, rescanRemove{dir: dir, name: f.name, old: f.old})
			continue
		}
		events += s.rescanApplyID(rd, dir, f, genBefore)
	}
	return events
}

// rescanEmit records one difference found by the rescan, without IDs (the index
// is off or still being rebuilt; rescan_ids.go does the work with IDs).
func (s *Storage) rescanEmit(op, rel string, e snapEntry, info os.FileInfo) {
	full := filepath.Join(s.rootDir, filepath.FromSlash(rel))
	if _, ok := s.journalPath(full); !ok {
		return
	}
	if info != nil {
		s.recordRaw("", op, full, info)
		return
	}
	ev := ChangeEvent{Op: op, Path: rel, IsDir: e.isDir, Size: e.size, MtimeMs: e.mtimeMs}
	s.emit(ev)
}

// StartRescanWorker runs RescanOnce every interval until stopCh closes. An
// interval of zero or less switches the rescan off.
func (s *Storage) StartRescanWorker(stopCh <-chan struct{}, interval time.Duration) {
	if interval <= 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			<-stopCh
			cancel()
		}()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				started := time.Now()
				s.RescanOnce(ctx)
				s.emitDebug("Storage rescan completed in %s", time.Since(started).Round(time.Millisecond))
			}
		}
	}()
}
