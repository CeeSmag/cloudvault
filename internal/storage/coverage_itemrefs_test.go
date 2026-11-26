package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/storage/itemindex"
)

func newStorageWithIndex(t *testing.T) (*Storage, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "vault")
	trash := filepath.Join(root, ".trash")
	st, err := New(Options{RootDir: root, TrashDir: trash})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := st.OpenIndex(IndexOptions{}); err != nil {
		t.Fatalf("OpenIndex: %v", err)
	}
	if err := st.WaitIndex(); err != nil {
		t.Fatalf("WaitIndex: %v", err)
	}
	t.Cleanup(func() {
		_ = st.CloseIndex()
		_ = st.CloseJournal()
	})
	return st, root
}

func TestItemRefs_ResolutionErrorsAndHelpers(t *testing.T) {
	// Pure name & ref helpers
	if ValidItemName("") || ValidItemName(".") || ValidItemName("..") || ValidItemName("a/b") || ValidItemName("a\\b") || ValidItemName("a\x00b") || ValidItemName(strings.Repeat("x", 256)) {
		t.Fatal("invalid item names should fail ValidItemName")
	}
	if !ValidItemName("notes.txt") {
		t.Fatal("valid item name failed")
	}
	if !IsItemRef(ItemRefPath("abc")) || IsItemRef("/plain") {
		t.Fatal("IsItemRef mismatch")
	}
	if RefID(ItemRefPath("abc")) != "abc" || RefID(ItemRefDest("p", "n")) != "" || RefID("/plain") != "" {
		t.Fatal("RefID mismatch")
	}

	// IDErrorCode covers all sentinel errors and non-ID errors
	for _, err := range []error{ErrIDInTrash, ErrIDStale, ErrIndexRebuilding, ErrIDsUnsupported, ErrInvalidItemID, ErrNotADirectory} {
		code, msg, ok := IDErrorCode(err)
		if !ok || code == "" || msg == "" {
			t.Errorf("IDErrorCode(%v) = (%q, %q, %v)", err, code, msg, ok)
		}
	}
	if _, _, ok := IDErrorCode(errors.New("other")); ok {
		t.Fatal("unrelated error should return ok=false")
	}

	// Storage without index returns ErrIDsUnsupported
	noIdxRoot := filepath.Join(t.TempDir(), "vault")
	noIdx, err := New(Options{RootDir: noIdxRoot, TrashDir: filepath.Join(noIdxRoot, ".trash")})
	if err != nil {
		t.Fatal(err)
	}
	validFakeID := "aaaaaaaaaaaaa"
	if _, err := noIdx.ResolveItemPath(validFakeID); !errors.Is(err, ErrIDsUnsupported) {
		t.Fatalf("without index err = %v, want ErrIDsUnsupported", err)
	}
	if _, err := noIdx.ResolveItemPath("bad!"); !errors.Is(err, ErrInvalidItemID) {
		t.Fatalf("invalid id err = %v, want ErrInvalidItemID", err)
	}
	if p, err := noIdx.ResolveItemRef("/plain/path"); err != nil || p != "/plain/path" {
		t.Fatalf("ResolveItemRef plain = (%q, %v)", p, err)
	}

	// Storage with index
	st, root := newStorageWithIndex(t)
	ctx := context.Background()
	if err := st.Mkdir(ctx, "/docs"); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateFile(ctx, "/docs/a.txt", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	docsRef := st.eventRef(filepath.Join(root, "docs"))
	fileRef := st.eventRef(filepath.Join(root, "docs", "a.txt"))
	if docsRef.ID == "" || fileRef.ID == "" {
		t.Fatalf("expected item IDs, got docs=%+v file=%+v", docsRef, fileRef)
	}

	// ResolveItemPath, WithItem, ResolveItemRef (refItem, refSibling, refDest)
	if rel, err := st.ResolveItemPath(fileRef.ID); err != nil || rel != "/docs/a.txt" {
		t.Fatalf("ResolveItemPath = (%q, %v)", rel, err)
	}
	if rel, err := st.ResolveItemRef(ItemRefPath(fileRef.ID)); err != nil || rel != "/docs/a.txt" {
		t.Fatalf("ResolveItemRef(path) = (%q, %v)", rel, err)
	}
	if rel, err := st.ResolveItemRef(ItemRefSibling(fileRef.ID, "b.txt")); err != nil || rel != "/docs/b.txt" {
		t.Fatalf("ResolveItemRef(sibling) = (%q, %v)", rel, err)
	}
	if rel, err := st.ResolveItemRef(ItemRefDest(docsRef.ID, "")); err != nil || rel != "/docs" {
		t.Fatalf("ResolveItemRef(dest empty) = (%q, %v)", rel, err)
	}
	if rel, err := st.ResolveItemRef(ItemRefDest(docsRef.ID, "c.txt")); err != nil || rel != "/docs/c.txt" {
		t.Fatalf("ResolveItemRef(dest named) = (%q, %v)", rel, err)
	}
	var gotRel string
	if err := st.WithItem(fileRef.ID, func(rel, full string) error {
		gotRel = rel
		return nil
	}); err != nil || gotRel != "/docs/a.txt" {
		t.Fatalf("WithItem = (%q, %v)", gotRel, err)
	}

	// Invalid sibling/dest names, sibling of root, dest on regular file, unknown ID
	if _, err := st.ResolveItemRef(ItemRefSibling(fileRef.ID, "../bad")); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("invalid sibling name err = %v", err)
	}
	if _, err := st.ResolveItemRef(ItemRefSibling(st.ix().RootID(), "x")); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("sibling of root err = %v", err)
	}
	if _, err := st.ResolveItemRef(ItemRefDest(fileRef.ID, "x")); !errors.Is(err, ErrNotADirectory) {
		t.Fatalf("dest on file err = %v, want ErrNotADirectory", err)
	}
	if _, err := st.ResolveItemRef(ItemRefDest(docsRef.ID, "../bad")); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("invalid dest name err = %v", err)
	}
	if _, err := st.ResolveItemPath(validFakeID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id err = %v, want ErrNotFound", err)
	}

	// StateTrash (both item itself and child under trashed dir), StateLost, StateGone, and disk mismatch (ErrIDStale)
	if _, err := st.MoveToTrash(ctx, "/docs/a.txt", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ResolveItemPath(fileRef.ID); !errors.Is(err, ErrIDInTrash) {
		t.Fatalf("trashed item err = %v, want ErrIDInTrash", err)
	}

	// Create sub/f2, trash parent sub -> child resolves as ErrIDInTrash
	if err := st.CreateFile(ctx, "/sub/f2.txt", []byte("x")); err != nil {
		t.Fatal(err)
	}
	f2Ref := st.eventRef(filepath.Join(root, "sub", "f2.txt"))
	if _, err := st.MoveToTrash(ctx, "/sub", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ResolveItemPath(f2Ref.ID); !errors.Is(err, ErrIDInTrash) {
		t.Fatalf("child under trashed dir err = %v, want ErrIDInTrash", err)
	}

	// Create file and mark lost -> ErrIDStale; delete permanently -> ErrNotFound (StateGone)
	if err := st.CreateFile(ctx, "/docs/lost.txt", []byte("x")); err != nil {
		t.Fatal(err)
	}
	lostRef := st.eventRef(filepath.Join(root, "docs", "lost.txt"))
	if _, err := st.ix().Lose(lostRef.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ResolveItemPath(lostRef.ID); !errors.Is(err, ErrIDStale) {
		t.Fatalf("lost item err = %v, want ErrIDStale", err)
	}

	if err := st.CreateFile(ctx, "/docs/gone.txt", []byte("x")); err != nil {
		t.Fatal(err)
	}
	goneRef := st.eventRef(filepath.Join(root, "docs", "gone.txt"))
	if err := st.RemovePermanently(ctx, "/docs/gone.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ResolveItemPath(goneRef.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("retired item err = %v, want ErrNotFound", err)
	}

	// Remove file behind index's back -> diskHasItem false -> ErrIDStale
	if err := st.CreateFile(ctx, "/docs/vanished.txt", []byte("x")); err != nil {
		t.Fatal(err)
	}
	vanRef := st.eventRef(filepath.Join(root, "docs", "vanished.txt"))
	if err := os.Remove(filepath.Join(root, "docs", "vanished.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ResolveItemPath(vanRef.ID); !errors.Is(err, ErrIDStale) {
		t.Fatalf("vanished file err = %v, want ErrIDStale", err)
	}

	// Catchup paths: normal catchup, purgeRetiredIDsAt, wrong epoch, below floor
	epoch, _ := st.Journal().State()
	if res, ok, err := st.Catchup(epoch, 0, 100); err != nil || !ok || len(res.Events) == 0 {
		t.Fatalf("Catchup = (%+v, %v, %v)", res, ok, err)
	}
	if _, ok, err := st.Catchup("wrong-epoch", 0, 10); err != nil || ok {
		t.Fatalf("Catchup wrong epoch = (%v, %v)", ok, err)
	}
	st.purgeRetiredIDsAt(time.Now().Add(40 * 24 * time.Hour))
	// Raise floor via event without ID
	st.emit(ChangeEvent{Op: OpAdd, Path: "/docs/noid.txt"})
	_, seqNow := st.Journal().State()
	if _, ok, _ := st.Catchup(epoch, seqNow-1, 10); ok {
		t.Fatal("Catchup below raised floor should return ok=false")
	}
	// Unknown / rebuilding state
	_ = itemindex.StateLive
}
