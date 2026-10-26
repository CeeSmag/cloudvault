package itemindex_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"cloudvault/internal/storage/itemindex"
)

// logSink collects the index's log lines.
type logSink struct {
	mu    sync.Mutex
	lines []string
}

func (l *logSink) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, strings.TrimSpace(fmt.Sprintf(format, args...)))
}

func (l *logSink) has(sub string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range l.lines {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// walkOpts skips what the storage package skips: .cache, .trash and temp files.
func walkOpts(trash ...itemindex.TrashEntry) itemindex.WalkOptions {
	return itemindex.WalkOptions{
		Skip: func(dir, name string) bool {
			return name == ".cache" || name == ".trash" || strings.HasPrefix(name, ".cv-")
		},
		Trash: func() ([]itemindex.TrashEntry, error) { return trash, nil },
	}
}

func openIndex(t *testing.T, root string, opts ...func(*itemindex.Options)) (*itemindex.Index, *logSink) {
	t.Helper()
	sink := &logSink{}
	o := itemindex.Options{Root: root, Logf: sink.logf}
	for _, f := range opts {
		f(&o)
	}
	x, err := itemindex.Open(o)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = x.Close() })
	return x, sink
}

func reconcile(t *testing.T, x *itemindex.Index, trash ...itemindex.TrashEntry) itemindex.WalkResult {
	t.Helper()
	res, err := x.Reconcile(context.Background(), walkOpts(trash...))
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if !x.Ready() {
		t.Fatalf("index not ready after Reconcile")
	}
	return res
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// pathOf follows the parents of id up to the root and returns the path. The
// row, and every row above it, must be live (or the root of a trashed tree).
func pathOf(t *testing.T, x *itemindex.Index, id string) string {
	t.Helper()
	chain, ok, err := x.Chain(id)
	if err != nil || !ok {
		t.Fatalf("Chain(%s): ok=%v err=%v", id, ok, err)
	}
	var parts []string
	for _, it := range chain {
		if it.State != itemindex.StateLive && it.State != itemindex.StateTrash {
			t.Fatalf("pathOf(%s): row %s (%q) is in state %d, not live", id, it.ID, it.Name, it.State)
		}
		if it.ParentID == "" {
			break
		}
		parts = append([]string{it.Name}, parts...)
	}
	return "/" + strings.Join(parts, "/")
}

// idAt is the ID the item at path carries; its row must be live (or the root of
// a trashed tree).
func idAt(t *testing.T, x *itemindex.Index, path string) string {
	t.Helper()
	id, err := x.ReadID(path)
	if err != nil {
		t.Fatalf("ReadID(%s): %v", path, err)
	}
	row, found, err := x.Get(id)
	if err != nil || !found {
		t.Fatalf("idAt(%s): no row for %s (found=%v err=%v)", path, id, found, err)
	}
	if row.State != itemindex.StateLive && row.State != itemindex.StateTrash {
		t.Fatalf("idAt(%s): the row of %s is in state %d, not live", path, id, row.State)
	}
	return id
}

func requireXattr(t *testing.T, root string) {
	t.Helper()
	probe := filepath.Join(root, ".probe")
	write(t, probe, "x")
	defer os.Remove(probe)
	if err := unix.Lsetxattr(probe, "user.cloudvault.probe", []byte("x"), 0); err != nil {
		t.Skipf("this file system has no user extended attributes: %v", err)
	}
}

func TestIDShape(t *testing.T) {
	x, _ := openIndex(t, t.TempDir())
	seen := map[string]bool{}
	for range 1000 {
		id := x.NewID()
		if !itemindex.ValidID(id) || len(id) != 13 {
			t.Fatalf("bad id %q", id)
		}
		if seen[id] {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = true
	}
	for _, bad := range []string{"", "abc", "ABCDEFGHIJKLM", "abcdefghijkl1", "abcdefghijklmn"} {
		if itemindex.ValidID(bad) {
			t.Errorf("%q should not be a valid id", bad)
		}
	}
}

// A folder made entirely outside the server is indexed: every file and folder
// gets an ID on the item itself and a row whose parents lead to its path.
func TestReconcile_BuildsFromAFolderMadeOutside(t *testing.T) {
	root := t.TempDir()
	requireXattr(t, root)
	write(t, filepath.Join(root, "a.txt"), "a")
	write(t, filepath.Join(root, "docs", "b.txt"), "b")
	write(t, filepath.Join(root, "docs", "deep", "c.txt"), "c")
	if err := os.MkdirAll(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, ".cache", "uploads", "spool"), "ignored")
	write(t, filepath.Join(root, ".cv-write-123"), "ignored")

	x, _ := openIndex(t, root)
	if x.NeedsWalk() != "new" || x.Ready() {
		t.Fatalf("a new index must ask for a walk: reason=%q ready=%v", x.NeedsWalk(), x.Ready())
	}
	if !x.Durable() {
		t.Fatalf("the temp dir keeps xattrs, so ids must be durable")
	}
	res := reconcile(t, x)
	// the root is not counted: a.txt, docs, docs/b.txt, docs/deep, docs/deep/c.txt, empty
	if res.Items != 6 {
		t.Fatalf("items = %d, want 6", res.Items)
	}

	want := map[string]bool{"/a.txt": true, "/docs": true, "/docs/b.txt": true, "/docs/deep": true, "/docs/deep/c.txt": true, "/empty": true}
	ids := map[string]bool{}
	for p := range want {
		id := idAt(t, x, filepath.Join(root, p))
		if !itemindex.ValidID(id) {
			t.Errorf("%s: id %q", p, id)
		}
		if ids[id] {
			t.Errorf("%s: id %s is used twice", p, id)
		}
		ids[id] = true
		if got := pathOf(t, x, id); got != p {
			t.Errorf("the index puts %s at %s", id, got)
		}
		it, ok, err := x.Get(id)
		if err != nil || !ok || it.State != itemindex.StateLive {
			t.Errorf("%s: row %+v ok=%v err=%v", p, it, ok, err)
		}
	}
	if n, _ := x.Count(itemindex.StateLive); n != 7 { // + root
		t.Errorf("live rows = %d, want 7", n)
	}
	// nothing under .cache or temp files got an ID
	if _, err := x.ReadID(filepath.Join(root, ".cv-write-123")); !errors.Is(err, itemindex.ErrNoID) {
		t.Errorf("a temp file must not be tagged: %v", err)
	}
	// the storage root has an ID and a vault ID
	if !itemindex.ValidID(x.VaultID()) || !itemindex.ValidID(x.RootID()) || x.VaultID() == x.RootID() {
		t.Errorf("vault %q root %q", x.VaultID(), x.RootID())
	}
}

// The IDs are on the files, so deleting the database loses nothing.
func TestReconcile_DatabaseDeletedKeepsEveryID(t *testing.T) {
	root := t.TempDir()
	requireXattr(t, root)
	write(t, filepath.Join(root, "docs", "b.txt"), "b")
	write(t, filepath.Join(root, "a.txt"), "a")
	x, _ := openIndex(t, root)
	reconcile(t, x)
	idA, idB, idDocs := idAt(t, x, filepath.Join(root, "a.txt")), idAt(t, x, filepath.Join(root, "docs", "b.txt")), idAt(t, x, filepath.Join(root, "docs"))
	vault, rootID := x.VaultID(), x.RootID()
	path := x.Path()
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{path, path + "-wal", path + "-shm"} {
		_ = os.Remove(f)
	}

	y, sink := openIndex(t, root)
	if y.NeedsWalk() != "new" {
		t.Fatalf("reason = %q", y.NeedsWalk())
	}
	if y.VaultID() != vault || y.RootID() != rootID {
		t.Errorf("the vault and root ids must survive the database: %s/%s vs %s/%s", y.VaultID(), y.RootID(), vault, rootID)
	}
	res := reconcile(t, y)
	if res.Tagged != 0 {
		t.Errorf("nothing needed a new id, %d were tagged (log: %v)", res.Tagged, sink.lines)
	}
	for id, p := range map[string]string{idA: "/a.txt", idB: "/docs/b.txt", idDocs: "/docs"} {
		if got := pathOf(t, y, id); got != p {
			t.Errorf("%s is at %s, want %s", id, got, p)
		}
	}
}

// A truncated or garbage database is replaced and rebuilt from the disk.
func TestOpen_DamagedDatabaseIsRebuilt(t *testing.T) {
	for name, damage := range map[string]func(t *testing.T, path string){
		"truncated": func(t *testing.T, path string) {
			st, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(path, st.Size()/2); err != nil {
				t.Fatal(err)
			}
		},
		"garbage": func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte(strings.Repeat("this is not a database\n", 500)), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"empty": func(t *testing.T, path string) {
			if err := os.Truncate(path, 0); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			requireXattr(t, root)
			for i := 0; i < 300; i++ { // enough rows to fill several pages
				write(t, filepath.Join(root, "dir", fmt.Sprintf("%040d-%d", i, i)), "x")
			}
			x, _ := openIndex(t, root)
			reconcile(t, x)
			want := idAt(t, x, filepath.Join(root, "dir"))
			path := x.Path()
			if err := x.Close(); err != nil {
				t.Fatal(err)
			}
			_ = os.Remove(path + "-wal")
			_ = os.Remove(path + "-shm")
			damage(t, path)

			y, sink := openIndex(t, root)
			if r := y.NeedsWalk(); r != "damaged" && r != "new" {
				t.Fatalf("reason = %q, want a rebuild (log %v)", r, sink.lines)
			}
			reconcile(t, y)
			if got := idAt(t, y, filepath.Join(root, "dir")); got != want {
				t.Errorf("dir id changed: %s -> %s", want, got)
			}
			if n, _ := y.Count(itemindex.StateLive); n != 302 { // 300 files + dir + root
				t.Errorf("live rows after the rebuild = %d, want 302", n)
			}
		})
	}
}

