package storage_test

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"cloudvault/internal/storage"
	"cloudvault/internal/storage/itemindex"
)

// The rescan finds what was done to the storage folder outside the API (a `mv`
// or `cp -a` on the server machine, an editor's save). With item IDs on, what it
// finds carries IDs and a move is one `rename`.

func mv(t *testing.T, root, from, to string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(filepath.Join(root, to)), 0o755))
	must(t, os.Rename(filepath.Join(root, from), filepath.Join(root, to)))
}

// copyWithAttrs is what `cp -a` does to a file: the bytes and the extended attributes.
func copyWithAttrs(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	must(t, err)
	must(t, os.WriteFile(dst, data, 0o644))
	copyAttrs(t, src, dst)
}

func copyAttrs(t *testing.T, src, dst string) {
	t.Helper()
	buf := make([]byte, 64)
	n, err := unix.Lgetxattr(src, itemindex.IDAttr, buf)
	if err != nil {
		return // no attribute to copy (the file system or the file has none)
	}
	must(t, unix.Lsetxattr(dst, itemindex.IDAttr, buf[:n], 0))
}

func attrOf(path string) string {
	buf := make([]byte, 64)
	n, err := unix.Lgetxattr(path, itemindex.IDAttr, buf)
	if err != nil {
		return ""
	}
	return string(buf[:n])
}

// dirIDOf is the ID of a folder, given one if the index had none yet (listing an
// empty folder does not).
func dirIDOf(t *testing.T, st *storage.Storage, rel string) string {
	t.Helper()
	id := st.ItemRefAt(rel).ID
	if !itemindex.ValidID(id) {
		t.Fatalf("%s has no item id", rel)
	}
	return id
}

func rowOf(t *testing.T, st *storage.Storage, id string) itemindex.Item {
	t.Helper()
	row, ok, err := st.ItemIndex().Get(id)
	if err != nil || !ok {
		t.Fatalf("the index has no row for %q (ok=%v err=%v)", id, ok, err)
	}
	return row
}

// onlyEvent fails unless there is exactly one event.
func onlyEvent(t *testing.T, evs []storage.ChangeEvent) storage.ChangeEvent {
	t.Helper()
	if len(evs) != 1 {
		t.Fatalf("want exactly one event, got [%s]", brief(evs))
	}
	return evs[0]
}

// requireEventsNameKnownIDs fails when an event names an ID (or a folder ID)
// that the index does not hold.
func requireEventsNameKnownIDs(t *testing.T, st *storage.Storage, evs []storage.ChangeEvent) {
	t.Helper()
	x := st.ItemIndex()
	for _, ev := range evs {
		for _, id := range []string{ev.ID, ev.ParentID, ev.FromParentID} {
			if id == "" {
				continue
			}
			if _, ok, err := x.Get(id); err != nil || !ok {
				t.Errorf("event %s %s names the id %q, which the index lacks", ev.Op, ev.Path, id)
			}
		}
	}
}

func TestRescanIDs_AMoveInsideOneFolderIsOneRenameWithTheSameID(t *testing.T) {
	st, root := newIDStorage(t)
	write(t, root, "d/a.txt", "aaa")
	listed(t, st, "/d")
	id, dirID := idOf(t, st, "/d/a.txt"), idOf(t, st, "/d")

	mv(t, root, "d/a.txt", "d/b.txt")
	evs := eventsAfter(t, st, func() { rescan(st) })
	ev := onlyEvent(t, evs)
	wantEvents(t, evs, "rename /d/b.txt <- /d/a.txt")
	if ev.ID != id || ev.ParentID != dirID || ev.FromParentID != dirID || ev.IsDir {
		t.Fatalf("rename = %+v, want id %s in folder %s", ev, id, dirID)
	}
	if got := idOf(t, st, "/d/b.txt"); got != id {
		t.Fatalf("the moved file has the id %s, want %s", got, id)
	}
	row := rowOf(t, st, id)
	if row.Name != "b.txt" || row.ParentID != dirID || row.State != itemindex.StateLive {
		t.Fatalf("row after the move = %+v", row)
	}
	requireEventsNameKnownIDs(t, st, evs)
	wantEvents(t, eventsAfter(t, st, func() { rescan(st) })) // found once
	requireIndexMatchesDiskAfterRescan(t, st, root)
}

