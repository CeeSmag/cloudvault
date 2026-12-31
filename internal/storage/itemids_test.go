package storage_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"cloudvault/internal/storage"
	"cloudvault/internal/storage/itemindex"
)

// newIDStorage is a storage with item IDs on (the index open and walked).
func newIDStorage(t *testing.T, opts ...func(*storage.IndexOptions)) (*storage.Storage, string) {
	t.Helper()
	st, root := newTestStorage(t)
	probe := filepath.Join(root, ".probe")
	writeText(t, probe, "x")
	err := unix.Lsetxattr(probe, "user.cloudvault.probe", []byte("x"), 0)
	_ = os.Remove(probe)
	io := storage.IndexOptions{Logf: t.Logf}
	for _, f := range opts {
		f(&io)
	}
	if err != nil && !io.DisableXattr {
		t.Skipf("this file system has no user extended attributes: %v", err)
	}
	if err := st.OpenIndex(io); err != nil {
		t.Fatalf("OpenIndex: %v", err)
	}
	if err := st.WaitIndex(); err != nil {
		t.Fatalf("index walk: %v", err)
	}
	t.Cleanup(func() { _ = st.CloseIndex() })
	return st, root
}

func noXattr(o *storage.IndexOptions) { o.DisableXattr = true }

// idOf is the ID of the item at rel; the test fails if it has none.
func idOf(t *testing.T, st *storage.Storage, rel string) string {
	t.Helper()
	id := st.ItemIDAt(rel)
	if !itemindex.ValidID(id) {
		t.Fatalf("%s has no item id (got %q)", rel, id)
	}
	return id
}

// pathFromIndex is where the index puts id.
func pathFromIndex(t *testing.T, st *storage.Storage, id string) (path string, state itemindex.State) {
	t.Helper()
	chain, ok, err := st.ItemIndex().Chain(id)
	if err != nil || !ok {
		t.Fatalf("Chain(%s): ok=%v err=%v", id, ok, err)
	}
	state = chain[0].State
	var parts []string
	for _, it := range chain {
		if it.State == itemindex.StateTrash {
			state = itemindex.StateTrash
		}
		if it.ParentID == "" {
			break
		}
		parts = append([]string{it.Name}, parts...)
	}
	return "/" + strings.Join(parts, "/"), state
}

// requireIndexMatchesDisk checks the index against the folder: the same names
// in every folder, every item's ID being the one on the disk, the trash rows
// matching the trash, and no row left lost.
func requireIndexMatchesDisk(t *testing.T, st *storage.Storage, root string) {
	t.Helper()
	checkIndexAgainstDisk(t, st, root, false)
}

// requireIndexMatchesDiskAfterRescan is the same for a storage that changes were
// made to outside the API: the rescan loses the rows of what it found missing.
func requireIndexMatchesDiskAfterRescan(t *testing.T, st *storage.Storage, root string) {
	t.Helper()
	checkIndexAgainstDisk(t, st, root, true)
}

func checkIndexAgainstDisk(t *testing.T, st *storage.Storage, root string, allowLost bool) {
	t.Helper()
	x := st.ItemIndex()
	var compare func(rel, dirID string)
	compare = func(rel, dirID string) {
		full := filepath.Join(root, filepath.FromSlash(rel))
		entries, err := os.ReadDir(full)
		if err != nil {
			t.Errorf("reading %s: %v", rel, err)
			return
		}
		disk := map[string]bool{}
		for _, e := range entries {
			n := e.Name()
			if rel == "/" && (n == ".trash" || n == ".cache") || strings.HasPrefix(n, ".cv-") {
				continue
			}
			disk[n] = true
		}
		rows, err := x.Children(dirID)
		if err != nil {
			t.Errorf("Children(%s): %v", rel, err)
			return
		}
		got := map[string]itemindex.Item{}
		for _, r := range rows {
			got[r.Name] = r
		}
		for n := range disk {
			r, ok := got[n]
			if !ok {
				t.Errorf("%s/%s is on disk but not in the index", strings.TrimSuffix(rel, "/"), n)
				continue
			}
			child := strings.TrimSuffix(rel, "/") + "/" + n
			if id := st.ItemIDAt(child); id != r.ID {
				t.Errorf("%s: the item carries %q, the index has %q", child, id, r.ID)
			}
			if r.IsDir {
				compare(child, r.ID)
			}
		}
		for n := range got {
			if !disk[n] {
				t.Errorf("%s/%s is in the index but not on disk", strings.TrimSuffix(rel, "/"), n)
			}
		}
	}
	compare("/", x.RootID())

	items, err := st.ListTrash()
	if err != nil {
		t.Fatal(err)
	}
	inTrash := map[string]bool{}
	for _, it := range items {
		inTrash[it.ID] = true
		row, ok, err := x.TrashItem(it.ID)
		if err != nil || !ok {
			t.Errorf("trash item %s has no row (ok=%v err=%v)", it.ID, ok, err)
			continue
		}
		if it.ItemID != row.ID {
			t.Errorf("trash item %s: manifest says %q, the index %q", it.ID, it.ItemID, row.ID)
		}
		onDisk, err := x.ReadID(filepath.Join(st.TrashDir(), it.ID))
		if x.Durable() && (err != nil || onDisk != row.ID) {
			t.Errorf("trash item %s carries %q (%v), the index has %q", it.ID, onDisk, err, row.ID)
		}
	}
	ids, err := x.TrashIDs()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if !inTrash[id] {
			t.Errorf("the index holds the trash item %s, which is not in the trash", id)
		}
	}
	if n, _ := x.Count(itemindex.StateLost); n != 0 && !allowLost {
		t.Errorf("%d rows are lost: the API never loses a row", n)
	}
}

