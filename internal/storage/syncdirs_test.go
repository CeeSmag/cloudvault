package storage_test

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"cloudvault/internal/storage"
)

// syncRecorder counts the folders the storage flushes, as paths relative to the root.
type syncRecorder struct {
	mu    sync.Mutex
	dirs  []string
	fail  error
	store *storage.Storage
}

func recordSyncs(st *storage.Storage) *syncRecorder {
	r := &syncRecorder{store: st}
	st.SetTestHooks(&storage.TestHooks{SyncDir: func(dir string) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.dirs = append(r.dirs, st.ToRelPath(dir))
		return r.fail
	}})
	return r
}

// take returns the distinct folders flushed since the last call, sorted.
func (r *syncRecorder) take() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	seen := map[string]bool{}
	for _, d := range r.dirs {
		seen[d] = true
	}
	r.dirs = nil
	var out []string
	for d := range seen {
		out = append(out, d)
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

func TestDurability_EachOperationFlushesTheFoldersItTouched(t *testing.T) {
	st, root := newTestStorage(t)
	rec := recordSyncs(st)
	trash := "/.trash"

	step := func(name, want string, fn func()) {
		t.Helper()
		rec.take()
		fn()
		if got := rec.take(); got != want {
			t.Fatalf("%s flushed [%s], want [%s]", name, got, want)
		}
	}

	// a new folder is an entry of its parent; deeper new folders are entries of the new ones
	step("mkdir /a", "/", func() { must(t, st.Mkdir(bg, "/a")) })
	step("mkdir /a/b/c", "/a /a/b", func() { must(t, st.Mkdir(bg, "/a/b/c")) })
	step("mkdir /a/d", "/a", func() { must(t, st.Mkdir(bg, "/a/d")) })
	step("new file", "/a", func() { must(t, st.CreateFile(bg, "/a/f.txt", []byte("x"))) })
	step("new file in new folder", "/ /n", func() { must(t, st.CreateFile(bg, "/n/g.txt", []byte("x"))) })
	step("rename in one folder", "/a", func() { _, err := st.Rename(bg, "/a/f.txt", "/a/h.txt", ""); must(t, err) })
	step("rename across folders", "/a /a/d", func() { _, err := st.Rename(bg, "/a/h.txt", "/a/d/h.txt", ""); must(t, err) })
	step("cut into a folder", "/a/b /a/d", func() { _, _, err := st.Cut(bg, "/a/d/h.txt", "/a/b", false, ""); must(t, err) })

	writeText(t, filepath.Join(root, "a", "b", "other.txt"), "other")
	writeText(t, filepath.Join(root, "new.txt"), "new")
	step("cut with overwrite flushes the trash too", "/ "+trash+" /a/b", func() {
		_, _, err := st.Cut(bg, "/new.txt", "/a/b/other.txt", true, "")
		must(t, err)
	})
	step("copy a file", "/a/d", func() { _, _, err := st.Copy(bg, "/a/b/other.txt", "/a/d/copy.txt", ""); must(t, err) })
	step("copy over a file flushes the trash too", trash+" /a/d", func() {
		_, _, err := st.Copy(bg, "/a/b/other.txt", "/a/d/copy.txt", "")
		must(t, err)
	})

	var id string
	step("trash", trash+" /a/d", func() {
		item, err := st.MoveToTrash(bg, "/a/d/copy.txt", "")
		must(t, err)
		id = item.ID
	})
	step("restore", trash+" /a/d", func() { mustRestore(t, st, id) })
	step("delete", "/.cache/deleting /a/d", func() { must(t, st.RemovePermanently(bg, "/a/d/copy.txt")) })
	step("empty a gone item", "", func() { _ = st.RemovePermanently(bg, "/never-existed") })

	item, err := st.MoveToTrash(bg, "/a/b/other.txt", "")
	must(t, err)
	step("delete from the trash", trash, func() { must(t, st.DeletePermanentlyFromTrash(item.ID)) })
}

func TestDurability_CopiedFoldersAreFlushedBeforeTheyAppear(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "src", "sub", "f.txt"), "x")
	rec := recordSyncs(st)
	_, _, err := st.Copy(bg, "/src", "/dst", "")
	must(t, err)
	got := rec.take()
	// the folders of the (hidden) tree, then the folder that holds the copy
	if !strings.Contains(got, "/") || strings.Count(got, ".cv-write-copy-") < 2 {
		t.Fatalf("flushed [%s]: want the copied tree's folders and the root", got)
	}
}

func TestDurability_ASyncErrorIsReturnedAndTheChangeIsNotRolledBack(t *testing.T) {
	boom := errors.New("disk refuses to sync")
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "a.txt"), "A")
	rec := recordSyncs(st)
	rec.fail = boom

	for _, tc := range []struct {
		name string
		fn   func() error
	}{
		{"mkdir", func() error { return st.Mkdir(bg, "/d") }},
		{"new", func() error { return st.CreateFile(bg, "/n.txt", []byte("x")) }},
		{"rename", func() error { _, err := st.Rename(bg, "/a.txt", "/b.txt", ""); return err }},
		{"cut", func() error { _, _, err := st.Cut(bg, "/b.txt", "/d", false, ""); return err }},
		{"copy", func() error { _, _, err := st.Copy(bg, "/d/b.txt", "/c.txt", ""); return err }},
		{"trash", func() error { _, err := st.MoveToTrash(bg, "/c.txt", ""); return err }},
		{"delete", func() error { return st.RemovePermanently(bg, "/n.txt") }},
	} {
		name, fn := tc.name, tc.fn
		evs := eventsAfter(t, st, func() {
			if err := fn(); !errors.Is(err, boom) {
				t.Fatalf("%s: err = %v, want the sync error", name, err)
			}
		})
		if len(evs) == 0 {
			t.Fatalf("%s: the change happened but no event was recorded", name) // the journal says what is really there
		}
	}
	// not rolled back: the last state is what the operations did
	if _, err := os.Stat(filepath.Join(root, "d", "b.txt")); err != nil {
		t.Fatalf("the moved file is gone after a sync error: %v", err)
	}
}