func TestRescanIDs_AMoveBetweenTwoWatchedFoldersIsOneRename(t *testing.T) {
	// both directions: the folder the item left is read before and after the
	// folder it arrived in
	for _, tc := range []struct{ name, from, to string }{
		{"into the folder read later", "d1/a.txt", "d2/a.txt"},
		{"into the folder read first", "d2/a.txt", "d1/a.txt"},
		{"under another name", "d1/a.txt", "d2/z.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, root := newIDStorage(t)
			write(t, root, tc.from, "aaa")
			must(t, os.MkdirAll(filepath.Join(root, "d1"), 0o755))
			must(t, os.MkdirAll(filepath.Join(root, "d2"), 0o755))
			listed(t, st, "/d1", "/d2")
			id := idOf(t, st, "/"+tc.from)
			fromDir := dirIDOf(t, st, "/"+filepath.Dir(tc.from))
			toDir := dirIDOf(t, st, "/"+filepath.Dir(tc.to))

			mv(t, root, tc.from, tc.to)
			evs := eventsAfter(t, st, func() { rescan(st) })
			ev := onlyEvent(t, evs)
			if ev.Op != storage.OpRename || ev.Path != "/"+tc.to || ev.From != "/"+tc.from {
				t.Fatalf("event = %s, want a rename", brief(evs))
			}
			if ev.ID != id || ev.ParentID != toDir || ev.FromParentID != fromDir {
				t.Fatalf("rename = %+v, want id %s from folder %s into %s", ev, id, fromDir, toDir)
			}
			requireEventsNameKnownIDs(t, st, evs)
			wantEvents(t, eventsAfter(t, st, func() { rescan(st) }))
			requireIndexMatchesDiskAfterRescan(t, st, root)
		})
	}
}

func TestRescanIDs_AMovedFolderIsOneRenameAndTheSnapshotsFollowIt(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{"inside one folder", "d1/sub", "d1/sub2"},
		{"across two folders", "d1/sub", "d2/sub"},
		{"across, read in the other order", "d2/sub", "d1/sub"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, root := newIDStorage(t)
			write(t, root, tc.from+"/c.txt", "ccc")
			write(t, root, tc.from+"/inner/e.txt", "eee")
			must(t, os.MkdirAll(filepath.Join(root, "d1"), 0o755))
			must(t, os.MkdirAll(filepath.Join(root, "d2"), 0o755))
			// the folder itself and the one below it are watched too
			listed(t, st, "/d1", "/d2", "/"+tc.from, "/"+tc.from+"/inner")
			dirIDOf(t, st, "/d1")
			dirIDOf(t, st, "/d2")
			id := idOf(t, st, "/"+tc.from)
			childID := idOf(t, st, "/"+tc.from+"/c.txt")
			deepID := idOf(t, st, "/"+tc.from+"/inner/e.txt")

			mv(t, root, tc.from, tc.to)
			evs := eventsAfter(t, st, func() { rescan(st) })
			ev := onlyEvent(t, evs)
			if ev.Op != storage.OpRename || ev.Path != "/"+tc.to || ev.From != "/"+tc.from || !ev.IsDir || ev.ID != id {
				t.Fatalf("event = %+v, want one rename of the folder %s", ev, id)
			}
			if ev.ParentID != dirIDOf(t, st, "/"+filepath.Dir(tc.to)) || ev.FromParentID == "" {
				t.Fatalf("rename lacks the folders: %+v", ev)
			}
			// nothing below it was touched: the rows still point at the folder
			if got := idOf(t, st, "/"+tc.to+"/c.txt"); got != childID {
				t.Fatalf("child id = %s, want %s", got, childID)
			}
			if got := idOf(t, st, "/"+tc.to+"/inner/e.txt"); got != deepID {
				t.Fatalf("deep id = %s, want %s", got, deepID)
			}
			requireEventsNameKnownIDs(t, st, evs)
			wantEvents(t, eventsAfter(t, st, func() { rescan(st) }))

			// the snapshots of the folder and of the one below it moved with it:
			// a new file there is found at the new path, and the old path is quiet
			write(t, root, tc.to+"/inner/new.txt", "n")
			evs = eventsAfter(t, st, func() { rescan(st) })
			var found bool
			for _, e := range evs {
				if e.Op == storage.OpAdd && e.Path == "/"+tc.to+"/inner/new.txt" && e.ID != "" {
					found = true
				}
				if e.Op == storage.OpRemove || e.Op == storage.OpRename {
					t.Fatalf("unexpected %s %s after the move: [%s]", e.Op, e.Path, brief(evs))
				}
			}
			if !found {
				t.Fatalf("the new file below the moved folder was not found at its new path: [%s]", brief(evs))
			}
			requireIndexMatchesDiskAfterRescan(t, st, root)
		})
	}
}

