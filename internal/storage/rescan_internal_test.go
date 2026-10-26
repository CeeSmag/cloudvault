package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func eventPaths(st *Storage, since int64) []string {
	res := st.Journal().Read(&since, "", 1<<20)
	var out []string
	for _, ev := range res.Events {
		out = append(out, ev.Op+" "+ev.Path)
	}
	return out
}

func putFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

// An API change that lands between the rescan's read and its comparison must
// not be mistaken for an outside change: the read is older than the snapshot.
func TestRescan_AnAPIChangeDuringTheReadIsLeftAlone(t *testing.T) {
	st := newInternalStorage(t)
	putFile(t, st.rootDir, "d/keep.txt", "k")
	putFile(t, st.rootDir, "d/doomed.txt", "d")
	if _, _, _, err := st.ListDir("/d", false, "", 0); err != nil {
		t.Fatal(err)
	}
	_, base := st.Journal().State()

	st.rescanAfterRead = func() {
		// the read above saw doomed.txt and not fresh.txt; now the API changes both
		if err := st.CreateFile(bg, "/d/fresh.txt", []byte("f")); err != nil {
			t.Error(err)
		}
		if err := st.RemovePermanently(bg, "/d/doomed.txt"); err != nil {
			t.Error(err)
		}
	}
	st.RescanOnce(context.Background())
	st.rescanAfterRead = nil

	got := eventPaths(st, base)
	want := []string{"add /d/fresh.txt", "remove /d/doomed.txt"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("events = %v, want only the API's own %v", got, want)
	}
	// and the next, undisturbed round finds nothing either
	_, base = st.Journal().State()
	st.RescanOnce(context.Background())
	if got := eventPaths(st, base); len(got) != 0 {
		t.Fatalf("a quiet round found %v", got)
	}
}

func TestRescan_ForgetsFoldersNobodyListedForAnHour(t *testing.T) {
	st := newInternalStorage(t)
	putFile(t, st.rootDir, "old/a.txt", "a")
	putFile(t, st.rootDir, "recent/a.txt", "a")
	for _, d := range []string{"/old", "/recent"} {
		if _, _, _, err := st.ListDir(d, false, "", 0); err != nil {
			t.Fatal(err)
		}
	}
	st.snap.mu.Lock()
	st.snap.dirs["/old"].listedAt = time.Now().Add(-rescanListedWithin - time.Minute)
	st.snap.mu.Unlock()

	putFile(t, st.rootDir, "old/b.txt", "b")
	putFile(t, st.rootDir, "recent/b.txt", "b")
	_, base := st.Journal().State()
	st.RescanOnce(context.Background())
	if got := eventPaths(st, base); fmt.Sprint(got) != "[add /recent/b.txt]" {
		t.Fatalf("events = %v", got)
	}
	st.snap.mu.Lock()
	_, stillThere := st.snap.dirs["/old"]
	st.snap.mu.Unlock()
	if stillThere {
		t.Fatal("the stale snapshot was kept")
	}
}

func TestRescan_ACachedAnswerCountsAsListingTheFolder(t *testing.T) {
	st := newInternalStorage(t)
	putFile(t, st.rootDir, "d/a.txt", "a")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(st.rootDir, "d"), old, old); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.ListDir("/d", false, "", 0); err != nil {
		t.Fatal(err)
	}
	st.snap.mu.Lock()
	st.snap.dirs["/d"].listedAt = time.Now().Add(-50 * time.Minute)
	st.snap.mu.Unlock()
	if _, _, _, ok := st.CachedListETag("/d", false, "", 0); !ok {
		t.Fatal("not cached")
	}
	st.snap.mu.Lock()
	age := time.Since(st.snap.dirs["/d"].listedAt)
	st.snap.mu.Unlock()
	if age > time.Minute {
		t.Fatalf("a 304 served from the cache did not refresh the listing time (%v ago)", age)
	}
}

func TestRescan_SnapshotsAreBounded(t *testing.T) {
	st := newInternalStorage(t)
	for i := 0; i < rescanMaxDirs+300; i++ {
		st.observeListing(fmt.Sprintf("/dir%d", i), []FileInfo{{Name: "a"}, {Name: "b"}}, 0)
	}
	st.snap.mu.Lock()
	defer st.snap.mu.Unlock()
	if len(st.snap.dirs) > rescanMaxDirs {
		t.Fatalf("%d folders watched, cap is %d", len(st.snap.dirs), rescanMaxDirs)
	}
	count := 0
	for _, ds := range st.snap.dirs {
		count += len(ds.entries)
	}
	if count != st.snap.total {
		t.Fatalf("entry count %d does not match the total %d", count, st.snap.total)
	}
}

func TestRescan_ARenamedFolderKeepsItsBaseline(t *testing.T) {
	st := newInternalStorage(t)
	putFile(t, st.rootDir, "a/inner/x.txt", "x")
	for _, d := range []string{"/", "/a", "/a/inner"} {
		if _, _, _, err := st.ListDir(d, false, "", 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Rename(bg, "/a", "/b", ""); err != nil {
		t.Fatal(err)
	}
	_, base := st.Journal().State()
	st.RescanOnce(context.Background())
	if got := eventPaths(st, base); len(got) != 0 {
		t.Fatalf("renaming a folder made the rescan report %v", got)
	}
	// the moved snapshot still watches the folder at its new place
	putFile(t, st.rootDir, "b/inner/y.txt", "y")
	st.RescanOnce(context.Background())
	t.Logf("events at the new place = %v", eventPaths(st, base))
	if got := eventPaths(st, base); fmt.Sprint(got) != "[change /b/inner add /b/inner/y.txt]" {
		t.Fatalf("events at the new place = %v, want the new file and its folder's changed entry", got)
	}
}