func TestItemIDs_NewItemsHaveTheirIDBeforeTheyAreVisible(t *testing.T) {
	st, root := newIDStorage(t)

	// a folder: the ID is there when Mkdir answers
	must(t, st.Mkdir(bg, "/a/b/c"))
	for _, p := range []string{"/a", "/a/b", "/a/b/c"} {
		idOf(t, st, p)
	}
	// a file made with CreateFile: the temp file carries the ID when it is renamed into place
	var seen string
	st.SetTestHooks(&storage.TestHooks{Rename: func(oldpath, newpath string) error {
		if strings.HasSuffix(newpath, "new.txt") {
			b := make([]byte, 64)
			n, err := unix.Lgetxattr(oldpath, itemindex.IDAttr, b)
			if err != nil {
				return fmt.Errorf("the temp file has no id when it is published: %w", err)
			}
			seen = string(b[:n])
		}
		return os.Rename(oldpath, newpath)
	}})
	must(t, st.CreateFile(bg, "/a/new.txt", []byte("hello")))
	st.SetTestHooks(nil)
	if got := idOf(t, st, "/a/new.txt"); got != seen {
		t.Errorf("published id %q, the temp file carried %q", got, seen)
	}
	wantNoTempFiles(t, filepath.Join(root, "a"))
	if err := st.CreateFile(bg, "/a/new.txt", []byte("again")); !errors.Is(err, storage.ErrDestinationExists) {
		t.Errorf("creating twice = %v, want destination_exists", err)
	}
	if got := idOf(t, st, "/a/new.txt"); got != seen {
		t.Errorf("a refused create changed the id")
	}
	if got := readText(t, filepath.Join(root, "a", "new.txt")); got != "hello" {
		t.Errorf("content = %q", got)
	}
	requireIndexMatchesDisk(t, st, root)
}

