package storage_test

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"cloudvault/internal/storage"
)

func listed(t *testing.T, st *storage.Storage, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if _, _, _, err := st.ListDir(d, false, "", 0); err != nil {
			t.Fatalf("ListDir(%s): %v", d, err)
		}
	}
}

func rescan(st *storage.Storage) storage.RescanResult {
	return st.RescanOnce(context.Background())
}

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, rel)
	must(t, os.MkdirAll(filepath.Dir(full), 0755))
	must(t, os.WriteFile(full, []byte(content), 0644))
}

func TestRescan_FindsFilesAddedChangedAndRemovedOutsideTheAPI(t *testing.T) {
	st, root := newTestStorage(t)
	write(t, root, "d/a.txt", "aaa")
	write(t, root, "d/b.txt", "bbb")
	listed(t, st, "/d")

	write(t, root, "d/new.txt", "fresh")
	must(t, os.Remove(filepath.Join(root, "d", "a.txt")))
	write(t, root, "d/b.txt", "bbb and more")
	must(t, os.Chtimes(filepath.Join(root, "d", "b.txt"), time.Now(), time.Now().Add(-time.Hour)))

	var res storage.RescanResult
	evs := eventsAfter(t, st, func() { res = rescan(st) })
	wantEvents(t, evs, "remove /d/a.txt", "change /d/b.txt", "add /d/new.txt")
	if res.Dirs != 1 || res.Events != 3 {
		t.Fatalf("result = %+v", res)
	}
	if evs[1].Size != int64(len("bbb and more")) || evs[2].Size != 5 || evs[2].ETag == "" || evs[0].IsDir {
		t.Fatalf("events do not describe the files: %+v", evs)
	}
	// found once: the snapshot follows
	wantEvents(t, eventsAfter(t, st, func() { rescan(st) }))
}

func TestRescan_ReportsFoldersAddedAndRemovedOutsideTheAPI(t *testing.T) {
	st, root := newTestStorage(t)
	write(t, root, "d/sub/inner.txt", "i")
	listed(t, st, "/d", "/d/sub")

	must(t, os.MkdirAll(filepath.Join(root, "d", "made"), 0755))
	must(t, os.RemoveAll(filepath.Join(root, "d", "sub")))
	evs := eventsAfter(t, st, func() { rescan(st) })
	// the folder that is gone is reported once, by the listing of its parent
	// (the rescan of the folder itself finds nothing left to read)
	wantEvents(t, evs, "add /d/made", "remove /d/sub")
	if !evs[0].IsDir || !evs[1].IsDir {
		t.Fatalf("events should be folders: %+v", evs)
	}
	wantEvents(t, eventsAfter(t, st, func() { rescan(st) }))
}

func TestRescan_ASubfolderThatChangedShowsUpInItsParent(t *testing.T) {
	st, root := newTestStorage(t)
	write(t, root, "d/sub/one.txt", "1")
	// a coarse file system clock could give the next write the same time
	past := time.Now().Add(-time.Hour)
	must(t, os.Chtimes(filepath.Join(root, "d", "sub"), past, past))
	listed(t, st, "/", "/d") // /d/sub itself was never listed

	write(t, root, "d/sub/two.txt", "2")
	// /d/sub is only an entry of /d: its time moved, so that entry changed
	wantEvents(t, eventsAfter(t, st, func() { rescan(st) }), "change /d/sub")
}

func TestRescan_DoesNotReportWhatTheAPIAlreadyRecorded(t *testing.T) {
	st, root := newTestStorage(t)
	rescanFindsNothingAfterTheAPIChanges(t, st, root)
}

func TestRescanIDs_DoesNotReportWhatTheAPIAlreadyRecorded(t *testing.T) {
	st, root := newIDStorage(t)
	rescanFindsNothingAfterTheAPIChanges(t, st, root)
}

func rescanFindsNothingAfterTheAPIChanges(t *testing.T, st *storage.Storage, root string) {
	t.Helper()
	write(t, root, "d/a.txt", "a")
	write(t, root, "d/sub/s.txt", "s")
	write(t, root, "other/o.txt", "o")
	listed(t, st, "/", "/d", "/d/sub", "/other")

	api := eventsAfter(t, st, func() {
		must(t, st.CreateFile(bg, "/d/created.txt", []byte("c")))
		_, err := st.WriteFile("/d/a.txt", []byte("rewritten"), "")
		must(t, err)
		_, err = st.Rename(bg, "/d/created.txt", "/d/renamed.txt", "")
		must(t, err)
		must(t, st.Mkdir(bg, "/d/newdir"))
		must(t, st.CreateFile(bg, "/d/sub/deep.txt", []byte("deep")))
		_, _, err = st.Copy(bg, "/d/sub", "/other", "")
		must(t, err)
		_, _, err = st.Cut(bg, "/other/o.txt", "/d", false, "")
		must(t, err)
		_, _, err = st.SetTimes("/d/a.txt", 0, 1_600_000_000_000, "")
		must(t, err)
		item, err := st.MoveToTrash(bg, "/d/renamed.txt", "")
		must(t, err)
		mustRestore(t, st, item.ID)
		must(t, st.RemovePermanently(bg, "/d/sub/s.txt"))
		_, err = st.Rename(bg, "/d/newdir", "/d/moved-dir", "")
		must(t, err)
	})
	if len(api) < 10 {
		t.Fatalf("the API recorded only %d events: %s", len(api), brief(api))
	}
	if evs := eventsAfter(t, st, func() { rescan(st) }); len(evs) != 0 {
		t.Fatalf("the rescan repeated what the API recorded: %s", brief(evs))
	}
}