func TestRescanIDs_AMoveIntoAnUnwatchedFolderIsARemoveAndTheRowIsLostNotRetired(t *testing.T) {
	st, root := newIDStorage(t)
	write(t, root, "w/a.txt", "aaa")
	must(t, os.MkdirAll(filepath.Join(root, "u"), 0o755))
	must(t, os.MkdirAll(filepath.Join(root, "later"), 0o755))
	listed(t, st, "/w")
	dirIDOf(t, st, "/u")
	id, wID := idOf(t, st, "/w/a.txt"), dirIDOf(t, st, "/w")

	mv(t, root, "w/a.txt", "u/a.txt")
	evs := eventsAfter(t, st, func() { rescan(st) })
	ev := onlyEvent(t, evs)
	if ev.Op != storage.OpRemove || ev.Path != "/w/a.txt" || ev.ID != id || ev.ParentID != wID {
		t.Fatalf("event = %+v, want a remove of /w/a.txt with id %s", ev, id)
	}
	if row := rowOf(t, st, id); row.State != itemindex.StateLost {
		t.Fatalf("the row of the item that left is in state %d, want lost (%d): it must not be retired", row.State, itemindex.StateLost)
	}
	requireEventsNameKnownIDs(t, st, evs)

	// the item turns up in a folder that is watched by now: the same ID comes
	// back, and since the remove was already sent that is an add
	listed(t, st, "/later")
	laterID := dirIDOf(t, st, "/later")
	mv(t, root, "u/a.txt", "later/b.txt")
	evs = eventsAfter(t, st, func() { rescan(st) })
	ev = onlyEvent(t, evs)
	if ev.Op != storage.OpAdd || ev.Path != "/later/b.txt" || ev.ID != id || ev.ParentID != laterID {
		t.Fatalf("event = %+v, want an add of /later/b.txt with the old id %s", ev, id)
	}
	row := rowOf(t, st, id)
	if row.State != itemindex.StateLive || row.Name != "b.txt" || row.ParentID != laterID {
		t.Fatalf("row after it came back = %+v", row)
	}
	requireEventsNameKnownIDs(t, st, evs)
	requireIndexMatchesDiskAfterRescan(t, st, root)
}

func TestRescanIDs_ListingTheFolderItWentIntoAnnouncesTheItemBackWithTheSameID(t *testing.T) {
	st, root := newIDStorage(t)
	write(t, root, "w/a.txt", "aaa")
	must(t, os.MkdirAll(filepath.Join(root, "u"), 0o755))
	listed(t, st, "/w")
	id := idOf(t, st, "/w/a.txt")
	uID := dirIDOf(t, st, "/u")
	st.ForgetListing("/u")

	mv(t, root, "w/a.txt", "u/a.txt")
	wantEvents(t, eventsAfter(t, st, func() { rescan(st) }), "remove /w/a.txt")

	// the listing brings the lost row back; the feed must say so, once
	var items []storage.FileInfo
	evs := eventsAfter(t, st, func() {
		var err error
		items, _, _, err = st.ListDir("/u", false, "", 0)
		must(t, err)
		rescan(st)
	})
	if len(items) != 1 || items[0].ID != id {
		t.Fatalf("listing /u = %+v, want the item with its old id %s", items, id)
	}
	ev := onlyEvent(t, evs)
	if ev.Op != storage.OpAdd || ev.Path != "/u/a.txt" || ev.ID != id || ev.ParentID != uID {
		t.Fatalf("event = %+v, want an add of /u/a.txt with the old id %s", ev, id)
	}
	if row := rowOf(t, st, id); row.State != itemindex.StateLive || row.Name != "a.txt" || row.ParentID != uID {
		t.Fatalf("row after the listing = %+v", row)
	}
	requireEventsNameKnownIDs(t, st, evs)
	// the listing is the baseline now and /u is watched: nothing more
	wantEvents(t, eventsAfter(t, st, func() { rescan(st) }))
	write(t, root, "u/later.txt", "l")
	wantEvents(t, eventsAfter(t, st, func() { rescan(st) }), "add /u/later.txt")
	requireIndexMatchesDiskAfterRescan(t, st, root)
}