func TestItemIDs_RenameAndMoveKeepTheID(t *testing.T) {
	st, root := newIDStorage(t)
	must(t, st.Mkdir(bg, "/docs/deep"))
	must(t, st.Mkdir(bg, "/other"))
	must(t, st.CreateFile(bg, "/docs/a.txt", []byte("a")))
	must(t, st.CreateFile(bg, "/docs/deep/b.txt", []byte("b")))
	idA, idDocs, idDeep, idB := idOf(t, st, "/docs/a.txt"), idOf(t, st, "/docs"), idOf(t, st, "/docs/deep"), idOf(t, st, "/docs/deep/b.txt")

	// rename a file
	if _, err := st.Rename(bg, "/docs/a.txt", "/docs/renamed.txt", ""); err != nil {
		t.Fatal(err)
	}
	if got := idOf(t, st, "/docs/renamed.txt"); got != idA {
		t.Errorf("rename: id %s -> %s", idA, got)
	}
	// move it into another folder (Cut)
	if _, _, err := st.Cut(bg, "/docs/renamed.txt", "/other", false, ""); err != nil {
		t.Fatal(err)
	}
	if got := idOf(t, st, "/other/renamed.txt"); got != idA {
		t.Errorf("cut: id %s -> %s", idA, got)
	}
	// rename the folder: it and everything in it keep their IDs, and the index changed one row
	if _, err := st.Rename(bg, "/docs", "/documents", ""); err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{"/documents": idDocs, "/documents/deep": idDeep, "/documents/deep/b.txt": idB} {
		if got := idOf(t, st, rel); got != want {
			t.Errorf("%s: id %s -> %s", rel, want, got)
		}
	}
	if p, _ := pathFromIndex(t, st, idB); p != "/documents/deep/b.txt" {
		t.Errorf("the index puts b.txt at %s", p)
	}
	// move the folder into another folder with CutMultiple
	moved, failed, _ := st.CutMultiple(bg, []string{"/documents"}, "/other", false)
	if len(moved) != 1 || len(failed) != 0 {
		t.Fatalf("CutMultiple = %v %v", moved, failed)
	}
	for rel, want := range map[string]string{"/other/documents": idDocs, "/other/documents/deep/b.txt": idB} {
		if got := idOf(t, st, rel); got != want {
			t.Errorf("%s: id %s -> %s", rel, want, got)
		}
	}
	requireIndexMatchesDisk(t, st, root)
}

// A move between file systems copies and then deletes; the copy must carry the IDs.
func TestItemIDs_MoveAcrossFileSystemsKeepsEveryID(t *testing.T) {
	st, root := newIDStorage(t)
	must(t, st.Mkdir(bg, "/src/inner"))
	must(t, st.Mkdir(bg, "/dst"))
	must(t, st.CreateFile(bg, "/src/f.txt", []byte("f")))
	must(t, st.CreateFile(bg, "/src/inner/g.txt", []byte("g")))
	want := map[string]string{}
	for _, rel := range []string{"/src", "/src/f.txt", "/src/inner", "/src/inner/g.txt"} {
		want[strings.Replace(rel, "/src", "/dst/src", 1)] = idOf(t, st, rel)
	}
	// every rename across these paths "fails" with EXDEV, so the move copies
	st.SetTestHooks(&storage.TestHooks{Rename: func(oldpath, newpath string) error {
		if strings.HasSuffix(newpath, filepath.Join("dst", "src")) {
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EXDEV}
		}
		return os.Rename(oldpath, newpath)
	}})
	if _, _, err := st.Cut(bg, "/src", "/dst", false, ""); err != nil {
		t.Fatal(err)
	}
	st.SetTestHooks(nil)
	if _, err := os.Stat(filepath.Join(root, "src")); !os.IsNotExist(err) {
		t.Fatalf("the source must be gone: %v", err)
	}
	for rel, id := range want {
		if got := idOf(t, st, rel); got != id {
			t.Errorf("%s: id %s -> %s", rel, id, got)
		}
	}
	requireIndexMatchesDisk(t, st, root)
}

func TestItemIDs_OverwriteContentSaveAndTouchCarryTheID(t *testing.T) {
	st, root := newIDStorage(t)
	must(t, st.CreateFile(bg, "/f.txt", []byte("v1")))
	id := idOf(t, st, "/f.txt")
	oldIno := inodeOf(t, filepath.Join(root, "f.txt"))

	// content save: a new inode with the old ID
	if _, err := st.WriteFile("/f.txt", []byte("version two"), ""); err != nil {
		t.Fatal(err)
	}
	if inodeOf(t, filepath.Join(root, "f.txt")) == oldIno {
		t.Fatalf("the test needs the save to make a new inode")
	}
	if got := idOf(t, st, "/f.txt"); got != id {
		t.Errorf("content save: id %s -> %s", id, got)
	}

	// upload over it: the spool file becomes the file and carries the ID
	spool := filepath.Join(root, ".cache", "uploads", "spool1")
	writeText(t, spool, "uploaded")
	var carried string
	st.SetTestHooks(&storage.TestHooks{Rename: func(oldpath, newpath string) error {
		b := make([]byte, 64)
		if n, err := unix.Lgetxattr(oldpath, itemindex.IDAttr, b); err == nil {
			carried = string(b[:n])
		}
		return os.Rename(oldpath, newpath)
	}})
	must(t, st.MoveUploadIntoPlace(spool, filepath.Join(root, "f.txt")))
	st.SetTestHooks(nil)
	if carried != id {
		t.Errorf("the spool file carried %q when it was published, want %q", carried, id)
	}
	if got := idOf(t, st, "/f.txt"); got != id {
		t.Errorf("upload over a file: id %s -> %s", id, got)
	}
	if got := readText(t, filepath.Join(root, "f.txt")); got != "uploaded" {
		t.Errorf("content = %q", got)
	}

	// a new upload gets a new ID, on the file before it is visible
	spool2 := filepath.Join(root, ".cache", "uploads", "spool2")
	writeText(t, spool2, "brand new")
	must(t, st.MoveUploadIntoPlace(spool2, filepath.Join(root, "n.txt")))
	if n := idOf(t, st, "/n.txt"); n == id {
		t.Errorf("a new upload must not reuse an id")
	}

	// touch changes the time only
	if _, _, err := st.SetTimes("/f.txt", 0, time.Now().Add(-time.Hour).UnixMilli(), ""); err != nil {
		t.Fatal(err)
	}
	if got := idOf(t, st, "/f.txt"); got != id {
		t.Errorf("touch: id %s -> %s", id, got)
	}
	requireIndexMatchesDisk(t, st, root)
}