// A database that belongs to another vault is not trusted.
func TestOpen_ForeignDatabaseIsRebuilt(t *testing.T) {
	rootA, rootB := t.TempDir(), t.TempDir()
	requireXattr(t, rootA)
	write(t, filepath.Join(rootA, "only-in-a.txt"), "a")
	write(t, filepath.Join(rootB, "only-in-b.txt"), "b")

	a, _ := openIndex(t, rootA)
	reconcile(t, a)
	b, _ := openIndex(t, rootB)
	reconcile(t, b)
	vaultB, idB := b.VaultID(), idAt(t, b, filepath.Join(rootB, "only-in-b.txt"))
	if a.VaultID() == vaultB {
		t.Fatalf("two vaults share an id")
	}
	pathA, pathB := a.Path(), b.Path()
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	// vault A's database is put into vault B
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(pathB + suffix)
	}
	data, err := os.ReadFile(pathA)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pathB, data, 0o600); err != nil {
		t.Fatal(err)
	}

	y, sink := openIndex(t, rootB)
	if y.NeedsWalk() != "foreign" {
		t.Fatalf("reason = %q, want foreign (log %v)", y.NeedsWalk(), sink.lines)
	}
	if y.VaultID() != vaultB {
		t.Errorf("the vault keeps its id: %s, want %s", y.VaultID(), vaultB)
	}
	reconcile(t, y)
	if got := pathOf(t, y, idB); got != "/only-in-b.txt" {
		t.Errorf("%s is at %s", idB, got)
	}
	// nothing of vault A leaked in
	if n, _ := y.Count(itemindex.StateLive); n != 2 {
		t.Errorf("live rows = %d, want 2 (root + one file)", n)
	}
}