func TestRescanIDs_ListingAMovedItemBeforeTheRescanIsOneRename(t *testing.T) {
	for _, dir := range []bool{false, true} {
		name := "file"
		if dir {
			name = "folder"
		}
		t.Run(name, func(t *testing.T) {
			st, root := newIDStorage(t)
			if dir {
				write(t, root, "w/a/c.txt", "ccc")
			} else {
				write(t, root, "w/a", "aaa")
			}
			must(t, os.MkdirAll(filepath.Join(root, "u"), 0o755))
			listed(t, st, "/w")
			if dir {
				listed(t, st, "/w/a")
			}
			id, wID := idOf(t, st, "/w/a"), dirIDOf(t, st, "/w")
			uID := dirIDOf(t, st, "/u")
			st.ForgetListing("/u")

			mv(t, root, "w/a", "u/a")
			var items []storage.FileInfo
			evs := eventsAfter(t, st, func() {
				var err error
				items, _, _, err = st.ListDir("/u", false, "", 0)
				must(t, err)
				rescan(st)
				rescan(st)
			})
			if len(items) != 1 || items[0].ID != id {
				t.Fatalf("listing /u = %+v, want the item with its id %s", items, id)
			}
			ev := onlyEvent(t, evs)
			if ev.Op != storage.OpRename || ev.Path != "/u/a" || ev.From != "/w/a" || ev.ID != id || ev.ParentID != uID || ev.FromParentID != wID || ev.IsDir != dir {
				t.Fatalf("event = %+v, want one rename of %s from /w/a to /u/a", ev, id)
			}
			requireEventsNameKnownIDs(t, st, evs)
			requireIndexMatchesDiskAfterRescan(t, st, root)
		})
	}
}

func TestRescanIDs_ListingAFolderThatReplacedAFileAnnouncesBoth(t *testing.T) {
	st, root := newIDStorage(t)
	write(t, root, "d/f.txt", "the first version")
	listed(t, st, "/d")
	oldID, dirID := idOf(t, st, "/d/f.txt"), idOf(t, st, "/d")

	write(t, root, "d/f.txt.swp", "the second version, longer")
	mv(t, root, "d/f.txt.swp", "d/f.txt")
	var items []storage.FileInfo
	evs := eventsAfter(t, st, func() {
		var err error
		items, _, _, err = st.ListDir("/d", false, "", 0)
		must(t, err)
		rescan(st)
	})
	wantEvents(t, evs, "remove /d/f.txt", "add /d/f.txt")
	if evs[0].ID != oldID || evs[0].ParentID != dirID || evs[1].ID == oldID || evs[1].ID != items[0].ID || evs[1].ParentID != dirID {
		t.Fatalf("events = %+v / %+v, listing %+v", evs[0], evs[1], items)
	}
	requireEventsNameKnownIDs(t, st, evs)
	requireIndexMatchesDiskAfterRescan(t, st, root)
}

func TestRescanIDs_AMoveFromAFolderNobodyWatchesStillKeepsTheID(t *testing.T) {
	st, root := newIDStorage(t)
	write(t, root, "w/a.txt", "aaa")
	must(t, os.MkdirAll(filepath.Join(root, "d"), 0o755))
	listed(t, st, "/w") // the index learns the file
	id := idOf(t, st, "/w/a.txt")
	listed(t, st, "/d")
	// /w is not watched in this round (it was listed too long ago)
	st.ForgetListing("/w")

	mv(t, root, "w/a.txt", "d/a.txt")
	evs := eventsAfter(t, st, func() { rescan(st) })
	ev := onlyEvent(t, evs)
	if ev.Op != storage.OpRename || ev.From != "/w/a.txt" || ev.Path != "/d/a.txt" || ev.ID != id {
		t.Fatalf("event = %+v, want a rename of %s", ev, id)
	}
	requireEventsNameKnownIDs(t, st, evs)
}