func inodeOf(t *testing.T, path string) uint64 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	_, ino := itemindex.StatIDs(fi)
	return ino
}

func TestItemIDs_CopyGetsNewIDsAllTheWayDown(t *testing.T) {
	st, root := newIDStorage(t)
	must(t, st.Mkdir(bg, "/orig/sub"))
	must(t, st.CreateFile(bg, "/orig/f.txt", []byte("f")))
	must(t, st.CreateFile(bg, "/orig/sub/g.txt", []byte("g")))
	rels := []string{"/orig", "/orig/f.txt", "/orig/sub", "/orig/sub/g.txt"}
	before := map[string]string{}
	for _, r := range rels {
		before[r] = idOf(t, st, r)
	}
	if _, _, err := st.Copy(bg, "/orig", "/copy", ""); err != nil {
		t.Fatal(err)
	}
	used := map[string]string{}
	for _, r := range rels {
		if got := idOf(t, st, r); got != before[r] {
			t.Errorf("the original %s changed id: %s -> %s", r, before[r], got)
		}
		used[before[r]] = r
	}
	for _, r := range rels {
		c := strings.Replace(r, "/orig", "/copy", 1)
		id := idOf(t, st, c)
		if other, dup := used[id]; dup {
			t.Errorf("the copy %s has the id of %s", c, other)
		}
		used[id] = c
		if p, state := pathFromIndex(t, st, id); p != c || state != itemindex.StateLive {
			t.Errorf("the index puts %s at %s (%d)", id, p, state)
		}
	}
	// a single file, copied into a folder
	if _, _, err := st.Copy(bg, "/orig/f.txt", "/copy/f2.txt", ""); err != nil {
		t.Fatal(err)
	}
	if idOf(t, st, "/copy/f2.txt") == before["/orig/f.txt"] {
		t.Errorf("a copied file must not carry the original's id")
	}
	// CopyMultiple
	failed, _, err := st.CopyMultiple(bg, []string{"/orig/f.txt", "/orig/sub"}, "/copy")
	if err != nil {
		t.Fatal(err)
	}
	_ = failed // the names exist already for one of them; the others are checked by the invariant
	requireIndexMatchesDisk(t, st, root)
}