// After a crash (the database was not closed) the disk is walked again.
func TestOpen_UncleanShutdownWalksAgain(t *testing.T) {
	root := t.TempDir()
	requireXattr(t, root)
	write(t, filepath.Join(root, "a.txt"), "a")
	x, _ := openIndex(t, root)
	reconcile(t, x)
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}

	y, _ := openIndex(t, root) // reopened and never closed: a crash
	if y.NeedsWalk() != "" || !y.Ready() {
		t.Fatalf("after a clean close no walk is needed: %q ready=%v", y.NeedsWalk(), y.Ready())
	}
	// a file arrives without the index knowing, then the process dies
	write(t, filepath.Join(root, "b.txt"), "b")
	y.Degrade() // stands for the crash: the connection is dropped without Close marking it clean
	_ = y.Close()

	z, _ := openIndex(t, root)
	if z.NeedsWalk() != "unclean" || z.Ready() {
		t.Fatalf("an unclean shutdown must walk: reason=%q ready=%v", z.NeedsWalk(), z.Ready())
	}
	reconcile(t, z)
	if _, err := z.ReadID(filepath.Join(root, "b.txt")); err != nil {
		t.Errorf("the walk must tag the new file: %v", err)
	}
}

// cp -a copies the attribute too: the same ID is then on two inodes. The one the
// index already knows keeps it, the other gets a new ID.
func TestReconcile_CopyAKeepsTheKnownInode(t *testing.T) {
	// "a-copy" is met before the original by the walk, "z-copy" after it
	for _, copyName := range []string{"a-copy", "z-copy"} {
		t.Run(copyName, func(t *testing.T) { copyAKeepsTheKnownInode(t, copyName) })
	}
}

func copyAKeepsTheKnownInode(t *testing.T, copyName string) {
	root := t.TempDir()
	requireXattr(t, root)
	write(t, filepath.Join(root, "orig", "f.txt"), "content")
	write(t, filepath.Join(root, "orig", "sub", "g.txt"), "content2")
	x, _ := openIndex(t, root)
	reconcile(t, x)
	idDir := idAt(t, x, filepath.Join(root, "orig"))
	idF := idAt(t, x, filepath.Join(root, "orig", "f.txt"))
	idG := idAt(t, x, filepath.Join(root, "orig", "sub", "g.txt"))
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}

	if out, err := exec.Command("cp", "-a", filepath.Join(root, "orig"), filepath.Join(root, copyName)).CombinedOutput(); err != nil {
		t.Skipf("cp -a: %v %s", err, out)
	}
	if got, err := x.ReadID(filepath.Join(root, copyName)); err != nil || got != idDir {
		t.Skipf("cp -a did not copy the attribute on this system (got %q)", got)
	}

	w, wsink := reopenUnclean(t, root)
	res := reconcile(t, w)
	if res.Duplicates == 0 {
		t.Errorf("no duplicates counted (log %v)", wsink.lines)
	}
	if !wsink.has("gets a new one") {
		t.Errorf("the duplicate must be logged: %v", wsink.lines)
	}
	if got := idAt(t, w, filepath.Join(root, "orig")); got != idDir {
		t.Errorf("orig lost its id: %s, want %s", got, idDir)
	}
	if got := idAt(t, w, filepath.Join(root, "orig", "f.txt")); got != idF {
		t.Errorf("orig/f.txt lost its id")
	}
	if got := idAt(t, w, filepath.Join(root, "orig", "sub", "g.txt")); got != idG {
		t.Errorf("orig/sub/g.txt lost its id")
	}
	seen := map[string]string{}
	for _, p := range []string{"orig", "orig/f.txt", "orig/sub", "orig/sub/g.txt", copyName, copyName + "/f.txt", copyName + "/sub", copyName + "/sub/g.txt"} {
		id := idAt(t, w, filepath.Join(root, p))
		if other, dup := seen[id]; dup {
			t.Errorf("%s and %s share the id %s", p, other, id)
		}
		seen[id] = p
		if got := pathOf(t, w, id); got != "/"+p {
			t.Errorf("%s: the index puts %s at %s", p, id, got)
		}
	}
}

