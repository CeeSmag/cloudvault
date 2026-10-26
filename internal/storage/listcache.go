package storage

import (
	"os"
	"path"
	"strings"
	"sync"
	"time"
)

// The listing ETag cache lets GET /api/fs/list answer 304 without reading the
// directory: it remembers the ETag ListDir computed for a directory together
// with the journal seq at that time, and forgets it as soon as a journal event
// could have changed it. It is only ever asked "is this still the ETag?", so
// the value is the very one ListDir produced.
//
// Changes made outside the API leave no event until the rescan finds them, so
// a hit also costs one stat of the directory itself (no ReadDir, no stat of
// its entries): an entry added, removed or renamed in it changes its time. A
// directory whose time is younger than listRacyWindow when it is listed is not
// cached at all, because a file system's clock is coarse and a later change
// could carry the very same time.
const (
	listCacheTTL        = 3 * time.Minute
	listCacheMaxEntries = 2048
	listRacyWindow      = 50 * time.Millisecond
)

// listVariant is what besides the directory decides the ETag and the page.
type listVariant struct {
	itemCount bool
	cursor    string
	limit     int
}

type listEntry struct {
	etag       string
	nextCursor string
	seq        int64
	at         time.Time
	// the directory's own size and modification time when it was listed
	dirSize    int64
	dirMtimeNs int64
}

type listCache struct {
	mu   sync.Mutex
	dirs map[string]map[listVariant]listEntry
	n    int
	// gen counts invalidations. A listing that started before one must not be
	// stored: it may describe the folder as it was before the change.
	gen uint64
	now func() time.Time // time.Now unless a test sets it
}

func (c *listCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *listCache) generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen
}

func (c *listCache) get(dir string, v listVariant) (listEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.dirs[dir][v]
	if !ok {
		return listEntry{}, false
	}
	if c.clock().Sub(e.at) > listCacheTTL {
		c.deleteLocked(dir, v)
		return listEntry{}, false
	}
	return e, true
}

// put stores e unless an invalidation happened since gen was read.
func (c *listCache) put(dir string, v listVariant, e listEntry, gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.gen {
		return
	}
	if c.dirs == nil {
		c.dirs = make(map[string]map[listVariant]listEntry)
	}
	if _, exists := c.dirs[dir][v]; !exists {
		if c.n >= listCacheMaxEntries {
			c.makeRoomLocked()
		}
		c.n++
	}
	if c.dirs[dir] == nil {
		c.dirs[dir] = make(map[listVariant]listEntry)
	}
	c.dirs[dir][v] = e
}

func (c *listCache) drop(dir string, v listVariant) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deleteLocked(dir, v)
}

func (c *listCache) deleteLocked(dir string, v listVariant) {
	if _, ok := c.dirs[dir][v]; !ok {
		return
	}
	delete(c.dirs[dir], v)
	c.n--
	if len(c.dirs[dir]) == 0 {
		delete(c.dirs, dir)
	}
}

// makeRoomLocked drops expired entries and, if that is not enough, about a
// tenth of the rest (map order is arbitrary, which is good enough here).
func (c *listCache) makeRoomLocked() {
	now := c.clock()
	for dir, vs := range c.dirs {
		for v, e := range vs {
			if now.Sub(e.at) > listCacheTTL {
				c.deleteLocked(dir, v)
			}
		}
	}
	drop := listCacheMaxEntries / 10
	for dir, vs := range c.dirs {
		if c.n < listCacheMaxEntries-drop {
			break
		}
		for v := range vs {
			c.deleteLocked(dir, v)
		}
	}
}

// invalidate forgets the listings of the given directories (exactly), and of
// every directory at or below each of the trees.
func (c *listCache) invalidate(dirs, trees []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	for _, d := range dirs {
		if vs, ok := c.dirs[d]; ok {
			c.n -= len(vs)
			delete(c.dirs, d)
		}
	}
	for _, t := range trees {
		prefix := strings.TrimSuffix(t, "/") + "/"
		for d, vs := range c.dirs {
			if d == t || strings.HasPrefix(d, prefix) {
				c.n -= len(vs)
				delete(c.dirs, d)
			}
		}
	}
}

func (c *listCache) size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

// parentDir is the folder holding p; the parent of "/" is "/".
func parentDir(p string) string {
	if p == "/" || p == "" {
		return "/"
	}
	return path.Dir(p)
}

// invalidateForEvent drops every cached listing the change described by ev can
// have altered. A listing's ETag covers its folder's own size and time and the
// name, kind, size and time of each entry, so a change at P alters:
//   - the listing of P's folder (P's entry, and the folder's own time),
//   - the listing of P's grandparent (the folder's time, as an entry there),
//   - for a folder, its own listing and everything below it (its time, or a
//     rename/removal/merge below it).
func (s *Storage) invalidateForEvent(ev ChangeEvent) {
	var dirs, trees []string
	for _, p := range []string{ev.Path, ev.From} {
		if p == "" {
			continue
		}
		parent := parentDir(p)
		dirs = append(dirs, parent, parentDir(parent))
		if ev.IsDir || ev.Op == OpRename {
			trees = append(trees, p)
		}
	}
	s.lcache.invalidate(dirs, trees)
}

// cleanListPath is the key a directory is cached under.
func cleanListPath(rel string) string {
	return path.Clean("/" + rel)
}

// CachedListETag returns the ETag (and next cursor) of the listing with these
// parameters if it is known to be unchanged since it was computed, without
// reading the directory. ok is false when it must be computed (never listed,
// invalidated by a journal event, expired, or the path is not valid).
func (s *Storage) CachedListETag(relPath string, includeItemCount bool, cursor string, limit int) (etag, nextCursor string, seq int64, ok bool) {
	full, err := s.SafePath(relPath)
	if err != nil {
		return "", "", 0, false
	}
	key, v := cleanListPath(relPath), listVariant{includeItemCount, cursor, limit}
	e, found := s.lcache.get(key, v)
	if !found {
		return "", "", 0, false
	}
	info, err := os.Stat(full)
	if err != nil || !info.IsDir() || info.Size() != e.dirSize || info.ModTime().UnixNano() != e.dirMtimeNs {
		s.lcache.drop(key, v) // changed behind our back, or gone
		return "", "", 0, false
	}
	s.touchListed(key)
	return e.etag, e.nextCursor, e.seq, true
}

// ListDirReads counts the directory reads ListDir has done (tests use it to
// show that a cached answer reads nothing).
func (s *Storage) ListDirReads() int64 { return s.listReads.Load() }