// Copy and move with overwrite: the replaced file goes to the trash with ITS ID.
func TestItemIDs_OverwriteSendsTheReplacedItemToTheTrashWithItsOwnID(t *testing.T) {
	st, root := newIDStorage(t)
	must(t, st.CreateFile(bg, "/a.txt", []byte("new")))
	must(t, st.CreateFile(bg, "/b.txt", []byte("old")))
	must(t, st.CreateFile(bg, "/c.txt", []byte("copy me")))
	idA, idB, idC := idOf(t, st, "/a.txt"), idOf(t, st, "/b.txt"), idOf(t, st, "/c.txt")

	// move a over b
	_, trashID, err := st.Cut(bg, "/a.txt", "/b.txt", true, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := idOf(t, st, "/b.txt"); got != idA {
		t.Errorf("the moved file keeps its id: %s, want %s", got, idA)
	}
	row, ok, _ := st.ItemIndex().TrashItem(trashID)
	if !ok || row.ID != idB || row.State != itemindex.StateTrash {
		t.Errorf("the replaced file is in the trash with its own id: %+v ok=%v, want %s", row, ok, idB)
	}
	items, _ := st.ListTrash()
	for _, it := range items {
		if it.ID == trashID && it.ItemID != idB {
			t.Errorf("manifest item_id = %q, want %s", it.ItemID, idB)
		}
	}
	// copy c over b
	_, trashID2, err := st.Copy(bg, "/c.txt", "/b.txt", "")
	if err != nil {
		t.Fatal(err)
	}
	newB := idOf(t, st, "/b.txt")
	if newB == idA || newB == idC {
		t.Errorf("a copy over a file gets a new id, got %s", newB)
	}
	row2, ok, _ := st.ItemIndex().TrashItem(trashID2)
	if !ok || row2.ID != idA {
		t.Errorf("the file the copy replaced (the moved a.txt) goes to the trash with its id %s: %+v", idA, row2)
	}
	if got := idOf(t, st, "/c.txt"); got != idC {
		t.Errorf("the copy's source changed id")
	}
	requireIndexMatchesDisk(t, st, root)

	// restoring the replaced file brings its ID back (under another name, the name is taken)
	res := mustRestore(t, st, trashID)
	if res.ItemID != idB || !res.Renamed {
		t.Errorf("restore = %+v, want item %s renamed", res, idB)
	}
	if got := idOf(t, st, res.Path); got != idB {
		t.Errorf("restored id %s, want %s", got, idB)
	}
	requireIndexMatchesDisk(t, st, root)
}

func TestItemIDs_TrashAndRestoreKeepTheID(t *testing.T) {
	st, root := newIDStorage(t)
	must(t, st.Mkdir(bg, "/dir/sub"))
	must(t, st.CreateFile(bg, "/dir/sub/f.txt", []byte("f")))
	must(t, st.CreateFile(bg, "/solo.txt", []byte("s")))
	idDir, idSub, idF, idSolo := idOf(t, st, "/dir"), idOf(t, st, "/dir/sub"), idOf(t, st, "/dir/sub/f.txt"), idOf(t, st, "/solo.txt")

	item, err := st.MoveToTrash(bg, "/dir", "")
	if err != nil {
		t.Fatal(err)
	}
	solo, err := st.MoveToTrash(bg, "/solo.txt", "")
	if err != nil {
		t.Fatal(err)
	}
	if item.ItemID != idDir || solo.ItemID != idSolo {
		t.Errorf("trash items name %q / %q, want %s / %s", item.ItemID, solo.ItemID, idDir, idSolo)
	}
	// in the trash the ID is on the item, and the index says so
	if got, _ := st.ItemIndex().ReadID(filepath.Join(st.TrashDir(), item.ID)); got != idDir {
		t.Errorf("the trashed folder carries %q", got)
	}
	if _, state := pathFromIndex(t, st, idF); state != itemindex.StateTrash {
		t.Errorf("a file inside a trashed folder is in the trash")
	}
	if c, ok, _ := st.ItemIndex().Child(st.RootID(), "dir"); ok {
		t.Errorf("a trashed folder is not a live child: %+v", c)
	}
	requireIndexMatchesDisk(t, st, root)

	// a new folder takes the name while the old one is in the trash
	must(t, st.Mkdir(bg, "/dir"))
	if idOf(t, st, "/dir") == idDir {
		t.Errorf("a new folder must not get the trashed folder's id")
	}

	res := mustRestore(t, st, item.ID)
	if res.ItemID != idDir || !res.Renamed {
		t.Errorf("restore = %+v", res)
	}
	for rel, want := range map[string]string{res.Path: idDir, res.Path + "/sub": idSub, res.Path + "/sub/f.txt": idF} {
		if got := idOf(t, st, rel); got != want {
			t.Errorf("%s: id %s -> %s", rel, want, got)
		}
	}
	res2 := mustRestore(t, st, solo.ID)
	if res2.ItemID != idSolo || idOf(t, st, res2.Path) != idSolo {
		t.Errorf("restore of the file = %+v", res2)
	}
	requireIndexMatchesDisk(t, st, root)
}

func TestItemIDs_DeletingForGoodRetiresTheIDForever(t *testing.T) {
	st, root := newIDStorage(t)
	x := st.ItemIndex()
	mk := func(rel string) string {
		must(t, st.CreateFile(bg, rel, []byte(rel)))
		return idOf(t, st, rel)
	}
	must(t, st.Mkdir(bg, "/folder"))
	idFolder := idOf(t, st, "/folder")
	idInside := mk("/folder/in.txt")
	idPerm := mk("/perm.txt")
	idFromTrash := mk("/fromtrash.txt")
	idEmptied := mk("/emptied.txt")
	idPurged := mk("/purged.txt")

	retired := func(label, id string) {
		t.Helper()
		row, ok, _ := x.Get(id)
		if !ok || row.State != itemindex.StateGone {
			t.Errorf("%s: %s should be retired, row %+v ok=%v", label, id, row, ok)
		}
		if _, err := x.Put(itemindex.Item{ID: id, ParentID: st.RootID(), Name: "zombie"}); !errors.Is(err, itemindex.ErrRetired) {
			t.Errorf("%s: putting the retired id %s = %v, want ErrRetired", label, id, err)
		}
	}

	// permanent delete of a folder retires it and what is inside
	must(t, st.RemovePermanently(bg, "/folder"))
	retired("remove folder", idFolder)
	retired("remove folder child", idInside)
	must(t, st.RemovePermanently(bg, "/perm.txt"))
	retired("remove file", idPerm)

	// delete from the trash
	it, err := st.MoveToTrash(bg, "/fromtrash.txt", "")
	if err != nil {
		t.Fatal(err)
	}
	if row, _, _ := x.Get(idFromTrash); row.State != itemindex.StateTrash {
		t.Fatalf("in the trash the id is not retired: %+v", row)
	}
	must(t, st.DeletePermanentlyFromTrash(it.ID))
	retired("delete from trash", idFromTrash)

	// empty the trash
	if _, err := st.MoveToTrash(bg, "/emptied.txt", ""); err != nil {
		t.Fatal(err)
	}
	must(t, st.EmptyTrash())
	retired("empty trash", idEmptied)

	// purge by age
	pi, err := st.MoveToTrash(bg, "/purged.txt", "")
	if err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(st.TrashDir(), pi.ID+".meta.json")
	data, _ := os.ReadFile(manifest)
	old := strings.NewReplacer(fmt.Sprintf(`"expires_at": %d`, pi.ExpiresAt), `"expires_at": 2`,
		fmt.Sprintf(`"deleted_at": %d`, pi.DeletedAt), `"deleted_at": 1`).Replace(string(data))
	if strings.Contains(old, fmt.Sprint(pi.ExpiresAt)) || strings.Contains(old, fmt.Sprintf(`: %d`, pi.DeletedAt)) {
		t.Fatalf("could not age the manifest: %s", data)
	}
	writeText(t, manifest, old)
	if n := st.PurgeExpiredTrash(); n != 1 {
		t.Fatalf("purged %d, want 1", n)
	}
	retired("purge", idPurged)

	// none of the retired IDs is handed out again to a new item
	retiredIDs := map[string]bool{idFolder: true, idInside: true, idPerm: true, idFromTrash: true, idEmptied: true, idPurged: true}
	for i := 0; i < 50; i++ {
		must(t, st.CreateFile(bg, fmt.Sprintf("/new%d.txt", i), nil))
		if retiredIDs[idOf(t, st, fmt.Sprintf("/new%d.txt", i))] {
			t.Fatalf("a retired id was handed out again")
		}
	}
	requireIndexMatchesDisk(t, st, root)
}

// The invariant also holds with many operations at once.
func TestItemIDs_ConcurrentOperationsKeepTheIndexTrue(t *testing.T) {
	st, root := newIDStorage(t)
	for i := 0; i < 6; i++ {
		must(t, st.Mkdir(bg, fmt.Sprintf("/d%d/inner", i)))
	}
	var wg sync.WaitGroup
	for w := 0; w < 6; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				name := fmt.Sprintf("/d%d/f%d-%d.txt", w, w, i)
				_ = st.CreateFile(bg, name, []byte(name))
				switch i % 5 {
				case 0:
					_, _ = st.Rename(bg, name, strings.Replace(name, ".txt", "-r.txt", 1), "")
				case 1:
					_, _, _ = st.Cut(bg, name, fmt.Sprintf("/d%d/inner", (w+1)%6), true, "")
				case 2:
					_, _, _ = st.Copy(bg, name, name+".copy", "")
				case 3:
					if it, err := st.MoveToTrash(bg, name, ""); err == nil && i%2 == 1 {
						_, _ = st.RestoreTrash(bg, it.ID)
					}
				case 4:
					_, _ = st.WriteFile(name, []byte("saved"), "")
				}
			}
		}()
	}
	wg.Wait()
	requireIndexMatchesDisk(t, st, root)
}