func TestRescan_OnlyLooksAtFoldersThatWereListed(t *testing.T) {
	st, root := newTestStorage(t)
	write(t, root, "seen/a.txt", "a")
	write(t, root, "unseen/b.txt", "b")
	listed(t, st, "/seen")
	write(t, root, "seen/x.txt", "x")
	write(t, root, "unseen/y.txt", "y")
	wantEvents(t, eventsAfter(t, st, func() { rescan(st) }), "add /seen/x.txt")
}

func TestRescan_IgnoresJunkTempFilesAndTheHiddenFolders(t *testing.T) {
	st, root := newTestStorage(t)
	listed(t, st, "/")
	write(t, root, "Thumbs.db", "junk")
	write(t, root, ".DS_Store", "junk")
	write(t, root, storage.UploadTempPrefix+"abc", "tmp")
	write(t, root, ".cv-write-1", "tmp")
	write(t, root, ".cache/thumbs/t.jpg", "cache")
	write(t, root, ".trash/x", "trash")
	wantEvents(t, eventsAfter(t, st, func() { rescan(st) }))
}

func TestRescan_ReadsRacingWithAPIChangesNeverBreaksTheJournal(t *testing.T) {
	st, root := newTestStorage(t)
	for _, d := range []string{"a", "b", "c"} {
		write(t, root, d+"/seed.txt", "s")
	}
	listed(t, st, "/", "/a", "/b", "/c")

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { // the rescan, over and over
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				rescan(st)
			}
		}
	}()
	var writers sync.WaitGroup
	for w, d := range []string{"/a", "/b", "/c"} {
		writers.Add(1)
		go func() {
			defer writers.Done()
			for i := 0; i < 60; i++ {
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
				if i%5 == 0 {
					if err := st.RemovePermanently(bg, d+"/seed.txt"); err != nil {
						t.Error(err)
					}
				}
				listed(t, st, d)
			}
		}()
	}
	writers.Wait()
	close(stop)
	wg.Wait()

	// quiet now: the snapshots and the disk must agree
	listed(t, st, "/", "/a", "/b", "/c")
	if evs := eventsAfter(t, st, func() { rescan(st) }); len(evs) != 0 {
		t.Fatalf("a quiet rescan still found changes: %s", brief(evs))
	}
}

func TestRescan_StepsAsideWhileShortRequestsRun(t *testing.T) {
	st, root := newTestStorage(t)
	write(t, root, "d/a.txt", "a")
	listed(t, st, "/d")
	write(t, root, "d/b.txt", "b")

	done := st.BeginOp()
	finished := make(chan time.Duration, 1)
	start := time.Now()
	go func() { rescan(st); finished <- time.Since(start) }()
	select {
	case d := <-finished:
		t.Fatalf("the rescan ran after %v while a request was running", d)
	case <-time.After(300 * time.Millisecond):
	}
	done()
	select {
	case d := <-finished:
		if d > 1500*time.Millisecond {
			t.Fatalf("the rescan took %v after the request ended", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the rescan never ran")
	}
	if got := allEvents(t, st); len(got) != 1 || got[0].Path != "/d/b.txt" {
		t.Fatalf("events = %s", brief(got))
	}
}

func TestRescan_WorkerRunsAtTheIntervalAndStops(t *testing.T) {
	st, root := newTestStorage(t)
	write(t, root, "d/a.txt", "a")
	listed(t, st, "/d")

	stop := make(chan struct{})
	st.StartRescanWorker(stop, 30*time.Millisecond)
	write(t, root, "d/dropped.txt", "x")
	deadline := time.Now().Add(5 * time.Second)
	for {
		if evs := allEvents(t, st); len(evs) == 1 && evs[0].Path == "/d/dropped.txt" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the worker did not find the file: %s", brief(allEvents(t, st)))
		}
		time.Sleep(20 * time.Millisecond)
	}
	close(stop)
	time.Sleep(100 * time.Millisecond)
	write(t, root, "d/after-stop.txt", "x")
	time.Sleep(200 * time.Millisecond)
	if evs := allEvents(t, st); len(evs) != 1 {
		t.Fatalf("the worker kept running after stop: %s", brief(evs))
	}

	// an interval of zero never starts anything
	st2, root2 := newTestStorage(t)
	write(t, root2, "d/a.txt", "a")
	listed(t, st2, "/d")
	st2.StartRescanWorker(make(chan struct{}), 0)
	write(t, root2, "d/b.txt", "b")
	time.Sleep(150 * time.Millisecond)
	if evs := allEvents(t, st2); len(evs) != 0 {
		t.Fatalf("a disabled rescan recorded %s", brief(evs))
	}
}
