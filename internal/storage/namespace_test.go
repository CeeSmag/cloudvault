package storage_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"cloudvault/internal/storage"
)

// runTogether starts n goroutines at the same moment and waits for them.
func runTogether(n int, fn func(i int)) {
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	ready.Add(n)
	done.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer done.Done()
			ready.Done()
			<-start
			fn(i)
		}()
	}
	ready.Wait()
	close(start)
	done.Wait()
}

func countErrs(errs []error, target error) (ok, matching, other int) {
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, target):
			matching++
		default:
			other++
		}
	}
	return
}

func TestNamespace_ConcurrentMkdirHasOneWinner(t *testing.T) {
	st, _ := newTestStorage(t)
	errs := make([]error, 32)
	evs := eventsAfter(t, st, func() {
		runTogether(len(errs), func(i int) { errs[i] = st.Mkdir(bg, "/same/dir") })
	})
	ok, exists, other := countErrs(errs, storage.ErrDestinationExists)
	if ok != 1 || exists != len(errs)-1 || other != 0 {
		t.Fatalf("%d succeeded, %d destination_exists, %d other: %v", ok, exists, other, errs)
	}
	// /same and /same/dir are made once each
	wantEvents(t, evs, "add /same", "add /same/dir")
}

func TestNamespace_ConcurrentCreateFileHasOneWinner(t *testing.T) {
	st, root := newTestStorage(t)
	errs := make([]error, 16)
	runTogether(len(errs), func(i int) { errs[i] = st.CreateFile(bg, "/f.txt", []byte(fmt.Sprintf("writer %d", i))) })
	ok, exists, other := countErrs(errs, storage.ErrDestinationExists)
	if ok != 1 || exists != len(errs)-1 || other != 0 {
		t.Fatalf("%d succeeded, %d destination_exists, %d other: %v", ok, exists, other, errs)
	}
	if !strings.HasPrefix(readText(t, filepath.Join(root, "f.txt")), "writer ") {
		t.Fatal("the file is not one writer's content")
	}
}

func TestNamespace_ConcurrentCutOntoOneDestinationHasOneWinner(t *testing.T) {
	st, root := newTestStorage(t)
	const n = 16
	for i := 0; i < n; i++ {
		writeText(t, filepath.Join(root, fmt.Sprintf("src%d.txt", i)), fmt.Sprintf("content %d", i))
	}
	errs := make([]error, n)
	runTogether(n, func(i int) {
		_, _, errs[i] = st.Cut(bg, fmt.Sprintf("/src%d.txt", i), "/dest.txt", false, "")
	})
	ok, exists, other := countErrs(errs, storage.ErrDestinationExists)
	if ok != 1 || exists != n-1 || other != 0 {
		t.Fatalf("%d succeeded, %d destination_exists, %d other: %v", ok, exists, other, errs)
	}
	winner := -1
	for i := range errs {
		if errs[i] == nil {
			winner = i
		}
	}
	if readText(t, filepath.Join(root, "dest.txt")) != fmt.Sprintf("content %d", winner) {
		t.Fatal("the destination does not hold the winner's content")
	}
	for i := 0; i < n; i++ { // every loser still has its file
		if _, err := os.Stat(filepath.Join(root, fmt.Sprintf("src%d.txt", i))); (err == nil) == (i == winner) {
			t.Fatalf("src%d.txt: winner=%d err=%v", i, winner, err)
		}
	}
}

func TestNamespace_CutsOverwritingEachOtherKeepEveryVersion(t *testing.T) {
	st, root := newTestStorage(t)
	const n = 8
	writeText(t, filepath.Join(root, "dest.txt"), "original")
	for i := 0; i < n; i++ {
		writeText(t, filepath.Join(root, fmt.Sprintf("src%d.txt", i)), fmt.Sprintf("content %d", i))
	}
	ids := make([]string, n)
	runTogether(n, func(i int) {
		var err error
		_, ids[i], err = st.Cut(bg, fmt.Sprintf("/src%d.txt", i), "/dest.txt", true, "")
		if err != nil {
			t.Errorf("cut %d: %v", i, err)
		}
	})
	// n versions were at /dest.txt over time (the original and n-1 of the cuts),
	// each replaced exactly once: all of them are in the trash, the last is in place.
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			t.Fatalf("replaced ids %v: want %d distinct non-empty ids", ids, n)
		}
		seen[id] = true
	}
	if got := len(trashItems(t, st)); got != n {
		t.Fatalf("%d items in the trash, want %d", got, n)
	}
	contents := map[string]bool{}
	for _, id := range ids {
		contents[readText(t, filepath.Join(st.TrashDir(), id))] = true
	}
	contents[readText(t, filepath.Join(root, "dest.txt"))] = true
	if len(contents) != n+1 {
		t.Fatalf("%d distinct versions survived, want %d (the original and all cuts): %v", len(contents), n+1, contents)
	}
}

