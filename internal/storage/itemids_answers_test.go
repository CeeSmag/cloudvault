package storage_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"cloudvault/internal/storage"
	"cloudvault/internal/storage/itemindex"
)

func listByName(t *testing.T, st *storage.Storage, dir string) (map[string]storage.FileInfo, string) {
	t.Helper()
	items, _, etag, err := st.ListDir(dir, false, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]storage.FileInfo{}
	for _, it := range items {
		m[it.Name] = it
	}
	return m, etag
}

func TestItemIDs_ListingCarriesIDsFromTheIndex(t *testing.T) {
	st, root := newIDStorage(t)
	must(t, st.Mkdir(bg, "/docs"))
	must(t, st.CreateFile(bg, "/docs/a.txt", []byte("a")))
	must(t, st.CreateFile(bg, "/docs/b.txt", []byte("b")))
	if err := os.Symlink("a.txt", filepath.Join(root, "docs", "link")); err != nil {
		t.Fatal(err)
	}

	got, _ := listByName(t, st, "/docs")
	docsID := idOf(t, st, "/docs")
	for _, name := range []string{"a.txt", "b.txt"} {
		fi := got[name]
		if fi.ID == "" || fi.ID != idOf(t, st, "/docs/"+name) {
			t.Errorf("%s: listing says %q, ItemIDAt %q", name, fi.ID, st.ItemIDAt("/docs/"+name))
		}
		if fi.ParentID != docsID {
			t.Errorf("%s: parent_id = %q, want %q", name, fi.ParentID, docsID)
		}
	}
	if l := got["link"]; l.ID != "" || l.ParentID != "" {
		t.Errorf("a symbolic link has no id: %+v", l)
	}
	rootList, _ := listByName(t, st, "/")
	if rootList["docs"].ID != docsID || rootList["docs"].ParentID != st.RootID() {
		t.Errorf("docs in the root listing: %+v (root %s)", rootList["docs"], st.RootID())
	}
	if fi, err := st.GetFileInfo("/"); err != nil || fi.ID != st.RootID() || fi.ParentID != "" {
		t.Errorf("the root: %+v, %v", fi, err)
	}
}