// Without user xattrs the IDs live in the index; every operation still keeps,
// carries, creates and retires them.
func TestItemIDs_WithoutXattrsTheIndexHoldsTheIDs(t *testing.T) {
	st, root := newIDStorage(t, noXattr)
	if st.ItemIDsDurable() {
		t.Fatalf("durable must be false")
	}
	must(t, st.Mkdir(bg, "/dir/sub"))
	must(t, st.CreateFile(bg, "/dir/f.txt", []byte("f")))
	idDir, idSub, idF := idOf(t, st, "/dir"), idOf(t, st, "/dir/sub"), idOf(t, st, "/dir/f.txt")

	if _, err := st.Rename(bg, "/dir", "/renamed", ""); err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{"/renamed": idDir, "/renamed/sub": idSub, "/renamed/f.txt": idF} {
		if got := idOf(t, st, rel); got != want {
			t.Errorf("%s: %s -> %s", rel, want, got)
		}
	}
	if _, err := st.WriteFile("/renamed/f.txt", []byte("saved"), ""); err != nil {
		t.Fatal(err)
	}
	if got := idOf(t, st, "/renamed/f.txt"); got != idF {
		t.Errorf("content save: %s -> %s", idF, got)
	}
	spool := filepath.Join(root, ".cache", "uploads", "s")
	writeText(t, spool, "up")
	must(t, st.MoveUploadIntoPlace(spool, filepath.Join(root, "renamed", "f.txt")))
	if got := idOf(t, st, "/renamed/f.txt"); got != idF {
		t.Errorf("upload over: %s -> %s", idF, got)
	}
	if _, _, err := st.Copy(bg, "/renamed", "/copy", ""); err != nil {
		t.Fatal(err)
	}
	if idOf(t, st, "/copy") == idDir || idOf(t, st, "/copy/f.txt") == idF || idOf(t, st, "/copy/sub") == idSub {
		t.Errorf("a copy must have new ids")
	}
	it, err := st.MoveToTrash(bg, "/renamed", "")
	if err != nil {
		t.Fatal(err)
	}
	res := mustRestore(t, st, it.ID)
	if res.ItemID != idDir || idOf(t, st, res.Path) != idDir || idOf(t, st, res.Path+"/f.txt") != idF {
		t.Errorf("restore = %+v", res)
	}
	must(t, st.RemovePermanently(bg, res.Path))
	if row, _, _ := st.ItemIndex().Get(idF); row.State != itemindex.StateGone {
		t.Errorf("the file inside is retired: %+v", row)
	}
	requireIndexMatchesDisk(t, st, root)
}

