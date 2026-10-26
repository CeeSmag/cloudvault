package storage

import (
	"os"
	"path/filepath"
	"testing"
)

// While the index is rebuilt (a walk is running) it cannot be trusted: the
// rescan reports what it finds without IDs, as it did before there were IDs.
func TestRescanIDs_WhileTheIndexIsNotReadyEventsCarryNoIDs(t *testing.T) {
	st := newInternalStorage(t)
	putFile(t, st.rootDir, "d/a.txt", "aaa")
	if _, _, _, err := st.ListDir("/d", false, "", 0); err != nil {
		t.Fatal(err)
	}

	st.nsMu.Lock() // the walk takes this lock for its first batch: it waits here
	if err := st.OpenIndex(IndexOptions{Logf: t.Logf}); err != nil {
		st.nsMu.Unlock()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.CloseIndex() })
	if st.IndexReady() {
		st.nsMu.Unlock()
		t.Fatal("the index is ready although its walk cannot have started")
	}

	if err := os.Rename(filepath.Join(st.rootDir, "d", "a.txt"), filepath.Join(st.rootDir, "d", "b.txt")); err != nil {
		st.nsMu.Unlock()
		t.Fatal(err)
	}
	putFile(t, st.rootDir, "d/new.txt", "n")
	_, base := st.Journal().State()
	st.RescanOnce(bg)
	evs := st.Journal().Read(&base, "", 1<<20).Events
	st.nsMu.Unlock()

	if len(evs) != 3 {
		t.Fatalf("events = %+v, want remove a, add b, add new", evs)
	}
	for _, ev := range evs {
		if ev.ID != "" || ev.ParentID != "" || ev.FromParentID != "" || ev.Op == OpRename {
			t.Errorf("event %s %s carries IDs or is a rename while the index is rebuilt: %+v", ev.Op, ev.Path, ev)
		}
	}
	if err := st.WaitIndex(); err != nil {
		t.Fatal(err)
	}
}
