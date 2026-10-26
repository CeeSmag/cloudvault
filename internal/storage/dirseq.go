package storage

import (
	"context"
	"errors"
	"path"
	"sort"
	"sync"
)

// Folder sequence (`dir-seq`): for every folder the server remembers the
// highest journal seq of any event at or below it, so a client that queued a
// delete or rename of a FOLDER can tell whether anything changed inside it in
// the meantime (dir_etag only covers the folder's own entries).
//
// The numbers live in memory. Three things make an answer "unknown", and an
// unknown folder is reported as changed (the client must read again), never as
// unchanged:
//   - the server started after the number was read: the floor is the journal
//     seq at the start, and every folder reports at least the floor;
//   - the table is full: the entries with the lowest numbers are dropped and
//     the floor rises to the highest of them;
//   - the journal starts a new epoch (its numbers restart): clients send the
//     epoch they read the number in (If-Dir-Epoch) and a different one fails.

// ErrDirChanged means the folder changed since the sequence number the client
// has (or the server cannot tell).
var ErrDirChanged = errors.New("folder changed")

// DefaultDirSeqEntries is how many folders the table remembers.
const DefaultDirSeqEntries = 100000

type dirSeqs struct {
	mu    sync.Mutex
	m     map[string]int64
	floor int64
	max   int // 0: DefaultDirSeqEntries
}

func (d *dirSeqs) limit() int {
	if d.max > 0 {
		return d.max
	}
	return DefaultDirSeqEntries
}

// reset forgets everything and starts at floor: the journal seq now.
func (d *dirSeqs) reset(floor int64) {
	d.mu.Lock()
	d.m, d.floor = nil, floor
	d.mu.Unlock()
}

// note records that an event with seq touched path and so every folder above it.
func (d *dirSeqs) note(seq int64, paths ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.m == nil {
		d.m = make(map[string]int64)
	}
	for _, p := range paths {
		for {
			if d.m[p] < seq {
				d.m[p] = seq
			}
			if p == "/" || p == "" || p == "." {
				break
			}
			p = parentDir(p)
		}
	}
	if len(d.m) > d.limit() {
		d.evictLocked()
	}
}

// evictLocked drops the tenth of the table with the lowest numbers and lifts
// the floor to the highest number dropped, so what was dropped reads as
// "changed since" for every number older than that.
func (d *dirSeqs) evictLocked() {
	type kv struct {
		k string
		v int64
	}
	all := make([]kv, 0, len(d.m))
	for k, v := range d.m {
		all = append(all, kv{k, v})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].v < all[j].v })
	drop := max(len(all)/10, len(all)-d.limit())
	for _, e := range all[:drop] {
		delete(d.m, e.k)
		if e.v > d.floor {
			d.floor = e.v
		}
	}
}

// get returns the folder's number: at least the floor.
func (d *dirSeqs) get(p string) int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return max(d.floor, d.m[p])
}

// DirSeq is the highest journal seq of any event at or below the item at rel
// (a path in the API's spelling), or the floor when the server has no newer
// information (see above). Read it BEFORE the item is read, like the journal
// position: a change that lands in between then shows up as a later number.
func (s *Storage) DirSeq(rel string) int64 {
	return s.dirSeq.get(cleanRel(rel))
}

func cleanRel(rel string) string {
	if rel == "" {
		return "/"
	}
	if rel[0] != '/' {
		rel = "/" + rel
	}
	return path.Clean(rel)
}

// dirPrecondition is what a request with If-Dir-Seq carries.
type dirPrecondition struct {
	seq   int64
	epoch string // "": not checked
}

type dirPreKey struct{}

// WithDirSeq returns a context that makes Rename, Cut, MoveToTrash and
// RemovePermanently fail with ErrDirChanged, without doing anything, if the
// item they work on has a DirSeq greater than seq. epoch, when not empty, is
// the journal epoch seq was read in; another epoch fails as well.
func WithDirSeq(ctx context.Context, seq int64, epoch string) context.Context {
	return context.WithValue(ctx, dirPreKey{}, dirPrecondition{seq: seq, epoch: epoch})
}

// checkDirSeq enforces the precondition in ctx (if any) for the item at full.
// The callers hold the namespace lock, so the check and the change are one step
// as far as other namespace changes are concerned.
func (s *Storage) checkDirSeq(ctx context.Context, full string) error {
	pre, ok := ctx.Value(dirPreKey{}).(dirPrecondition)
	if !ok {
		return nil
	}
	if pre.epoch != "" {
		if epoch, _ := s.Journal().State(); epoch != pre.epoch {
			return ErrDirChanged
		}
	}
	if s.dirSeq.get(s.ToRelPath(full)) > pre.seq {
		return ErrDirChanged
	}
	return nil
}