func TestRescanIDs_AFileFromOutsideGetsAnIDAndKeepsItsETag(t *testing.T) {
	st, root := newIDStorage(t)
	write(t, root, "d/seed.txt", "s")
	listed(t, st, "/d")
	dirID := idOf(t, st, "/d")

	write(t, root, "d/new.txt", "fresh")
	before, err := os.Stat(filepath.Join(root, "d", "new.txt"))
	must(t, err)
	evs := eventsAfter(t, st, func() { rescan(st) })
	ev := onlyEvent(t, evs)
	if ev.Op != storage.OpAdd || ev.Path != "/d/new.txt" || !itemindex.ValidID(ev.ID) || ev.ParentID != dirID {
		t.Fatalf("event = %+v, want an add with an id in folder %s", ev, dirID)
	}
	after, err := os.Stat(filepath.Join(root, "d", "new.txt"))
	must(t, err)
	if storage.FileETag(before) != storage.FileETag(after) || ev.ETag != storage.FileETag(before) {
		t.Fatalf("tagging changed the ETag: before %s, after %s, event %s", storage.FileETag(before), storage.FileETag(after), ev.ETag)
	}
	if got := st.ItemIDAt("/d/new.txt"); got != ev.ID {
		t.Fatalf("the file carries %q, the event says %q", got, ev.ID)
	}
	if row := rowOf(t, st, ev.ID); row.Name != "new.txt" || row.ParentID != dirID || row.State != itemindex.StateLive {
		t.Fatalf("row = %+v", row)
	}
	requireEventsNameKnownIDs(t, st, evs)

	// and a folder from outside
	must(t, os.MkdirAll(filepath.Join(root, "d", "madedir"), 0o755))
	evs = eventsAfter(t, st, func() { rescan(st) })
	ev = onlyEvent(t, evs)
	if ev.Op != storage.OpAdd || !ev.IsDir || !itemindex.ValidID(ev.ID) || ev.ParentID != dirID {
		t.Fatalf("folder event = %+v", ev)
	}
	requireIndexMatchesDiskAfterRescan(t, st, root)
}

func TestRescanIDs_ACopyMadeWithCpAGetsANewIDAndTheOriginalKeepsItsOwn(t *testing.T) {
	st, root := newIDStorage(t)
	write(t, root, "d/a.txt", "aaa")
	listed(t, st, "/d")
	id := idOf(t, st, "/d/a.txt")

	copyWithAttrs(t, filepath.Join(root, "d", "a.txt"), filepath.Join(root, "d", "a-copy.txt"))
	if got := attrOf(filepath.Join(root, "d", "a-copy.txt")); got != id {
		t.Skipf("this file system does not copy the attribute (%q)", got)
	}
	evs := eventsAfter(t, st, func() { rescan(st) })
	ev := onlyEvent(t, evs)
	if ev.Op != storage.OpAdd || ev.Path != "/d/a-copy.txt" || !itemindex.ValidID(ev.ID) || ev.ID == id {
		t.Fatalf("event = %+v, want an add with a NEW id (the original is %s)", ev, id)
	}
	if got := st.ItemIDAt("/d/a-copy.txt"); got != ev.ID {
		t.Fatalf("the copy carries %q, the event says %q", got, ev.ID)
	}
	if got := st.ItemIDAt("/d/a.txt"); got != id {
		t.Fatalf("the original now has %q, want %q", got, id)
	}
	if row := rowOf(t, st, id); row.Name != "a.txt" || row.State != itemindex.StateLive {
		t.Fatalf("the original's row = %+v", row)
	}
	requireEventsNameKnownIDs(t, st, evs)
	requireIndexMatchesDiskAfterRescan(t, st, root)
}

func TestRescanIDs_ACopyMadeWithCpAIntoAnotherWatchedFolderAlsoGetsANewID(t *testing.T) {
	st, root := newIDStorage(t)
	write(t, root, "d1/a.txt", "aaa")
	must(t, os.MkdirAll(filepath.Join(root, "d2"), 0o755))
	listed(t, st, "/d1", "/d2")
	id := idOf(t, st, "/d1/a.txt")

	copyWithAttrs(t, filepath.Join(root, "d1", "a.txt"), filepath.Join(root, "d2", "a.txt"))
	evs := eventsAfter(t, st, func() { rescan(st) })
	ev := onlyEvent(t, evs)
	if ev.Op != storage.OpAdd || ev.Path != "/d2/a.txt" || ev.ID == id || !itemindex.ValidID(ev.ID) {
		t.Fatalf("event = %+v, want an add with a new id", ev)
	}
	if got := st.ItemIDAt("/d1/a.txt"); got != id {
		t.Fatalf("the original has %q, want %q", got, id)
	}
	requireIndexMatchesDiskAfterRescan(t, st, root)
}