// The index is closed cleanly and reopened without a walk; the IDs are the same.
func TestItemIDs_ReopenKeepsEverythingAndSkipsTheWalk(t *testing.T) {
	st, root := newIDStorage(t)
	must(t, st.Mkdir(bg, "/a"))
	must(t, st.CreateFile(bg, "/a/f.txt", []byte("f")))
	id, vault := idOf(t, st, "/a/f.txt"), st.VaultID()
	it, err := st.MoveToTrash(bg, "/a/f.txt", "")
	if err != nil {
		t.Fatal(err)
	}
	must(t, st.CloseIndex())

	st2, err := storage.New(storage.Options{RootDir: root, TrashDir: filepath.Join(root, ".trash"), DiskReserveMB: 10, TrashTTLDays: 30, IgnoreOSJunk: true})
	if err != nil {
		t.Fatal(err)
	}
	must(t, st2.OpenIndex(storage.IndexOptions{Logf: t.Logf}))
	t.Cleanup(func() { _ = st2.CloseIndex() })
	must(t, st2.WaitIndex())
	if st2.ItemIndex().NeedsWalk() != "" {
		t.Errorf("a clean close needs no walk, got %q", st2.ItemIndex().NeedsWalk())
	}
	if st2.VaultID() != vault {
		t.Errorf("vault id changed")
	}
	res := mustRestore(t, st2, it.ID)
	if res.ItemID != id {
		t.Errorf("restored id %s, want %s", res.ItemID, id)
	}
	requireIndexMatchesDisk(t, st2, root)
}