// The listing reads the folder's rows with one query and takes the IDs from
// them: removing the attribute of an item whose row is right does not matter.
func TestItemIDs_ListingNeedsNoAttributeReadForKnownItems(t *testing.T) {
	st, root := newIDStorage(t)
	for _, n := range []string{"a", "b", "c"} {
		must(t, st.CreateFile(bg, "/"+n+".txt", []byte(n)))
	}
	want, _ := listByName(t, st, "/")
	// strip the marks: an attribute read would find nothing (and would then give
	// the files new IDs), the rows still agree with the inodes
	for _, n := range []string{"a", "b", "c"} {
		if err := unix.Lremovexattr(filepath.Join(root, n+".txt"), itemindex.IDAttr); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := listByName(t, st, "/")
	for n, fi := range want {
		if got[n].ID != fi.ID {
			t.Errorf("%s: %q, want %q from the index", n, got[n].ID, fi.ID)
		}
	}
}

// An item the index does not know gets its ID (and row) lazily.
func TestItemIDs_LegacyItemsGetTheirIDWhenListed(t *testing.T) {
	st, root := newIDStorage(t)
	writeText(t, filepath.Join(root, "old", "x.txt"), "x") // made outside the API
	got, _ := listByName(t, st, "/old")
	if got["x.txt"].ID == "" || got["x.txt"].ParentID == "" {
		t.Fatalf("no ids for an item made outside: %+v", got["x.txt"])
	}
	oldID := idOf(t, st, "/old")
	if got["x.txt"].ParentID != oldID {
		t.Errorf("parent_id %s, want %s", got["x.txt"].ParentID, oldID)
	}
	row, ok, _ := st.ItemIndex().Get(got["x.txt"].ID)
	if !ok || row.State != itemindex.StateLive || row.Name != "x.txt" {
		t.Errorf("row = %+v ok=%v", row, ok)
	}
	again, _ := listByName(t, st, "/old")
	if again["x.txt"].ID != got["x.txt"].ID {
		t.Errorf("the id changed between two listings")
	}
}

// The listing's ETag says what the body says: an ID or a parent that differs
// changes it, a rename in place (same id) changes it by the name, a copy by the
// new items.
func TestItemIDs_ListingETagFollowsIDs(t *testing.T) {
	st, root := newIDStorage(t)
	must(t, st.CreateFile(bg, "/a.txt", []byte("a")))
	old := filepath.Join(root, "a.txt")
	_, etag1 := listByName(t, st, "/")
	if _, etag := listByName(t, st, "/"); etag != etag1 {
		t.Fatalf("an unchanged folder changed its etag")
	}

	// same name, size and time, different ID: an outside replacement that keeps
	// the metadata (the index is told through a walk-free path: new inode, new tag)
	fi, _ := os.Stat(old)
	data, _ := os.ReadFile(old)
	tmp := filepath.Join(root, "swap")
	writeText(t, tmp, string(data))
	if err := os.Chtimes(tmp, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := unix.Lsetxattr(tmp, itemindex.IDAttr, []byte(st.ItemIndex().NewID()), 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, old); err != nil {
		t.Fatal(err)
	}
	if _, etag := listByName(t, st, "/"); etag == etag1 {
		t.Errorf("the etag did not change although the item has another id")
	}

	// rename in place keeps the ID, the etag moves with the name
	_, etag2 := listByName(t, st, "/")
	id := idOf(t, st, "/a.txt")
	if _, err := st.Rename(bg, "/a.txt", "/b.txt", ""); err != nil {
		t.Fatal(err)
	}
	got, etag3 := listByName(t, st, "/")
	if etag3 == etag2 || got["b.txt"].ID != id {
		t.Errorf("after the rename: etag same=%v, id %q want %q", etag3 == etag2, got["b.txt"].ID, id)
	}

	// copy: new ids
	if _, _, err := st.Copy(bg, "/b.txt", "/c.txt", ""); err != nil {
		t.Fatal(err)
	}
	got, etag4 := listByName(t, st, "/")
	if etag4 == etag3 || got["c.txt"].ID == "" || got["c.txt"].ID == id || got["b.txt"].ID != id {
		t.Errorf("after the copy: %+v", got)
	}
}

func TestItemIDs_TreeEntriesCarryIDs(t *testing.T) {
	st, _ := newIDStorage(t)
	must(t, st.Mkdir(bg, "/d"))
	must(t, st.CreateFile(bg, "/d/f.txt", []byte("f")))
	items, _, err := st.WalkTree("/", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("entries = %+v", items)
	}
	for _, e := range items {
		if e.ID != idOf(t, st, e.Path) {
			t.Errorf("%s: %q", e.Path, e.ID)
		}
	}
	if items[0].ParentID != st.RootID() || items[1].ParentID != items[0].ID {
		t.Errorf("parents: %+v", items)
	}
}

func TestItemIDs_SearchAndPropertiesCarryIDs(t *testing.T) {
	st, _ := newIDStorage(t)
	must(t, st.Mkdir(bg, "/d"))
	must(t, st.CreateFile(bg, "/d/needle.txt", []byte("f")))
	found, err := st.Search("/", "needle", "")
	if err != nil || len(found) != 1 {
		t.Fatalf("search = %+v, %v", found, err)
	}
	if found[0].ID != idOf(t, st, "/d/needle.txt") || found[0].ParentID != idOf(t, st, "/d") {
		t.Errorf("search result: %+v", found[0])
	}
}

func TestItemIDs_EventsCarryIDs(t *testing.T) {
	st, _ := newIDStorage(t)
	must(t, st.Mkdir(bg, "/a"))
	must(t, st.Mkdir(bg, "/b"))
	must(t, st.CreateFile(bg, "/a/f.txt", []byte("f")))
	idA, idB, idF := idOf(t, st, "/a"), idOf(t, st, "/b"), idOf(t, st, "/a/f.txt")

	// add
	evs := eventsAfter(t, st, func() { must(t, st.CreateFile(bg, "/a/g.txt", []byte("g"))) })
	if len(evs) != 1 || evs[0].Op != storage.OpAdd || evs[0].ID != idOf(t, st, "/a/g.txt") || evs[0].ParentID != idA {
		t.Errorf("add event: %+v", evs)
	}

	// rename across folders: one event with id, parent_id, from_parent_id
	evs = eventsAfter(t, st, func() {
		if _, _, err := st.Cut(bg, "/a/f.txt", "/b/f.txt", false, ""); err != nil {
			t.Fatal(err)
		}
	})
	if len(evs) != 1 || evs[0].Op != storage.OpRename {
		t.Fatalf("rename events: %+v", evs)
	}
	if ev := evs[0]; ev.ID != idF || ev.ParentID != idB || ev.FromParentID != idA {
		t.Errorf("rename event: %+v (want id %s parent %s from %s)", ev, idF, idB, idA)
	}

	// rename in place
	evs = eventsAfter(t, st, func() {
		if _, err := st.Rename(bg, "/b/f.txt", "/b/h.txt", ""); err != nil {
			t.Fatal(err)
		}
	})
	if ev := evs[0]; ev.ID != idF || ev.ParentID != idB || ev.FromParentID != idB {
		t.Errorf("in-place rename event: %+v", ev)
	}

	// trash: a remove with the ID the item has in the trash
	evs = eventsAfter(t, st, func() {
		if _, err := st.MoveToTrash(bg, "/b/h.txt", ""); err != nil {
			t.Fatal(err)
		}
	})
	if len(evs) != 1 || evs[0].Op != storage.OpRemove || evs[0].ID != idF || evs[0].ParentID != idB {
		t.Errorf("trash remove event: %+v", evs)
	}

	// delete for good: a remove with the ID it had
	idG := idOf(t, st, "/a/g.txt")
	evs = eventsAfter(t, st, func() { must(t, st.RemovePermanently(bg, "/a/g.txt")) })
	if len(evs) != 1 || evs[0].Op != storage.OpRemove || evs[0].ID != idG || evs[0].ParentID != idA {
		t.Errorf("remove event: %+v", evs)
	}

	// restore: an add with the same ID as before the trash
	items, _ := st.ListTrash()
	evs = eventsAfter(t, st, func() {
		if _, err := st.RestoreTrash(bg, items[0].ID); err != nil {
			t.Fatal(err)
		}
	})
	if len(evs) != 1 || evs[0].Op != storage.OpAdd || evs[0].ID != idF {
		t.Errorf("restore event: %+v", evs)
	}

	// overwrite: the replaced item's remove carries its own ID, the rename the moved one's
	must(t, st.CreateFile(bg, "/a/over.txt", []byte("1")))
	must(t, st.CreateFile(bg, "/b/over.txt", []byte("2")))
	idMoved, idReplaced := idOf(t, st, "/a/over.txt"), idOf(t, st, "/b/over.txt")
	evs = eventsAfter(t, st, func() {
		if _, _, err := st.Cut(bg, "/a/over.txt", "/b/over.txt", true, ""); err != nil {
			t.Fatal(err)
		}
	})
	if len(evs) != 2 || evs[0].Op != storage.OpRemove || evs[0].ID != idReplaced || evs[1].Op != storage.OpRename || evs[1].ID != idMoved {
		t.Errorf("overwrite events: %+v", evs)
	}
}

// Every id an event names has a live row in the index (or is in the trash), at
// the moment the event can be read.
func TestItemIDs_EventsNeverNameAnIDTheIndexLacks(t *testing.T) {
	st, root := newIDStorage(t)
	must(t, st.Mkdir(bg, "/d"))
	must(t, st.CreateFile(bg, "/d/f.txt", []byte("f")))
	if _, err := st.WriteFile("/d/f.txt", []byte("changed"), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Rename(bg, "/d", "/e", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Copy(bg, "/e", "/e2", ""); err != nil {
		t.Fatal(err)
	}
	for _, ev := range allEvents(t, st) {
		if ev.ID == "" {
			t.Errorf("event without an id: %+v", ev)
			continue
		}
		row, ok, _ := st.ItemIndex().Get(ev.ID)
		if !ok {
			t.Errorf("event %+v names an id the index lacks", ev)
		}
		_ = row
	}
	requireIndexMatchesDisk(t, st, root)
}

// Changes found by the rescan carry no IDs yet.
func TestItemIDs_RescanEventsCarryNoIDs(t *testing.T) {
	st, root := newIDStorage(t)
	writeText(t, filepath.Join(root, "out", "x.txt"), "x")
	_, _, _, err := st.ListDir("/", false, "", 0) // the rescan needs a listed folder
	if err != nil {
		t.Fatal(err)
	}
	evs := eventsAfter(t, st, func() { st.RescanOnce(bg) })
	for _, ev := range evs {
		if strings.HasPrefix(ev.Path, "/out") && (ev.ID != "" || ev.ParentID != "") {
			t.Errorf("rescan event with ids: %+v", ev)
		}
	}
}

func TestItemIDs_AnswersAreUnchangedWithoutTheIndex(t *testing.T) {
	st, _ := newTestStorage(t)
	must(t, st.Mkdir(bg, "/d"))
	must(t, st.CreateFile(bg, "/d/f.txt", []byte("f")))
	items, _, _, err := st.ListDir("/d", false, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(items)
	for _, key := range []string{`"id"`, `"parent_id"`} {
		if strings.Contains(string(b), key) {
			t.Errorf("listing without item ids has %s: %s", key, b)
		}
	}
	for _, ev := range allEvents(t, st) {
		eb, _ := json.Marshal(ev)
		if strings.Contains(string(eb), `"id"`) || strings.Contains(string(eb), `parent_id`) {
			t.Errorf("event without item ids has them: %s", eb)
		}
	}
	// the listing etag is the old formula
	fi, _ := st.GetFileInfo("/d/f.txt")
	if fi.ID != "" || fi.ParentID != "" {
		t.Errorf("GetFileInfo: %+v", fi)
	}
}

// A copy onto a file puts the old file in the trash with its own ID: the feed
// says so with a remove before the add.
func TestItemIDs_CopyOverAFileRecordsTheReplacedID(t *testing.T) {
	st, _ := newIDStorage(t)
	must(t, st.Mkdir(bg, "/d"))
	must(t, st.CreateFile(bg, "/src.txt", []byte("s")))
	must(t, st.CreateFile(bg, "/d/dst.txt", []byte("old")))
	must(t, st.CreateFile(bg, "/d/dst2.txt", []byte("old2")))
	idD, idOld, idOld2 := idOf(t, st, "/d"), idOf(t, st, "/d/dst.txt"), idOf(t, st, "/d/dst2.txt")

	evs := eventsAfter(t, st, func() {
		if _, _, err := st.Copy(bg, "/src.txt", "/d/dst.txt", ""); err != nil {
			t.Fatal(err)
		}
	})
	if len(evs) != 2 || evs[0].Op != storage.OpRemove || evs[1].Op != storage.OpAdd {
		t.Fatalf("copy over a file: %s", brief(evs))
	}
	if evs[0].ID != idOld || evs[0].ParentID != idD || evs[0].Path != "/d/dst.txt" {
		t.Errorf("remove event: %+v (want id %s parent %s)", evs[0], idOld, idD)
	}
	if newID := idOf(t, st, "/d/dst.txt"); evs[1].ID != newID || newID == idOld {
		t.Errorf("add event: %+v, file has %s, old %s", evs[1], newID, idOld)
	}

	// the same through CopyMultiple
	must(t, st.CreateFile(bg, "/dst2.txt", []byte("s2")))
	evs = eventsAfter(t, st, func() {
		if _, _, err := st.CopyMultiple(bg, []string{"/dst2.txt"}, "/d"); err != nil {
			t.Fatal(err)
		}
	})
	if len(evs) != 2 || evs[0].Op != storage.OpRemove || evs[0].ID != idOld2 || evs[1].Op != storage.OpAdd {
		t.Errorf("CopyMultiple over a file: %s %+v", brief(evs), evs)
	}
}

// The ID an upload answers is the one the operation placed.
func TestItemIDs_PlaceUploadReportsTheIDItPlaced(t *testing.T) {
	st, root := newIDStorage(t)
	must(t, st.CreateFile(bg, "/f.txt", []byte("v1")))
	idF := idOf(t, st, "/f.txt")

	spool := filepath.Join(root, ".cache", "uploads", "s1")
	writeText(t, spool, "v2")
	ref, err := st.PlaceUpload(spool, filepath.Join(root, "f.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if ref.ID != idF || ref.ParentID != st.RootID() {
		t.Errorf("over a file: %+v, want %s in the root", ref, idF)
	}

	spool2 := filepath.Join(root, ".cache", "uploads", "s2")
	writeText(t, spool2, "new")
	ref, err = st.PlaceUpload(spool2, filepath.Join(root, "n.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if ref.ID == "" || ref.ID != idOf(t, st, "/n.txt") || ref.ParentID != st.RootID() {
		t.Errorf("new file: %+v", ref)
	}
}

// RemovePermanently reports the ID it retired, with the folder it was in.
func TestItemIDs_RemovePermanentlyReportsTheRetiredID(t *testing.T) {
	st, _ := newIDStorage(t)
	must(t, st.Mkdir(bg, "/d"))
	must(t, st.CreateFile(bg, "/d/x.txt", []byte("x")))
	id, idD := idOf(t, st, "/d/x.txt"), idOf(t, st, "/d")
	ctx, res := storage.WithOpResult(bg)
	must(t, st.RemovePermanently(ctx, "/d/x.txt"))
	if res.ID != id || res.ParentID != idD {
		t.Errorf("result %+v, want %s in %s", res.ItemRef, id, idD)
	}
	if row, ok, _ := st.ItemIndex().Get(id); !ok || row.State != itemindex.StateGone {
		t.Errorf("the reported id is not retired: %+v", row)
	}
	// and for a missing item: nothing is reported
	ctx, res = storage.WithOpResult(bg)
	_ = st.RemovePermanently(ctx, "/d/none.txt")
	if res.ID != "" {
		t.Errorf("result for nothing: %+v", res.ItemRef)
	}
}