func TestRescanIDs_ReplacingAFileByRenameIsARemoveOfTheOldIDThenAnAddOfANewOne(t *testing.T) {
	st, root := newIDStorage(t)
	write(t, root, "d/f.txt", "the first version")
	listed(t, st, "/d")
	oldID, dirID := idOf(t, st, "/d/f.txt"), idOf(t, st, "/d")

	// an editor's save: write a new file, rename it over the old one
	write(t, root, "d/f.txt.swp", "the second version, longer")
	mv(t, root, "d/f.txt.swp", "d/f.txt")
	evs := eventsAfter(t, st, func() { rescan(st) })
	wantEvents(t, evs, "remove /d/f.txt", "add /d/f.txt")
	rm, add := evs[0], evs[1]
	if rm.ID != oldID || rm.ParentID != dirID {
		t.Fatalf("remove = %+v, want the old id %s", rm, oldID)
	}
	if !itemindex.ValidID(add.ID) || add.ID == oldID || add.ParentID != dirID || add.Size != int64(len("the second version, longer")) {
		t.Fatalf("add = %+v, want a new id in folder %s", add, dirID)
	}
	if got := st.ItemIDAt("/d/f.txt"); got != add.ID {
		t.Fatalf("the file carries %q, the event says %q", got, add.ID)
	}
	if row := rowOf(t, st, oldID); row.State == itemindex.StateGone {
		t.Fatalf("the old id was retired by a rescan")
	}
	requireEventsNameKnownIDs(t, st, evs)
	wantEvents(t, eventsAfter(t, st, func() { rescan(st) }))
	requireIndexMatchesDiskAfterRescan(t, st, root)
}

func TestRescanIDs_AFileChangedInPlaceIsAChangeWithItsID(t *testing.T) {
	st, root := newIDStorage(t)
	write(t, root, "d/f.txt", "one")
	listed(t, st, "/d")
	id := idOf(t, st, "/d/f.txt")

	f, err := os.OpenFile(filepath.Join(root, "d", "f.txt"), os.O_WRONLY|os.O_APPEND, 0)
	must(t, err)
	_, err = f.WriteString(" and more")
	must(t, err)
	must(t, f.Close())
	evs := eventsAfter(t, st, func() { rescan(st) })
	ev := onlyEvent(t, evs)
	if ev.Op != storage.OpChange || ev.ID != id || ev.ParentID != idOf(t, st, "/d") {
		t.Fatalf("event = %+v, want a change of %s", ev, id)
	}
	requireIndexMatchesDiskAfterRescan(t, st, root)
}

func TestRescanIDs_AFileMovedOverAnotherIsARemoveOfTheReplacedAndARenameOfTheMoved(t *testing.T) {
	st, root := newIDStorage(t)
	write(t, root, "d/a.txt", "aaa")
	write(t, root, "d/b.txt", "bbbbbb")
	listed(t, st, "/d")
	aID, bID := idOf(t, st, "/d/a.txt"), idOf(t, st, "/d/b.txt")

	mv(t, root, "d/b.txt", "d/a.txt") // mv b a
	evs := eventsAfter(t, st, func() { rescan(st) })
	wantEvents(t, evs, "remove /d/a.txt", "rename /d/a.txt <- /d/b.txt")
	if evs[0].ID != aID || evs[1].ID != bID {
		t.Fatalf("ids = %s, %s; want the replaced %s then the moved %s", evs[0].ID, evs[1].ID, aID, bID)
	}
	requireEventsNameKnownIDs(t, st, evs)
	if got := st.ItemIDAt("/d/a.txt"); got != bID {
		t.Fatalf("/d/a.txt carries %q, want the moved file's %q", got, bID)
	}
	requireIndexMatchesDiskAfterRescan(t, st, root)
}