// reopenUnclean opens the index of root as after a crash: the previous handle
// is dropped without a clean close, so the walk runs.
func reopenUnclean(t *testing.T, root string) (*itemindex.Index, *logSink) {
	t.Helper()
	x, sink := openIndex(t, root)
	x.Degrade()
	_ = x.Close()
	y, sink2 := openIndex(t, root)
	_ = sink
	if y.NeedsWalk() == "" {
		t.Fatalf("expected a walk after an unclean close")
	}
	return y, sink2
}

// cp -a of a file into the same folder, the copy sorting before the original:
// the copy gets a new ID whose row is live, and a second walk leaves it alone.
func TestReconcile_SameFolderCopyGetsALiveNewID(t *testing.T) {
	root := t.TempDir()
	requireXattr(t, root)
	write(t, filepath.Join(root, "report.txt"), "content")
	x, _ := openIndex(t, root)
	reconcile(t, x)
	idReport := idAt(t, x, filepath.Join(root, "report.txt"))
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(root, "a-copy.txt")
	if out, err := exec.Command("cp", "-a", filepath.Join(root, "report.txt"), copyPath).CombinedOutput(); err != nil {
		t.Skipf("cp -a: %v %s", err, out)
	}
	if got, err := x.ReadID(copyPath); err != nil || got != idReport {
		t.Skipf("cp -a did not copy the attribute on this system (got %q)", got)
	}

	w, _ := reopenUnclean(t, root)
	reconcile(t, w)
	idCopy := idAt(t, w, copyPath) // fails when the row is not live
	if idCopy == idReport {
		t.Fatalf("the copy kept the id of the original")
	}
	if got := idAt(t, w, filepath.Join(root, "report.txt")); got != idReport {
		t.Errorf("report.txt lost its id: %s, want %s", got, idReport)
	}
	if row, ok, _ := w.Child(w.RootID(), "a-copy.txt"); !ok || row.ID != idCopy {
		t.Errorf("Child(root, a-copy.txt) = %+v ok=%v, want %s", row, ok, idCopy)
	}
	if got := pathOf(t, w, idCopy); got != "/a-copy.txt" {
		t.Errorf("the index puts the copy at %s", got)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	v, _ := reopenUnclean(t, root)
	res := reconcile(t, v)
	if got := idAt(t, v, copyPath); got != idCopy {
		t.Errorf("a second walk changed the copy's id: %s, want %s", got, idCopy)
	}
	if res.Duplicates != 0 || res.Tagged != 0 {
		t.Errorf("a second walk found work to do: %+v", res)
	}
}

// A walk that did not see the trash must not retire the trashed trees.
func TestReconcile_WithoutTheTrashListLeavesTrashRowsAlone(t *testing.T) {
	root := t.TempDir()
	requireXattr(t, root)
	write(t, filepath.Join(root, "keep.txt"), "k")
	write(t, filepath.Join(root, ".trash", "1_a_dir", "inside.txt"), "i")
	trash := itemindex.TrashEntry{TrashID: "1_a_dir", Path: filepath.Join(root, ".trash", "1_a_dir")}
	x, _ := openIndex(t, root)
	reconcile(t, x, trash)
	idDir := idAt(t, x, trash.Path)
	idInside := idAt(t, x, filepath.Join(trash.Path, "inside.txt"))
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}

	noList := walkOpts()
	failing := walkOpts()
	failing.Trash = func() ([]itemindex.TrashEntry, error) { return nil, errors.New("the trash could not be listed") }
	notListed := map[string]itemindex.WalkOptions{
		"no lister": func() itemindex.WalkOptions { o := noList; o.Trash = nil; return o }(),
		"error":     failing,
	}
	for name, opts := range notListed {
		t.Run(name, func(t *testing.T) {
			y, _ := reopenUnclean(t, root)
			res, err := y.Reconcile(context.Background(), opts)
			if err != nil {
				t.Fatal(err)
			}
			if res.Retired != 0 {
				t.Errorf("retired %d rows although the trash was not listed", res.Retired)
			}
			if row, ok, _ := y.Get(idDir); !ok || row.State != itemindex.StateTrash {
				t.Errorf("the trash root row = %+v ok=%v", row, ok)
			}
			if row, ok, _ := y.Get(idInside); !ok || row.State != itemindex.StateLive {
				t.Errorf("the row below the trash root = %+v ok=%v", row, ok)
			}
			if res, err := y.ReconcileTrash(context.Background(), opts); err != nil || res.Retired != 0 {
				t.Errorf("ReconcileTrash without a list: %+v, %v", res, err)
			}
			if row, _, _ := y.Get(idDir); row.State != itemindex.StateTrash {
				t.Errorf("ReconcileTrash retired the trash root: %+v", row)
			}
			if row, _, _ := y.Get(idInside); row.State != itemindex.StateLive {
				t.Errorf("ReconcileTrash retired the row below the trash root: %+v", row)
			}
			if err := y.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Attributes stripped by a copy or a backup restore: the index notices and the
// walk gives every item back the ID the index holds for it.
func TestOpen_LostXattrsAreDetectedAndTheIDsRestored(t *testing.T) {
	root := t.TempDir()
	requireXattr(t, root)
	write(t, filepath.Join(root, "docs", "a.txt"), "a")
	x, _ := openIndex(t, root)
	reconcile(t, x)
	idDocs := idAt(t, x, filepath.Join(root, "docs"))
	idA := idAt(t, x, filepath.Join(root, "docs", "a.txt"))
	idRoot := x.RootID()
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}

	stripXattrs(t, root)

	y, _ := openIndex(t, root)
	if y.NeedsWalk() != "xattrs-lost" || y.Ready() {
		t.Fatalf("lost attributes must ask for a walk: reason=%q ready=%v", y.NeedsWalk(), y.Ready())
	}
	reconcile(t, y)
	if got := idAt(t, y, filepath.Join(root, "docs")); got != idDocs {
		t.Errorf("docs got %s, want its old id %s", got, idDocs)
	}
	if got := idAt(t, y, filepath.Join(root, "docs", "a.txt")); got != idA {
		t.Errorf("docs/a.txt got %s, want its old id %s", got, idA)
	}
	if y.RootID() != idRoot {
		t.Errorf("the storage folder got %s, want its old id %s", y.RootID(), idRoot)
	}
	if n, _ := y.Count(itemindex.StateGone); n != 0 {
		t.Errorf("%d rows were retired although nothing was deleted", n)
	}
}

// A file moved away outside the API and a new one made at its old name, with no
// attribute loss: the new file must not take the old ID by its name.
func TestReconcile_NewFileAtAMovedFilesNameDoesNotTakeItsID(t *testing.T) {
	root := t.TempDir()
	requireXattr(t, root)
	write(t, filepath.Join(root, "a.txt"), "original")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	x, _ := openIndex(t, root)
	reconcile(t, x)
	idA := idAt(t, x, filepath.Join(root, "a.txt"))
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}

	if err := os.Rename(filepath.Join(root, "a.txt"), filepath.Join(root, "sub", "a.txt")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "a.txt"), "new")

	y, _ := reopenUnclean(t, root)
	if y.NeedsWalk() != "unclean" {
		t.Fatalf("reason = %q", y.NeedsWalk())
	}
	reconcile(t, y)
	if got := idAt(t, y, filepath.Join(root, "sub", "a.txt")); got != idA {
		t.Errorf("the moved file lost its id: %s, want %s", got, idA)
	}
	idNew := idAt(t, y, filepath.Join(root, "a.txt"))
	if idNew == idA {
		t.Errorf("the new file took the id of the moved one")
	}
	if got := pathOf(t, y, idA); got != "/sub/a.txt" {
		t.Errorf("the index puts the original at %s", got)
	}
	if got := pathOf(t, y, idNew); got != "/a.txt" {
		t.Errorf("the index puts the new file at %s", got)
	}
}

// When every mark is lost the inodes cannot be compared: items get their old
// ID by parent and name, and a file that was moved too gets a new one.
func TestOpen_LostXattrsAndAMovedFile(t *testing.T) {
	root := t.TempDir()
	requireXattr(t, root)
	write(t, filepath.Join(root, "a.txt"), "a")
	write(t, filepath.Join(root, "docs", "b.txt"), "b")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	x, _ := openIndex(t, root)
	reconcile(t, x)
	idA := idAt(t, x, filepath.Join(root, "a.txt"))
	idDocs := idAt(t, x, filepath.Join(root, "docs"))
	idB := idAt(t, x, filepath.Join(root, "docs", "b.txt"))
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}
	stripXattrs(t, root)
	if err := os.Rename(filepath.Join(root, "a.txt"), filepath.Join(root, "sub", "a.txt")); err != nil {
		t.Fatal(err)
	}

	y, _ := openIndex(t, root)
	if y.NeedsWalk() != "xattrs-lost" {
		t.Fatalf("reason = %q", y.NeedsWalk())
	}
	reconcile(t, y)
	if got := idAt(t, y, filepath.Join(root, "docs")); got != idDocs {
		t.Errorf("docs got %s, want %s", got, idDocs)
	}
	if got := idAt(t, y, filepath.Join(root, "docs", "b.txt")); got != idB {
		t.Errorf("docs/b.txt got %s, want %s", got, idB)
	}
	if got := idAt(t, y, filepath.Join(root, "sub", "a.txt")); got == idA {
		t.Errorf("a moved file cannot be known by name, yet it got the old id")
	}
	if row, _, _ := y.Get(idA); row.State != itemindex.StateGone {
		t.Errorf("the old row of a.txt = %+v, want retired", row)
	}
}

