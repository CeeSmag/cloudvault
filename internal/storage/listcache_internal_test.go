package storage

import (
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func newInternalStorage(t *testing.T) *Storage {
	t.Helper()
	root := t.TempDir()
	st, err := New(Options{RootDir: root, TrashDir: filepath.Join(root, ".trash"), DiskReserveMB: 10, IgnoreOSJunk: true})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// allDirs lists every folder below the root that a listing can show, as the
// API spells them.
func allDirs(t *testing.T, st *Storage) []string {
	t.Helper()
	dirs := []string{"/"}
	err := filepath.WalkDir(st.rootDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || p == st.rootDir {
			return nil
		}
		rel := st.ToRelPath(p)
		if rel == "/.trash" || rel == "/.cache" || strings.HasPrefix(rel, "/.trash/") || strings.HasPrefix(rel, "/.cache/") {
			return filepath.SkipDir
		}
		dirs = append(dirs, rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(dirs)
	return dirs
}

// settle makes every folder old enough for the cache to take its listing.
// The times are set outside the storage API, so no event is recorded: callers
// list the folders again afterwards.
func settle(t *testing.T, st *Storage) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	for _, d := range allDirs(t, st) {
		full, err := st.SafePath(d)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(full, old, old); err != nil {
			t.Fatal(err)
		}
	}
}

func listAll(t *testing.T, st *Storage) map[string]string {
	t.Helper()
	etags := map[string]string{}
	for _, d := range allDirs(t, st) {
		_, _, etag, err := st.ListDir(d, false, "", 0)
		if err != nil {
			t.Fatalf("ListDir(%s): %v", d, err)
		}
		etags[d] = etag
	}
	return etags
}

// The cache may only keep an ETag that ListDir would compute again right now.
// After any mutation made through the API, each entry that survived must
// equal a fresh computation.
func TestListCache_NoSurvivingEntryEverDiffersFromAFreshListing(t *testing.T) {
	for _, seed := range []int64{42, 7, 2026, 99, 1234567} {
		t.Run(fmt.Sprint("seed", seed), func(t *testing.T) { listCacheProperty(t, seed) })
	}
}

func listCacheProperty(t *testing.T, seed int64) {
	st := newInternalStorage(t)
	rng := rand.New(rand.NewSource(seed))
	for _, d := range []string{"/a", "/a/b", "/c", "/c/d/e"} {
		if err := st.Mkdir(bg, d); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"/f0.txt", "/a/f1.txt", "/a/b/f2.txt", "/c/f3.txt"} {
		if err := st.CreateFile(bg, f, []byte("seed")); err != nil {
			t.Fatal(err)
		}
	}
	settle(t, st)
	listAll(t, st)

	var lastTrash string
	pick := func(items []string) string { return items[rng.Intn(len(items))] }
	entries := func() []string { // every file and folder (not the root), as API paths
		var out []string
		for _, d := range allDirs(t, st) {
			list, _, _, err := st.ListDir(d, false, "", 0)
			if err != nil {
				continue
			}
			for _, it := range list {
				out = append(out, it.Path)
			}
		}
		return out
	}

	for step := 0; step < 300; step++ {
		dirs := allDirs(t, st)
		items := entries()
		name := fmt.Sprintf("n%d", step)
		var op string
		var opErr error
		switch rng.Intn(11) {
		case 0:
			op = "create"
			opErr = st.CreateFile(bg, filepath.ToSlash(filepath.Join(pick(dirs), name+".txt")), []byte(name))
		case 1:
			op = "mkdir"
			opErr = st.Mkdir(bg, filepath.ToSlash(filepath.Join(pick(dirs), name)))
		case 2:
			op = "write"
			if len(items) > 0 {
				_, opErr = st.WriteFile(pick(items), []byte("rewritten "+name), "")
			}
		case 3:
			op = "rename"
			if len(items) > 0 {
				src := pick(items)
				_, opErr = st.Rename(bg, src, filepath.ToSlash(filepath.Join(filepath.Dir(src), name)), "")
			}
		case 4:
			op = "cut"
			if len(items) > 0 {
				_, _, opErr = st.Cut(bg, pick(items), pick(dirs), false, "")
			}
		case 5:
			op = "copy"
			if len(items) > 0 {
				_, _, opErr = st.Copy(bg, pick(items), pick(dirs), "")
			}
		case 6:
			op = "remove"
			if len(items) > 0 {
				opErr = st.RemovePermanently(bg, pick(items))
			}
		case 7:
			op = "trash"
			if len(items) > 0 {
				var it *TrashItem
				if it, opErr = st.MoveToTrash(bg, pick(items), ""); opErr == nil {
					lastTrash = it.ID
				}
			}
		case 8:
			op = "restore"
			if lastTrash != "" {
				_, opErr = st.RestoreTrash(bg, lastTrash)
				lastTrash = ""
			}
		case 9:
			op = "touch"
			if len(items) > 0 {
				_, _, opErr = st.SetTimes(pick(items), 0, time.Now().Add(-time.Duration(rng.Intn(1000)+120)*time.Second).UnixMilli(), "")
			}
		case 10:
			op = "cutmany"
			if len(items) > 1 {
				if _, failed, _ := st.CutMultiple(bg, []string{pick(items), pick(items)}, pick(dirs), false); len(failed) > 0 {
					opErr = fmt.Errorf("%d items failed", len(failed))
				}
			}
		}

		// Look at the cache as it is now, before anything is listed again.
		// An operation that failed can still have churned a folder (a temp
		// file that was made and removed) without an event; that is what the
		// stat of the folder on a hit is for, so those steps are judged by
		// what the cache would actually serve (CachedListETag).
		cached := map[string]listEntry{}
		for _, d := range allDirs(t, st) {
			if e, ok := st.lcache.get(d, listVariant{}); ok {
				cached[d] = e
			}
		}
		for d, e := range cached {
			served, _, _, serves := st.CachedListETag(d, false, "", 0)
			_, _, fresh, err := st.ListDir(d, false, "", 0)
			if err != nil {
				continue // gone: an entry for a missing folder is never served (the stat check)
			}
			if serves && served != fresh {
				t.Fatalf("step %d (%s, err %v): the cache would serve %s for %s, a fresh listing gives %s", step, op, opErr, served, d, fresh)
			}
			if opErr == nil && e.etag != fresh {
				t.Fatalf("step %d (%s): the cache still holds %s for %s, a fresh listing gives %s: an event did not invalidate it", step, op, e.etag, d, fresh)
			}
		}

		// and let folders age so the cache has something to hold again
		if step%3 == 0 {
			settle(t, st)
			listAll(t, st)
		}
	}
}

func TestListCache_EntriesExpireAfterTheTTL(t *testing.T) {
	st := newInternalStorage(t)
	now := time.Now()
	st.lcache.now = func() time.Time { return now }
	if err := st.Mkdir(bg, "/d"); err != nil {
		t.Fatal(err)
	}
	// the clock is the cache's, so make the folder look old to it too
	now = now.Add(time.Hour)
	if _, _, _, err := st.ListDir("/d", false, "", 0); err != nil {
		t.Fatal(err)
	}
	if _, _, _, ok := st.CachedListETag("/d", false, "", 0); !ok {
		t.Fatal("not cached")
	}
	now = now.Add(listCacheTTL - time.Second)
	if _, _, _, ok := st.CachedListETag("/d", false, "", 0); !ok {
		t.Fatal("expired too early")
	}
	now = now.Add(2 * time.Second)
	if _, _, _, ok := st.CachedListETag("/d", false, "", 0); ok {
		t.Fatal("still cached after the TTL")
	}
	if st.lcache.size() != 0 {
		t.Fatalf("expired entry was not removed (%d left)", st.lcache.size())
	}
}

func TestListCache_YoungFoldersAreNotCached(t *testing.T) {
	st := newInternalStorage(t)
	if err := st.Mkdir(bg, "/fresh"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.ListDir("/fresh", false, "", 0); err != nil {
		t.Fatal(err)
	}
	if _, _, _, ok := st.CachedListETag("/fresh", false, "", 0); ok {
		t.Fatal("a folder changed a moment ago was cached: a later change could share its timestamp")
	}
}

func TestListCache_AnInvalidationDuringAListingKeepsItOutOfTheCache(t *testing.T) {
	var c listCache
	gen := c.generation()
	c.invalidate([]string{"/x"}, nil) // a change lands while the folder is being read
	c.put("/d", listVariant{}, listEntry{etag: `"stale"`, at: time.Now()}, gen)
	if _, ok := c.get("/d", listVariant{}); ok {
		t.Fatal("a listing that began before an invalidation was stored")
	}
	c.put("/d", listVariant{}, listEntry{etag: `"fine"`, at: time.Now()}, c.generation())
	if _, ok := c.get("/d", listVariant{}); !ok {
		t.Fatal("a listing taken after the invalidation was refused")
	}
}

func TestListCache_IsBounded(t *testing.T) {
	var c listCache
	for i := 0; i < listCacheMaxEntries*2; i++ {
		c.put(fmt.Sprintf("/dir%d", i), listVariant{}, listEntry{etag: "x", at: time.Now()}, c.generation())
		if c.size() > listCacheMaxEntries {
			t.Fatalf("cache holds %d entries, cap is %d", c.size(), listCacheMaxEntries)
		}
	}
	if c.size() == 0 {
		t.Fatal("cache emptied itself")
	}
	// the count stays right through invalidation
	c.invalidate(nil, []string{"/"})
	if c.size() != 0 {
		t.Fatalf("%d entries left after dropping the whole tree", c.size())
	}
}

func TestListCache_TreeInvalidationLeavesSiblingsAlone(t *testing.T) {
	var c listCache
	for _, d := range []string{"/a", "/a/b", "/a/b/c", "/ab", "/other"} {
		c.put(d, listVariant{}, listEntry{etag: d, at: time.Now()}, c.generation())
	}
	c.invalidate([]string{"/other"}, []string{"/a"})
	for d, want := range map[string]bool{"/a": false, "/a/b": false, "/a/b/c": false, "/ab": true, "/other": false} {
		if _, ok := c.get(d, listVariant{}); ok != want {
			t.Errorf("%s cached = %v, want %v", d, ok, want)
		}
	}
}
