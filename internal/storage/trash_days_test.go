package storage

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

const day = int64(24 * 3600)

// trashFor is a storage that keeps deleted files for so many days.
func trashFor(t *testing.T, root string, days int) *Storage {
	t.Helper()
	st, err := New(Options{RootDir: root, TrashDir: filepath.Join(root, ".trash"), TrashTTLDays: days})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// putDeleted puts a file into st's trash that was deleted age days ago, when it
// was promised to stay for promised days (0: a manifest without that date).
func putDeleted(t *testing.T, st *Storage, age, promised int64) TrashItem {
	t.Helper()
	item := TrashItem{ID: generateTrashID("old.txt"), Name: "old.txt", OriginalPath: "/old.txt", DeletedAt: time.Now().Unix() - age*day}
	if promised > 0 {
		item.ExpiresAt = item.DeletedAt + promised*day
	}
	meta, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string][]byte{filepath.Join(st.trashDir, item.ID): []byte("data"), st.getTrashManifestPath(item.ID): meta} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return item
}

// Of the date a file was given when it was deleted and the days that are set
// now, the later counts: for the cleaner, and for the list people see.
func TestTrashKeepsAFileUntilTheLaterDate(t *testing.T) {
	tests := map[string]struct {
		age, promised int64
		days          int
		wantDays      int64 // from the day it was deleted
		gone          bool
	}{
		"more days also count for what is there": {age: 40, promised: 30, days: 365, wantDays: 365},
		"fewer days never shorten a promise":     {age: 40, promised: 365, days: 30, wantDays: 365},
		"both dates have passed":                 {age: 400, promised: 30, days: 365, wantDays: 365, gone: true},
		"the same days, not yet":                 {age: 29, promised: 30, days: 30, wantDays: 30},
		"the same days, passed":                  {age: 31, promised: 30, days: 30, wantDays: 30, gone: true},
		"a number too large for a date":          {age: 40, promised: 30, days: math.MaxInt, wantDays: longestTrashDays},
		"no days set":                            {age: 29, promised: 1, days: 0, wantDays: 30},
		"no date in an old manifest, not yet":    {age: 10, days: 30, wantDays: 30},
		"no date in an old manifest, passed":     {age: 31, days: 30, wantDays: 30, gone: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			st := trashFor(t, t.TempDir(), tt.days)
			item := putDeleted(t, st, tt.age, tt.promised)
			listed, err := st.ListTrash()
			if err != nil || len(listed) != 1 {
				t.Fatalf("ListTrash = %+v, %v", listed, err)
			}
			if got := (listed[0].ExpiresAt - item.DeletedAt) / day; got != tt.wantDays {
				t.Errorf("the list says it stays %d days, want %d", got, tt.wantDays)
			}
			if gone := st.PurgeExpiredTrash() == 1; gone != tt.gone {
				t.Errorf("removed for good = %v, want %v", gone, tt.gone)
			}
		})
	}
}

// The days change while the server runs: what is deleted afterwards gets the new
// date, and what the cleaner looks at next stays or goes by them.
func TestSetTrashDaysTakesEffectAtOnce(t *testing.T) {
	root := t.TempDir()
	st := trashFor(t, root, 1)
	putDeleted(t, st, 2, 1)
	st.SetTrashDays(365)
	if n := st.PurgeExpiredTrash(); n != 0 || st.TrashDays() != 365 {
		t.Fatalf("removed %d with %d days set", n, st.TrashDays())
	}

	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	item, err := st.MoveToTrash(t.Context(), "/new.txt", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := (item.ExpiresAt - item.DeletedAt) / day; got != 365 {
		t.Errorf("a file deleted now is promised %d days, want 365", got)
	}
	st.SetTrashDays(7)
	listed, err := st.ListTrash()
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range listed {
		if it.ID == item.ID && it.ExpiresAt != item.ExpiresAt {
			t.Errorf("fewer days changed a promise: %d, want %d", it.ExpiresAt, item.ExpiresAt)
		}
	}
}

// The setting changes while the cleaner and the list work (run with -race).
func TestSetTrashDaysWhileTheTrashIsUsed(t *testing.T) {
	st := trashFor(t, t.TempDir(), 30)
	putDeleted(t, st, 1, 30)
	var wg sync.WaitGroup
	for _, use := range []func(){
		func() { st.SetTrashDays(60) },
		func() { st.PurgeExpiredTrash() },
		func() { _, _ = st.ListTrash() },
	} {
		wg.Go(func() {
			for range 50 {
				use()
			}
		})
	}
	wg.Wait()
	if n, err := st.TrashCount(); err != nil || n != 1 {
		t.Fatalf("TrashCount = %d, %v", n, err)
	}
}