func TestRescanIDs_WithoutAttributesAMoveIsStillOneRenameByInode(t *testing.T) {
	st, root := newIDStorage(t, noXattr)
	write(t, root, "d1/a.txt", "aaa")
	write(t, root, "d1/sub/c.txt", "ccc")
	must(t, os.MkdirAll(filepath.Join(root, "d2"), 0o755))
	listed(t, st, "/d1", "/d1/sub", "/d2")
	id, subID := idOf(t, st, "/d1/a.txt"), idOf(t, st, "/d1/sub")

	mv(t, root, "d1/a.txt", "d2/moved.txt")
	evs := eventsAfter(t, st, func() { rescan(st) })
	ev := onlyEvent(t, evs)
	if ev.Op != storage.OpRename || ev.Path != "/d2/moved.txt" || ev.From != "/d1/a.txt" || ev.ID != id {
		t.Fatalf("event = %+v, want a rename of %s", ev, id)
	}
	requireEventsNameKnownIDs(t, st, evs)

	mv(t, root, "d1/sub", "d2/sub")
	evs = eventsAfter(t, st, func() { rescan(st) })
	ev = onlyEvent(t, evs)
	if ev.Op != storage.OpRename || ev.Path != "/d2/sub" || ev.ID != subID || !ev.IsDir {
		t.Fatalf("folder event = %+v, want a rename of %s", ev, subID)
	}
	if got := st.ItemIDAt("/d2/sub/c.txt"); got == "" {
		t.Fatalf("the child lost its id")
	}

	// a new file gets an ID that lives in the index
	write(t, root, "d2/new.txt", "n")
	evs = eventsAfter(t, st, func() { rescan(st) })
	ev = onlyEvent(t, evs)
	if ev.Op != storage.OpAdd || !itemindex.ValidID(ev.ID) {
		t.Fatalf("new file event = %+v", ev)
	}
	requireEventsNameKnownIDs(t, st, evs)
	requireIndexMatchesDiskAfterRescan(t, st, root)
}

func TestRescanIDs_NoEventEverNamesAnIDTheIndexLacks(t *testing.T) {
	st, root := newIDStorage(t)
	for _, n := range []string{"a", "b", "c", "keep"} {
		write(t, root, "d1/"+n+".txt", n+n)
		write(t, root, "d2/"+n+".txt", n)
	}
	write(t, root, "d1/dir/x.txt", "x")
	listed(t, st, "/d1", "/d2", "/d1/dir")

	mv(t, root, "d1/a.txt", "d2/a-moved.txt")
	mv(t, root, "d2/b.txt", "d1/b-moved.txt")
	must(t, os.Remove(filepath.Join(root, "d1", "c.txt")))
	mv(t, root, "d2/c.txt", "elsewhere/c.txt") // an unwatched folder
	mv(t, root, "d1/dir", "d2/dir")
	write(t, root, "d1/brand-new.txt", "new")
	copyWithAttrs(t, filepath.Join(root, "d1", "keep.txt"), filepath.Join(root, "d2", "keep-copy.txt"))
	write(t, root, "d2/keep.txt.swp", "swapped in")
	mv(t, root, "d2/keep.txt.swp", "d2/keep.txt")

	for round := 0; round < 3; round++ {
		evs := eventsAfter(t, st, func() { rescan(st) })
		requireEventsNameKnownIDs(t, st, evs)
		if round > 0 && len(evs) != 0 {
			t.Fatalf("round %d found again: [%s]", round, brief(evs))
		}
		if round == 0 && len(evs) == 0 {
			t.Fatal("the first round found nothing")
		}
		for _, ev := range evs {
			if ev.ID == "" && ev.Op != storage.OpChange {
				t.Errorf("%s %s has no id", ev.Op, ev.Path)
			}
		}
	}
}

// cpTreeWithAttrs is `cp -a dir copy`: the folders, the files and their attributes.
func cpTreeWithAttrs(t *testing.T, src, dst string) {
	t.Helper()
	must(t, filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		if d.IsDir() {
			if err := os.MkdirAll(to, 0o755); err != nil {
				return err
			}
		} else {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if err := os.WriteFile(to, data, 0o644); err != nil {
				return err
			}
		}
		copyAttrs(t, p, to)
		return nil
	}))
}