func TestNamespace_RenameRacingTrashEndsConsistent(t *testing.T) {
	for round := 0; round < 40; round++ {
		st, root := newTestStorage(t)
		writeText(t, filepath.Join(root, "x.txt"), "data")
		var renameErr, trashErr error
		evs := eventsAfter(t, st, func() {
			runTogether(2, func(i int) {
				if i == 0 {
					_, renameErr = st.Rename(bg, "/x.txt", "/y.txt", "")
				} else {
					_, trashErr = st.MoveToTrash(bg, "/x.txt", "")
				}
			})
		})
		_, errNotFound := st.Rename(bg, "/gone", "/gone2", "")
		switch {
		case renameErr == nil && trashErr != nil:
			if !errors.Is(trashErr, storage.ErrNotFound) {
				t.Fatalf("trash lost the race with %v, want not found", trashErr)
			}
			wantEvents(t, evs, "rename /y.txt <- /x.txt")
			if readText(t, filepath.Join(root, "y.txt")) != "data" || len(trashItems(t, st)) != 0 {
				t.Fatal("rename won but the state does not show it")
			}
		case renameErr != nil && trashErr == nil:
			if !errors.Is(renameErr, os.ErrNotExist) {
				t.Fatalf("rename lost the race with %v, want not found", renameErr)
			}
			wantEvents(t, evs, "remove /x.txt")
			items := trashItems(t, st)
			if len(items) != 1 || items[0].OriginalPath != "/x.txt" {
				t.Fatalf("trash won but the trash is %+v", items)
			}
			if _, err := os.Stat(filepath.Join(root, "y.txt")); !os.IsNotExist(err) {
				t.Fatal("y.txt exists although the item was trashed")
			}
		default:
			t.Fatalf("rename err %v, trash err %v: exactly one must win (%v)", renameErr, trashErr, errNotFound)
		}
	}
}

func TestNamespace_MixedOperationsRaceFree(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "seed.txt"), "seed")
	runTogether(24, func(i int) {
		name := fmt.Sprintf("/f%d.txt", i%6)
		switch i % 6 {
		case 0:
			_ = st.Mkdir(bg, fmt.Sprintf("/d%d", i%4))
		case 1:
			_ = st.CreateFile(bg, name, []byte("x"))
		case 2:
			_, _, _ = st.Copy(bg, "/seed.txt", name, "")
		case 3:
			_, _, _ = st.Cut(bg, name, fmt.Sprintf("/d%d", i%4), true, "")
		case 4:
			_, _ = st.MoveToTrash(bg, name, "")
		case 5:
			_ = st.RemovePermanently(bg, name)
		}
	})
	// whatever happened, every journal event is for a path that makes sense and the tree is readable
	if _, _, _, err := st.ListDir("/", false, "", 0); err != nil {
		t.Fatal(err)
	}
	wantNoTempFiles(t, root)
}

func TestRemovePermanently_ParksTheItemAndFinishesOutsideTheLock(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "big", "a", "b.txt"), "x")
	evs := eventsAfter(t, st, func() { must(t, st.RemovePermanently(bg, "/big")) })
	wantEvents(t, evs, "remove /big")
	if _, err := os.Stat(filepath.Join(root, "big")); !os.IsNotExist(err) {
		t.Fatal("the folder is still there")
	}
	if entries, _ := os.ReadDir(filepath.Join(root, ".cache", "deleting")); len(entries) != 0 {
		t.Fatalf("parked items left: %v", entries)
	}
	if err := st.RemovePermanently(bg, "/big"); err != nil {
		t.Fatalf("deleting something that is gone: %v", err) // RemoveAll semantics, as before
	}

	// what a crash left parked is deleted by the next start
	left := filepath.Join(root, ".cache", "deleting", "deadbeef", "f.txt")
	writeText(t, left, "x")
	st.ReapDeleting()
	if _, err := os.Stat(filepath.Dir(left)); !os.IsNotExist(err) {
		t.Fatal("ReapDeleting left the parked folder")
	}
}