// stripXattrs removes the id and vault attributes from every item below root
// except .cache.
func stripXattrs(t *testing.T, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".cache" {
			return filepath.SkipDir
		}
		for _, name := range []string{itemindex.IDAttr, itemindex.VaultAttr} {
			if err := unix.Lremovexattr(p, name); err != nil && !errors.Is(err, unix.ENODATA) {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// An ID that was retired is never taken up again, not even from a stale copy.
func TestReconcile_RetiredIDIsNotReused(t *testing.T) {
	root := t.TempDir()
	requireXattr(t, root)
	write(t, filepath.Join(root, "a.txt"), "a")
	x, _ := openIndex(t, root)
	reconcile(t, x)
	id := idAt(t, x, filepath.Join(root, "a.txt"))
	if n, err := x.Retire(id); err != nil || n != 1 {
		t.Fatalf("Retire = %d, %v", n, err)
	}
	// the file with the retired ID is still on disk (a restored backup)
	w, _ := reopenUnclean(t, root)
	reconcile(t, w)
	got := idAt(t, w, filepath.Join(root, "a.txt"))
	if got == id {
		t.Fatalf("a retired id was handed out again")
	}
	it, ok, _ := w.Get(id)
	if !ok || it.State != itemindex.StateGone {
		t.Errorf("the retired row must stay retired: %+v ok=%v", it, ok)
	}
	if _, err := w.Put(itemindex.Item{ID: id, ParentID: w.RootID(), Name: "x"}); !errors.Is(err, itemindex.ErrRetired) {
		t.Errorf("Put of a retired id = %v, want ErrRetired", err)
	}
}

// A crash between mkdir and setxattr leaves a folder with no ID: the next walk
// tags it, and the answer the client never saw loses nothing.
func TestReconcile_CrashBetweenMkdirAndSetxattr(t *testing.T) {
	root := t.TempDir()
	requireXattr(t, root)
	x, _ := openIndex(t, root)
	reconcile(t, x)
	// mkdir made it to the disk, setxattr did not
	if err := os.MkdirAll(filepath.Join(root, "new", "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "new", "f.txt"), "f")
	if _, err := x.ReadID(filepath.Join(root, "new")); !errors.Is(err, itemindex.ErrNoID) {
		t.Fatalf("setup: %v", err)
	}
	x.Degrade()
	_ = x.Close()

	y, _ := openIndex(t, root)
	res := reconcile(t, y)
	if res.Tagged != 3 {
		t.Errorf("tagged = %d, want 3", res.Tagged)
	}
	for _, p := range []string{"new", "new/inner", "new/f.txt"} {
		id := idAt(t, y, filepath.Join(root, p))
		if got := pathOf(t, y, id); got != "/"+p {
			t.Errorf("%s: the index puts %s at %s", p, id, got)
		}
	}
}

// Rows for items that are not on disk any more are retired, and the trash is
// walked: a trashed tree is one trash row and its children stay live below it.
func TestReconcile_GoneItemsAndTheTrash(t *testing.T) {
	root := t.TempDir()
	requireXattr(t, root)
	write(t, filepath.Join(root, "keep.txt"), "k")
	write(t, filepath.Join(root, "gone.txt"), "g")
	write(t, filepath.Join(root, ".trash", "1_a_dir", "inside.txt"), "i")
	x, _ := openIndex(t, root)
	trash := itemindex.TrashEntry{TrashID: "1_a_dir", Path: filepath.Join(root, ".trash", "1_a_dir")}
	reconcile(t, x, trash)
	idGone := idAt(t, x, filepath.Join(root, "gone.txt"))
	idDir := idAt(t, x, trash.Path)
	idInside := idAt(t, x, filepath.Join(trash.Path, "inside.txt"))
	it, ok, _ := x.Get(idDir)
	if !ok || it.State != itemindex.StateTrash || it.TrashID != "1_a_dir" {
		t.Fatalf("trash root row = %+v", it)
	}
	if in, ok, _ := x.Get(idInside); !ok || in.State != itemindex.StateLive || in.ParentID != idDir {
		t.Fatalf("a trashed child stays live below its parent: %+v", in)
	}
	if got, ok, _ := x.TrashItem("1_a_dir"); !ok || got.ID != idDir {
		t.Fatalf("TrashItem = %+v ok=%v", got, ok)
	}
	if err := os.Remove(filepath.Join(root, "gone.txt")); err != nil {
		t.Fatal(err)
	}

	y, _ := reopenUnclean(t, root)
	res := reconcile(t, y, trash)
	if res.Retired != 1 {
		t.Errorf("retired = %d, want 1", res.Retired)
	}
	if g, ok, _ := y.Get(idGone); !ok || g.State != itemindex.StateGone {
		t.Errorf("gone.txt row = %+v ok=%v", g, ok)
	}
	if it, ok, _ := y.Get(idDir); !ok || it.State != itemindex.StateTrash {
		t.Errorf("the trashed folder must stay in the trash: %+v", it)
	}

	// the trash is emptied while the server is off: ReconcileTrash retires the tree
	if err := os.RemoveAll(trash.Path); err != nil {
		t.Fatal(err)
	}
	res2, err := y.ReconcileTrash(context.Background(), walkOpts())
	if err != nil {
		t.Fatal(err)
	}
	if res2.Retired != 2 {
		t.Errorf("ReconcileTrash retired %d, want 2 (folder + file)", res2.Retired)
	}
	for _, id := range []string{idDir, idInside} {
		if it, _, _ := y.Get(id); it.State != itemindex.StateGone {
			t.Errorf("%s should be retired: %+v", id, it)
		}
	}
	if keep, _, _ := y.Get(idAt(t, y, filepath.Join(root, "keep.txt"))); keep.State != itemindex.StateLive {
		t.Errorf("ReconcileTrash must not touch live items")
	}
}

// Without user xattrs the IDs live in the index; a rename made outside is followed
// by the inode.
func TestReconcile_NoXattrKeepsIDsInTheIndex(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a.txt"), "a")
	write(t, filepath.Join(root, "dir", "b.txt"), "b")
	off := func(o *itemindex.Options) { o.DisableXattr = true }
	x, sink := openIndex(t, root, off)
	if x.Durable() {
		t.Fatalf("Durable must be false without xattrs")
	}
	if !sink.has("extended attributes") {
		t.Errorf("the missing xattr support must be logged once: %v", sink.lines)
	}
	reconcile(t, x)
	items, err := x.Children(x.RootID())
	if err != nil || len(items) != 2 {
		t.Fatalf("Children = %v, %v", items, err)
	}
	var idA, idDir string
	for _, it := range items {
		if it.Name == "a.txt" {
			idA = it.ID
		} else {
			idDir = it.ID
		}
	}
	if _, err := x.ReadID(filepath.Join(root, "a.txt")); !errors.Is(err, itemindex.ErrXattrUnsupported) {
		t.Fatalf("ReadID without xattr = %v", err)
	}
	x.Degrade()
	_ = x.Close()

	// mv a.txt dir/renamed.txt outside the server, then restart
	if err := os.Rename(filepath.Join(root, "a.txt"), filepath.Join(root, "dir", "renamed.txt")); err != nil {
		t.Fatal(err)
	}
	y, _ := openIndex(t, root, off)
	reconcile(t, y)
	if got := pathOf(t, y, idA); got != "/dir/renamed.txt" {
		t.Errorf("the id of a.txt follows the inode to %s", got)
	}
	if got := pathOf(t, y, idDir); got != "/dir" {
		t.Errorf("dir id moved: %s", got)
	}
	if n, _ := y.Count(itemindex.StateGone); n != 0 {
		t.Errorf("nothing was deleted, %d rows retired", n)
	}
}

// Hard links share one inode and so one attribute: the further names get an ID
// kept in the index only.
func TestReconcile_HardLinksGetIndexOnlyIDs(t *testing.T) {
	root := t.TempDir()
	requireXattr(t, root)
	write(t, filepath.Join(root, "a.txt"), "a")
	if err := os.Link(filepath.Join(root, "a.txt"), filepath.Join(root, "b.txt")); err != nil {
		t.Skipf("hard links: %v", err)
	}
	x, _ := openIndex(t, root)
	reconcile(t, x)
	items, _ := x.Children(x.RootID())
	if len(items) != 2 || items[0].ID == items[1].ID {
		t.Fatalf("both names need an ID of their own: %+v", items)
	}
	// the first name carries the attribute, the second does not own it
	if got := idAt(t, x, filepath.Join(root, "a.txt")); got != items[0].ID {
		t.Errorf("a.txt row id %s, attribute %s", items[0].ID, got)
	}
	// a second walk keeps both
	y, _ := reopenUnclean(t, root)
	reconcile(t, y)
	again, _ := y.Children(y.RootID())
	if len(again) != 2 || again[0].ID != items[0].ID || again[1].ID != items[1].ID {
		t.Errorf("hard-link ids changed on the second walk: %+v vs %+v", again, items)
	}
}

// Put frees a name taken by an out-of-date row, and trash/retire act on a tree.
func TestStore_PutDisplacesTrashesAndRetires(t *testing.T) {
	root := t.TempDir()
	x, _ := openIndex(t, root, func(o *itemindex.Options) { o.DisableXattr = true })
	reconcile(t, x)
	r := x.RootID()
	mk := func(id, parent, name string, dir bool) {
		t.Helper()
		if _, err := x.Put(itemindex.Item{ID: id, ParentID: parent, Name: name, IsDir: dir}); err != nil {
			t.Fatalf("Put %s: %v", id, err)
		}
	}
	mk("aaaaaaaaaaaaa", r, "docs", true)
	mk("bbbbbbbbbbbbb", "aaaaaaaaaaaaa", "x.txt", false)
	mk("ccccccccccccc", "aaaaaaaaaaaaa", "sub", true)
	mk("ddddddddddddd", "ccccccccccccc", "y.txt", false)

	// another item takes the name x.txt: the old row is lost, not live
	displaced, err := x.Put(itemindex.Item{ID: "eeeeeeeeeeeee", ParentID: "aaaaaaaaaaaaa", Name: "x.txt"})
	if err != nil || len(displaced) != 1 || displaced[0] != "bbbbbbbbbbbbb" {
		t.Fatalf("Put = %v, %v", displaced, err)
	}
	if b, _, _ := x.Get("bbbbbbbbbbbbb"); b.State != itemindex.StateLost {
		t.Errorf("displaced row = %+v", b)
	}
	if c, ok, _ := x.Child("aaaaaaaaaaaaa", "x.txt"); !ok || c.ID != "eeeeeeeeeeeee" {
		t.Errorf("Child = %+v ok=%v", c, ok)
	}
	// a lost item that turns up elsewhere is live again
	mk("bbbbbbbbbbbbb", "ccccccccccccc", "x-found.txt", false)
	if b, _, _ := x.Get("bbbbbbbbbbbbb"); b.State != itemindex.StateLive || b.ParentID != "ccccccccccccc" {
		t.Errorf("revived row = %+v", b)
	}

	// moving the folder is one row; the path follows
	mk("aaaaaaaaaaaaa", r, "documents", true)
	if got := pathOf(t, x, "ddddddddddddd"); got != "/documents/sub/y.txt" {
		t.Errorf("path after a folder rename = %s", got)
	}

	// trash the folder: one row changes, the chain shows it
	if ok, err := x.Trash("aaaaaaaaaaaaa", "123_doc"); err != nil || !ok {
		t.Fatalf("Trash = %v, %v", ok, err)
	}
	chain, _, _ := x.Chain("ddddddddddddd")
	trashed := false
	for _, it := range chain {
		trashed = trashed || it.State == itemindex.StateTrash
	}
	if !trashed {
		t.Errorf("a child of a trashed folder must show the trash in its chain")
	}
	if c, ok, _ := x.Child(r, "documents"); ok {
		t.Errorf("a trashed folder is not a live child: %+v", c)
	}
	// a new folder can take the name while the old one is in the trash
	mk("fffffffffffff", r, "documents", true)

	// deleting it from the trash retires it and everything below
	n, err := x.RetireTrash("123_doc")
	if err != nil || n != 5 { // documents, sub, y.txt, x-found.txt, eeeeeeeeeeeee
		t.Fatalf("RetireTrash = %d, %v", n, err)
	}
	for _, id := range []string{"aaaaaaaaaaaaa", "bbbbbbbbbbbbb", "ccccccccccccc", "ddddddddddddd", "eeeeeeeeeeeee"} {
		if it, _, _ := x.Get(id); it.State != itemindex.StateGone {
			t.Errorf("%s = %+v, want retired", id, it)
		}
	}
	if it, _, _ := x.Get("fffffffffffff"); it.State != itemindex.StateLive {
		t.Errorf("the new folder must not be touched")
	}
}

// Lose keeps the ID: the row is found by its inode and comes back live; a lost
// folder that is purged takes the rows that were left below it along.
func TestStore_LoseKeepsTheIDAndPurgeTakesTheOrphans(t *testing.T) {
	root := t.TempDir()
	x, _ := openIndex(t, root, func(o *itemindex.Options) { o.DisableXattr = true })
	reconcile(t, x)
	r := x.RootID()
	put := func(it itemindex.Item) {
		t.Helper()
		if _, err := x.Put(it); err != nil {
			t.Fatalf("Put %s: %v", it.ID, err)
		}
	}
	put(itemindex.Item{ID: "aaaaaaaaaaaaa", ParentID: r, Name: "docs", IsDir: true, Dev: 7, Ino: 100})
	put(itemindex.Item{ID: "bbbbbbbbbbbbb", ParentID: "aaaaaaaaaaaaa", Name: "x.txt", Dev: 7, Ino: 101})

	if ok, err := x.Lose("aaaaaaaaaaaaa"); err != nil || !ok {
		t.Fatalf("Lose = %v, %v", ok, err)
	}
	if ok, _ := x.Lose("aaaaaaaaaaaaa"); ok {
		t.Errorf("a lost row cannot be lost again")
	}
	if it, _, _ := x.Get("aaaaaaaaaaaaa"); it.State != itemindex.StateLost || it.GoneAt == 0 {
		t.Fatalf("lost row = %+v", it)
	}
	if _, ok, _ := x.Child(r, "docs"); ok {
		t.Errorf("a lost row is not a live child")
	}
	if rows, _ := x.ByInode(7, 100); len(rows) != 0 {
		t.Errorf("ByInode must not answer a lost row: %+v", rows)
	}
	if rows, _ := x.LostByInode(7, 100); len(rows) != 1 || rows[0].ID != "aaaaaaaaaaaaa" {
		t.Errorf("LostByInode = %+v", rows)
	}
	// it turns up again
	put(itemindex.Item{ID: "aaaaaaaaaaaaa", ParentID: r, Name: "docs2", IsDir: true, Dev: 7, Ino: 100})
	if it, _, _ := x.Get("aaaaaaaaaaaaa"); it.State != itemindex.StateLive || it.GoneAt != 0 {
		t.Fatalf("revived row = %+v", it)
	}

	// lost for good: after 30 days the row and what is left below it go
	if _, err := x.Lose("aaaaaaaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	if n, err := x.PurgeGone(time.Now()); err != nil || n != 0 {
		t.Fatalf("PurgeGone now = %d, %v; a fresh lost row is kept", n, err)
	}
	if n, err := x.PurgeGone(time.Now().Add(31 * 24 * time.Hour)); err != nil || n != 2 {
		t.Fatalf("PurgeGone later = %d, %v; want the folder and the file below it", n, err)
	}
	for _, id := range []string{"aaaaaaaaaaaaa", "bbbbbbbbbbbbb"} {
		if _, ok, _ := x.Get(id); ok {
			t.Errorf("%s is still in the index", id)
		}
	}
	if _, ok, _ := x.Get(r); !ok {
		t.Errorf("the root row must stay")
	}
}