func TestRescanIDs_ListingACopiedFolderDoesNotTakeTheOriginalsIDs(t *testing.T) {
	st, root := newIDStorage(t)
	write(t, root, "d/sub/c.txt", "ccc")
	write(t, root, "d/sub/in/e.txt", "eee")
	listed(t, st, "/d", "/d/sub", "/d/sub/in")
	subID, cID, eID := idOf(t, st, "/d/sub"), idOf(t, st, "/d/sub/c.txt"), idOf(t, st, "/d/sub/in/e.txt")

	cpTreeWithAttrs(t, filepath.Join(root, "d", "sub"), filepath.Join(root, "d", "sub2"))
	evs := eventsAfter(t, st, func() { rescan(st) })
	ev := onlyEvent(t, evs)
	if ev.Op != storage.OpAdd || ev.Path != "/d/sub2" || !ev.IsDir || ev.ID == subID || !itemindex.ValidID(ev.ID) {
		t.Fatalf("event = %+v, want an add of the copy with a new id", ev)
	}

	// the copy's files still carry the originals' marks until somebody looks
	// at them; looking must not move the originals' rows
	for _, d := range []string{"/d/sub2", "/d/sub2/in"} {
		listed(t, st, d)
	}
	if got := idOf(t, st, "/d/sub2/c.txt"); got == cID {
		t.Fatalf("the copied file kept the original's id %s", cID)
	}
	if got := idOf(t, st, "/d/sub2/in/e.txt"); got == eID {
		t.Fatalf("the copied deep file kept the original's id %s", eID)
	}
	for rel, id := range map[string]string{"/d/sub": subID, "/d/sub/c.txt": cID, "/d/sub/in/e.txt": eID} {
		if got := st.ItemIDAt(rel); got != id {
			t.Fatalf("%s has %q, want %q", rel, got, id)
		}
		if p, state := pathFromIndex(t, st, id); p != rel || state != itemindex.StateLive {
			t.Fatalf("the index puts %s at %s (state %d), want %s", id, p, state, rel)
		}
	}
	requireIndexMatchesDiskAfterRescan(t, st, root)
}

func TestRescanIDs_RacingWithTheAPIAndOutsideMovesKeepsTheIndexTrue(t *testing.T) {
	st, root := newIDStorage(t)
	for _, d := range []string{"a", "b", "c", "out"} {
		write(t, root, d+"/seed.txt", "s")
	}
	for i := 0; i < 20; i++ {
		write(t, root, "out/x"+string(rune('a'+i))+".txt", "x")
	}
	listed(t, st, "/", "/a", "/b", "/c", "/out")

	stop := make(chan struct{})
	var bg2 sync.WaitGroup
	bg2.Add(1)
	go func() {
		defer bg2.Done()
		for {
			select {
			case <-stop:
				return
			default:
				rescan(st)
			}
		}
	}()
	var workers sync.WaitGroup
	for w, d := range []string{"/a", "/b", "/c"} {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := 0; i < 40; i++ {
				name := d + "/f" + string(rune('a'+w)) + "-" + string(rune('A'+i%26)) + string(rune('0'+i/26))
				if err := st.CreateFile(bg, name, []byte("x")); err != nil {
					t.Error(err)
					return
				}
				if i%3 == 0 {
					if _, err := st.Rename(bg, name, name+".r", ""); err != nil {
						t.Error(err)
					}
				}
				listed(t, st, d)
			}
		}()
	}
	workers.Add(1)
	go func() { // somebody on the server machine, meanwhile
		defer workers.Done()
		for i := 0; i < 20; i++ {
			n := "out/x" + string(rune('a'+i)) + ".txt"
			if i%2 == 0 {
				_ = os.Rename(filepath.Join(root, n), filepath.Join(root, n+".moved"))
			} else {
				_ = os.Rename(filepath.Join(root, n), filepath.Join(root, "a", filepath.Base(n)))
			}
			time.Sleep(2 * time.Millisecond)
		}
	}()
	workers.Wait()
	close(stop)
	bg2.Wait()

	listed(t, st, "/", "/a", "/b", "/c", "/out")
	var evs []storage.ChangeEvent
	for i := 0; i < 3; i++ {
		evs = eventsAfter(t, st, func() { rescan(st) })
	}
	if len(evs) != 0 {
		t.Fatalf("a quiet rescan still found changes: %s", brief(evs))
	}
	requireEventsNameKnownIDs(t, st, allEvents(t, st))
	requireIndexMatchesDiskAfterRescan(t, st, root)
}