// The dashboard can empty the trash while the server is off; the next start retires those IDs.
func TestItemIDs_TrashEmptiedWhileTheServerWasOff(t *testing.T) {
	st, root := newIDStorage(t)
	must(t, st.CreateFile(bg, "/f.txt", []byte("f")))
	id := idOf(t, st, "/f.txt")
	if _, err := st.MoveToTrash(bg, "/f.txt", ""); err != nil {
		t.Fatal(err)
	}
	must(t, st.CloseIndex())

	dash, err := storage.New(storage.Options{RootDir: root, TrashDir: filepath.Join(root, ".trash"), DiskReserveMB: 10, TrashTTLDays: 30, IgnoreOSJunk: true})
	if err != nil {
		t.Fatal(err)
	}
	must(t, dash.EmptyTrash()) // a Storage without item IDs, like the dashboard's

	st3, err := storage.New(storage.Options{RootDir: root, TrashDir: filepath.Join(root, ".trash"), DiskReserveMB: 10, TrashTTLDays: 30, IgnoreOSJunk: true})
	if err != nil {
		t.Fatal(err)
	}
	must(t, st3.OpenIndex(storage.IndexOptions{Logf: t.Logf}))
	t.Cleanup(func() { _ = st3.CloseIndex() })
	must(t, st3.WaitIndex())
	if row, _, _ := st3.ItemIndex().Get(id); row.State != itemindex.StateGone {
		t.Errorf("the emptied trash item must be retired: %+v", row)
	}
	requireIndexMatchesDisk(t, st3, root)
}

// Folders made on the way (upload destination, restore, copy) get IDs too.
func TestItemIDs_FoldersMadeOnTheWayHaveIDs(t *testing.T) {
	st, root := newIDStorage(t)
	must(t, st.EnsureDir(filepath.Join(root, "up", "loaded", "here")))
	for _, p := range []string{"/up", "/up/loaded", "/up/loaded/here"} {
		idOf(t, st, p)
	}
	must(t, st.CreateFile(bg, "/x/y/z.txt", []byte("z"))) // parents made by CreateFile
	for _, p := range []string{"/x", "/x/y", "/x/y/z.txt"} {
		idOf(t, st, p)
	}
	it, err := st.MoveToTrash(bg, "/x/y/z.txt", "")
	if err != nil {
		t.Fatal(err)
	}
	must(t, st.RemovePermanently(bg, "/x"))
	res := mustRestore(t, st, it.ID) // /x/y has to be made again
	for _, p := range []string{"/x", "/x/y", res.Path} {
		idOf(t, st, p)
	}
	requireIndexMatchesDisk(t, st, root)
}

func TestItemIDs_AreOffWithoutTheIndex(t *testing.T) {
	st, _ := newTestStorage(t)
	must(t, st.CreateFile(bg, "/f.txt", []byte("f")))
	if st.ItemIDs() || st.ItemIDAt("/f.txt") != "" || st.VaultID() != "" {
		t.Errorf("a storage without OpenIndex has no ids")
	}
	it, err := st.MoveToTrash(bg, "/f.txt", "")
	if err != nil || it.ItemID != "" {
		t.Errorf("trash item = %+v, %v", it, err)
	}
}

// Where the folder itself cannot hold the vault ID it is beside the index, so that
// everybody can tell this folder from another one without opening the index.
func TestVaultOfAFolderWithoutAttributes(t *testing.T) {
	for name, noXattr := range map[string]bool{"on the folder": false, "beside the index": true} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if got := itemindex.VaultOf(dir); got != "" {
				t.Fatalf("an empty folder has the ID %q", got)
			}
			st, err := storage.New(storage.Options{RootDir: dir})
			if err != nil {
				t.Fatal(err)
			}
			if err := st.OpenIndex(storage.IndexOptions{Logf: t.Logf, DisableXattr: noXattr}); err != nil {
				t.Fatal(err)
			}
			id := st.VaultID()
			if err := errors.Join(st.WaitIndex(), st.CloseIndex(), st.Close()); err != nil {
				t.Fatal(err)
			}
			if got := itemindex.VaultOf(dir); got == "" || got != id {
				t.Fatalf("VaultOf = %q, the index says %q", got, id)
			}
		})
	}
}
