package storage_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cloudvault/internal/storage"
	"cloudvault/internal/storage/junk"
)

// allEvents reads every event the journal still holds.
func allEvents(t *testing.T, st *storage.Storage) []storage.ChangeEvent {
	t.Helper()
	zero := int64(0)
	res := st.Journal().Read(&zero, "", 1<<30)
	if res.Reset {
		t.Fatalf("journal asked for a reset reading from 0: %+v", res)
	}
	return res.Events
}

// eventsAfter runs fn and returns the events it recorded.
func eventsAfter(t *testing.T, st *storage.Storage, fn func()) []storage.ChangeEvent {
	t.Helper()
	_, before := st.Journal().State()
	fn()
	res := st.Journal().Read(&before, "", 1<<30)
	if res.Reset {
		t.Fatalf("journal reset reading after %d", before)
	}
	return res.Events
}

func brief(evs []storage.ChangeEvent) string {
	var parts []string
	for _, e := range evs {
		s := e.Op + " " + e.Path
		if e.From != "" {
			s += " <- " + e.From
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "; ")
}

func wantEvents(t *testing.T, got []storage.ChangeEvent, want ...string) {
	t.Helper()
	if g := brief(got); g != strings.Join(want, "; ") {
		t.Fatalf("events = [%s], want [%s]", g, strings.Join(want, "; "))
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestJournal_EveryMutationRecordsTheRightEvent(t *testing.T) {
	st, root := newTestStorage(t)

	wantEvents(t, eventsAfter(t, st, func() { must(t, st.Mkdir(bg, "/docs")) }), "add /docs")
	if ev := allEvents(t, st)[0]; !ev.IsDir || ev.ETag != "" {
		t.Fatalf("folder event = %+v, want is_dir and no etag", ev)
	}
	// a folder made with its parents: one add per level, parents first
	wantEvents(t, eventsAfter(t, st, func() { must(t, st.Mkdir(bg, "/a/b/c")) }), "add /a", "add /a/b", "add /a/b/c")

	evs := eventsAfter(t, st, func() { must(t, st.CreateFile(bg, "/docs/one.txt", []byte("hello"))) })
	wantEvents(t, evs, "add /docs/one.txt")
	info, err := os.Stat(filepath.Join(root, "docs", "one.txt"))
	must(t, err)
	if evs[0].Size != 5 || evs[0].MtimeMs != info.ModTime().UnixMilli() || evs[0].ETag != storage.FileETag(info) || evs[0].IsDir {
		t.Fatalf("event = %+v does not describe the file (%d bytes, mtime %d, etag %s)", evs[0], info.Size(), info.ModTime().UnixMilli(), storage.FileETag(info))
	}
	// parents made on the way are announced before the file
	wantEvents(t, eventsAfter(t, st, func() { must(t, st.CreateFile(bg, "/new/deep/f.txt", nil)) }), "add /new", "add /new/deep", "add /new/deep/f.txt")

	// saving: a change of an existing file, an add for a new one
	wantEvents(t, eventsAfter(t, st, func() { _, err := st.WriteFile("/docs/one.txt", []byte("hello world"), ""); must(t, err) }), "change /docs/one.txt")
	wantEvents(t, eventsAfter(t, st, func() { _, err := st.WriteFile("/docs/fresh.txt", []byte("x"), ""); must(t, err) }), "add /docs/fresh.txt")

	evs = eventsAfter(t, st, func() {
		_, _, err := st.SetTimes("/docs/one.txt", 0, 1_700_000_000_000, "")
		must(t, err)
	})
	wantEvents(t, evs, "change /docs/one.txt")
	if evs[0].MtimeMs != 1_700_000_000_000 {
		t.Fatalf("change event mtime = %d, want the time that was set", evs[0].MtimeMs)
	}

	// a rename is one event, also for a folder with content
	evs = eventsAfter(t, st, func() { _, err := st.Rename(bg, "/docs/one.txt", "/docs/two.txt", ""); must(t, err) })
	wantEvents(t, evs, "rename /docs/two.txt <- /docs/one.txt")
	wantEvents(t, eventsAfter(t, st, func() { _, err := st.Rename(bg, "/docs", "/papers", ""); must(t, err) }), "rename /papers <- /docs")

	// copy: an add for the copied root only
	wantEvents(t, eventsAfter(t, st, func() { _, _, err := st.Copy(bg, "/papers/two.txt", "/papers/copy.txt", ""); must(t, err) }), "add /papers/copy.txt")
	wantEvents(t, eventsAfter(t, st, func() { _, _, err := st.Copy(bg, "/papers", "/mirror", ""); must(t, err) }), "add /mirror")
	wantEvents(t, eventsAfter(t, st, func() {
		must(t, st.Mkdir(bg, "/dst"))
		_, _, err := st.CopyMultiple(bg, []string{"/papers/two.txt", "/papers/fresh.txt"}, "/dst")
		must(t, err)
	}),
		"add /dst", "add /dst/two.txt", "add /dst/fresh.txt")

	// cut: one rename event per moved root
	wantEvents(t, eventsAfter(t, st, func() { _, _, err := st.Cut(bg, "/papers/copy.txt", "/dst", false, ""); must(t, err) }), "rename /dst/copy.txt <- /papers/copy.txt")
	must(t, st.Mkdir(bg, "/dst2"))
	wantEvents(t, eventsAfter(t, st, func() {
		moved, failed, _ := st.CutMultiple(bg, []string{"/mirror", "/papers/fresh.txt"}, "/dst2", false)
		if len(moved) != 2 || len(failed) != 0 {
			t.Fatalf("CutMultiple moved %v failed %v", moved, failed)
		}
	}), "rename /dst2/mirror <- /mirror", "rename /dst2/fresh.txt <- /papers/fresh.txt")
	// the same place again moves nothing
	wantEvents(t, eventsAfter(t, st, func() { _, _, _ = st.Cut(bg, "/dst/two.txt", "/dst", true, "") }))

	// delete: a remove, with what the item looked like
	evs = eventsAfter(t, st, func() { must(t, st.RemovePermanently(bg, "/dst/two.txt")) })
	wantEvents(t, evs, "remove /dst/two.txt")
	if evs[0].Size != 11 {
		t.Fatalf("remove event size = %d, want the size it had", evs[0].Size)
	}
	wantEvents(t, eventsAfter(t, st, func() { must(t, st.RemovePermanently(bg, "/dst/never-existed")) }))

	// trash: a remove; restoring is an add; emptying or purging is silent
	var item *storage.TrashItem
	wantEvents(t, eventsAfter(t, st, func() { var err error; item, err = st.MoveToTrash(bg, "/dst/copy.txt", ""); must(t, err) }), "remove /dst/copy.txt")
	wantEvents(t, eventsAfter(t, st, func() { mustRestore(t, st, item.ID) }), "add /dst/copy.txt")
	wantEvents(t, eventsAfter(t, st, func() {
		item, err := st.MoveToTrash(bg, "/dst/fresh.txt", "")
		must(t, err)
		_ = item
	}), "remove /dst/fresh.txt")
	wantEvents(t, eventsAfter(t, st, func() {
		items, err := st.ListTrash()
		must(t, err)
		for _, it := range items {
			must(t, st.DeletePermanentlyFromTrash(it.ID))
		}
		must(t, st.EmptyTrash())
		st.PurgeExpiredTrash()
	}))
}

func TestJournal_UploadRecordsAddOrChange(t *testing.T) {
	st, root := newTestStorage(t)
	place := func(name, content string) (string, bool) {
		spool, err := st.UploadSpoolDir()
		must(t, err)
		tmp := filepath.Join(spool, storage.UploadTempPrefix+name)
		must(t, os.WriteFile(tmp, []byte(content), 0644))
		dest := filepath.Join(root, "in", name)
		must(t, st.EnsureDir(filepath.Dir(dest)))
		_, statErr := os.Lstat(dest)
		replaced := statErr == nil
		must(t, st.MoveUploadIntoPlace(tmp, dest))
		st.RecordUpload(dest, replaced)
		return dest, replaced
	}
	wantEvents(t, eventsAfter(t, st, func() { place("a.bin", "one") }), "add /in", "add /in/a.bin")
	evs := eventsAfter(t, st, func() { place("a.bin", "second") })
	wantEvents(t, evs, "change /in/a.bin")
	if evs[0].Size != 6 {
		t.Fatalf("size = %d, want 6", evs[0].Size)
	}
}

func TestJournal_NeverRecordsTrashCacheTempOrJunk(t *testing.T) {
	st, root := newTestStorage(t)
	defer junk.SetIgnoreOSJunk(true)

	quiet := func(name string, fn func()) {
		t.Helper()
		if evs := eventsAfter(t, st, fn); len(evs) != 0 {
			t.Errorf("%s recorded [%s], want nothing", name, brief(evs))
		}
	}
	quiet("file under .cache", func() { must(t, st.CreateFile(bg, "/.cache/thumbs/x.jpg", []byte("x"))) })
	quiet("folder under .trash", func() { must(t, st.Mkdir(bg, "/.trash/sub")) })
	quiet("delete under .trash", func() { must(t, st.RemovePermanently(bg, "/.trash/sub")) })
	quiet("upload temp name", func() { must(t, st.CreateFile(bg, "/"+storage.UploadTempPrefix+"abc", nil)) })
	quiet("write temp name", func() { must(t, st.CreateFile(bg, "/.cv-write-123", nil)) })
	quiet("atomic save leaves no temp trail", func() {
		_, err := st.WriteFile("/.cv-write-keep", []byte("z"), "")
		must(t, err)
	})
	quiet("junk file (filter on)", func() { must(t, st.CreateFile(bg, "/Thumbs.db", nil)); must(t, st.CreateFile(bg, "/._x", nil)) })

	junk.SetIgnoreOSJunk(false)
	wantEvents(t, eventsAfter(t, st, func() {
		must(t, st.CreateFile(bg, "/Thumbs.db.keep", nil))
		must(t, st.CreateFile(bg, "/.DS_Store", nil))
	}),
		"add /Thumbs.db.keep", "add /.DS_Store")
	junk.SetIgnoreOSJunk(true)

	// a rename into the unjournaled trash folder is a remove for the clients
	must(t, st.CreateFile(bg, "/going.txt", []byte("g")))
	wantEvents(t, eventsAfter(t, st, func() { _, err := st.Rename(bg, "/going.txt", "/.trash/going.txt", ""); must(t, err) }), "remove /going.txt")
	_ = root
}

func TestJournal_ConcurrentMutationsGetConsecutiveOrderedSeq(t *testing.T) {
	st, _ := newTestStorage(t)
	const workers, each = 8, 40
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range each {
				name := fmt.Sprintf("/w%d-f%d.txt", w, i)
				if err := st.CreateFile(bg, name, []byte("x")); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()

	evs := allEvents(t, st)
	if len(evs) != workers*each {
		t.Fatalf("got %d events, want %d", len(evs), workers*each)
	}
	next := map[int]int{}
	for i, ev := range evs {
		if ev.Seq != int64(i+1) {
			t.Fatalf("event %d has seq %d, want %d", i, ev.Seq, i+1)
		}
		var w, n int
		if _, err := fmt.Sscanf(ev.Path, "/w%d-f%d.txt", &w, &n); err != nil {
			t.Fatal(err)
		}
		if n != next[w] {
			t.Fatalf("worker %d: event for file %d arrived when %d was expected (order within a worker broke)", w, n, next[w])
		}
		next[w]++
	}
}

func TestJournal_ReadWindowResetAndLimit(t *testing.T) {
	j := storage.NewJournal(storage.JournalOptions{RingSize: 5})
	epoch, seq := j.State()
	if seq != 0 || len(epoch) != 32 {
		t.Fatalf("new journal state = %q, %d", epoch, seq)
	}
	for i := 1; i <= 8; i++ {
		ev := j.Append(storage.ChangeEvent{Op: storage.OpAdd, Path: fmt.Sprintf("/f%d", i)})
		if ev.Seq != int64(i) {
			t.Fatalf("seq = %d, want %d", ev.Seq, i)
		}
	}
	at := func(n int64) *int64 { return &n }

	if r := j.Read(nil, "", 10); r.Reset || len(r.Events) != 0 || r.Seq != 8 || r.Epoch != epoch {
		t.Fatalf("bootstrap = %+v", r)
	}
	// ring keeps 4..8; position 3 still has everything after it
	r := j.Read(at(3), epoch, 10)
	if r.Reset || len(r.Events) != 5 || r.Events[0].Seq != 4 || r.Events[4].Seq != 8 || r.More {
		t.Fatalf("read from 3 = %+v", r)
	}
	if r := j.Read(at(2), "", 10); !r.Reset || len(r.Events) != 0 {
		t.Fatalf("a position older than the ring must reset: %+v", r)
	}
	if r := j.Read(at(9), "", 10); !r.Reset {
		t.Fatalf("a position in the future must reset: %+v", r)
	}
	if r := j.Read(at(5), "other-epoch", 10); !r.Reset {
		t.Fatalf("a different epoch must reset: %+v", r)
	}
	if r := j.Read(at(5), epoch, 10); r.Reset || len(r.Events) != 3 {
		t.Fatalf("matching epoch = %+v", r)
	}
	r = j.Read(at(3), "", 2)
	if r.Reset || len(r.Events) != 2 || !r.More || r.Events[1].Seq != 5 {
		t.Fatalf("limit 2 = %+v", r)
	}
	if r := j.Read(at(8), "", 2); r.Reset || len(r.Events) != 0 || r.More {
		t.Fatalf("caught up = %+v", r)
	}
}

func TestJournal_WakeFiresOnAppend(t *testing.T) {
	j := storage.NewJournal(storage.JournalOptions{})
	zero := int64(0)
	r := j.Read(&zero, "", 10)
	select {
	case <-r.Wake:
		t.Fatal("woken with nothing appended")
	default:
	}
	go j.Append(storage.ChangeEvent{Op: storage.OpAdd, Path: "/x"})
	select {
	case <-r.Wake:
	case <-time.After(5 * time.Second):
		t.Fatal("not woken by an append")
	}
}

func TestJournal_WaiterCap(t *testing.T) {
	j := storage.NewJournal(storage.JournalOptions{})
	for i := range storage.MaxJournalWaiters {
		if !j.AcquireWaiter() {
			t.Fatalf("waiter %d refused", i)
		}
	}
	if j.AcquireWaiter() {
		t.Fatal("waiter over the cap was accepted")
	}
	j.ReleaseWaiter()
	if !j.AcquireWaiter() {
		t.Fatal("a released place was not reusable")
	}
}

func openJournalAt(t *testing.T, path string, opts storage.JournalOptions) *storage.Journal {
	t.Helper()
	if opts.FlushInterval == 0 {
		opts.FlushInterval = 5 * time.Millisecond
	}
	j := storage.NewJournal(opts)
	if err := j.OpenJournalFile(path); err != nil {
		t.Fatalf("OpenJournalFile: %v", err)
	}
	return j
}

func TestJournal_RestartReloadsEventsAndKeepsEpoch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "j", "changes.log")
	j := openJournalAt(t, path, storage.JournalOptions{})
	epoch, _ := j.State()
	for i := 1; i <= 3; i++ {
		j.Append(storage.ChangeEvent{Op: storage.OpAdd, Path: fmt.Sprintf("/f%d", i), Size: int64(i), MtimeMs: 7, ETag: `"e"`})
	}
	must(t, j.Close())

	again := openJournalAt(t, path, storage.JournalOptions{})
	defer again.Close()
	e2, seq := again.State()
	if e2 != epoch || seq != 3 {
		t.Fatalf("after restart epoch %q seq %d, want %q 3", e2, seq, epoch)
	}
	zero := int64(0)
	r := again.Read(&zero, epoch, 10)
	if r.Reset || len(r.Events) != 3 || r.Events[2].Path != "/f3" || r.Events[1].Size != 2 || r.Events[0].ETag != `"e"` {
		t.Fatalf("reloaded = %+v", r)
	}
	if ev := again.Append(storage.ChangeEvent{Op: storage.OpAdd, Path: "/f4"}); ev.Seq != 4 {
		t.Fatalf("numbering continued at %d, want 4", ev.Seq)
	}
	must(t, again.Close())

	third := openJournalAt(t, path, storage.JournalOptions{})
	defer third.Close()
	if e3, s3 := third.State(); e3 != epoch || s3 != 4 {
		t.Fatalf("third start epoch %q seq %d", e3, s3)
	}
}

func TestJournal_StartsNewEpochWhenFileIsMissingDamagedOrUnclean(t *testing.T) {
	dir := t.TempDir()
	newEpochAt := func(path string) (string, int64) {
		j := openJournalAt(t, path, storage.JournalOptions{})
		defer j.Close()
		return j.State()
	}

	// missing
	p := filepath.Join(dir, "missing", "changes.log")
	if e, s := newEpochAt(p); len(e) != 32 || s != 0 {
		t.Fatalf("missing file: %q %d", e, s)
	}

	reopen := func(name string, mangle func(good []byte) []byte) {
		t.Helper()
		path := filepath.Join(dir, name)
		j := openJournalAt(t, path, storage.JournalOptions{})
		epoch, _ := j.State()
		j.Append(storage.ChangeEvent{Op: storage.OpAdd, Path: "/a"})
		j.Append(storage.ChangeEvent{Op: storage.OpAdd, Path: "/b"})
		must(t, j.Close())
		good, err := os.ReadFile(path)
		must(t, err)
		must(t, os.WriteFile(path, mangle(good), 0600))
		e2, s2 := newEpochAt(path)
		if e2 == epoch || s2 != 0 {
			t.Fatalf("%s: epoch %q seq %d, want a new epoch and seq 0", name, e2, s2)
		}
	}
	reopen("garbage", func([]byte) []byte { return []byte("this is not a journal\n") })
	reopen("empty", func([]byte) []byte { return nil })
	reopen("bad-middle-line", func(good []byte) []byte {
		lines := strings.SplitAfter(string(good), "\n")
		lines[1] = "{broken\n"
		return []byte(strings.Join(lines, ""))
	})
	reopen("sequence-gap", func(good []byte) []byte {
		lines := strings.SplitAfter(string(good), "\n")
		return []byte(lines[0] + lines[2] + lines[1]) // seq 2 then seq 1
	})
	reopen("torn-last-line", func(good []byte) []byte { return good[:len(good)-12] })
	reopen("no-closed-marker", func(good []byte) []byte {
		lines := strings.SplitAfter(string(good), "\n")
		return []byte(strings.Join(lines[:len(lines)-2], "")) // drop the marker (the last element is empty)
	})
}

func TestJournal_FileIsLockedAgainstASecondProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "changes.log")
	j := openJournalAt(t, path, storage.JournalOptions{})
	defer j.Close()
	other := storage.NewJournal(storage.JournalOptions{})
	if err := other.OpenJournalFile(path); err == nil {
		t.Fatal("a second journal opened a file that is in use")
	}
}

func TestJournal_FileIsCompactedToTheRing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "changes.log")
	opts := storage.JournalOptions{RingSize: 10, MaxFileBytes: 2000}
	j := openJournalAt(t, path, opts)
	epoch, _ := j.State()
	for i := 1; i <= 200; i++ {
		j.Append(storage.ChangeEvent{Op: storage.OpAdd, Path: fmt.Sprintf("/some/folder/file-%03d.txt", i), Size: 1})
		if i%25 == 0 {
			time.Sleep(20 * time.Millisecond) // let the writer run between batches
		}
	}
	must(t, j.Close())
	info, err := os.Stat(path)
	must(t, err)
	if info.Size() > 4000 {
		t.Fatalf("journal file is %d bytes after 200 events with a cap of 2000", info.Size())
	}

	again := openJournalAt(t, path, opts)
	defer again.Close()
	e2, seq := again.State()
	if e2 != epoch || seq != 200 {
		t.Fatalf("after compaction epoch %q seq %d, want %q 200", e2, seq, epoch)
	}
	at := int64(190)
	r := again.Read(&at, epoch, 100)
	if r.Reset || len(r.Events) != 10 || r.Events[0].Seq != 191 {
		t.Fatalf("tail after compaction = %+v", r)
	}
	if r := again.Read(ptr(int64(189)), epoch, 100); !r.Reset {
		t.Fatal("position older than the ring must reset after a reload")
	}
}

func ptr[T any](v T) *T { return &v }

func TestStorage_OpenJournalPutsTheFileInsideHiddenCache(t *testing.T) {
	st, root := newTestStorage(t)
	must(t, st.OpenJournal(storage.JournalOptions{FlushInterval: 5 * time.Millisecond}))
	must(t, st.CreateFile(bg, "/a.txt", []byte("a")))
	must(t, st.CloseJournal())

	if want := filepath.Join(root, ".cache", "journal", "changes.log"); st.JournalPath() != want {
		t.Fatalf("journal path = %s, want %s", st.JournalPath(), want)
	}
	if _, err := os.Stat(st.JournalPath()); err != nil {
		t.Fatalf("journal file missing: %v", err)
	}
	// users never see it
	items, _, _, err := st.ListDir("/", false, "", 0)
	must(t, err)
	for _, it := range items {
		if it.Name == ".cache" {
			t.Fatalf("listing shows the .cache folder: %+v", items)
		}
	}
	// and it is not journaled itself
	if evs := allEvents(t, st); len(evs) != 1 || evs[0].Path != "/a.txt" {
		t.Fatalf("events = %s", brief(evs))
	}
}

func TestJournal_ACleanStopAfterWakingWaitersKeepsTheEpoch(t *testing.T) {
	st, root := newTestStorage(t)
	must(t, st.OpenJournal(storage.JournalOptions{}))
	must(t, st.Mkdir(bg, "/a"))
	epoch, seq := st.Journal().State()

	// what the server does on SIGTERM: wake the waiters, then close the journal
	select {
	case <-st.Journal().ShuttingDown():
		t.Fatal("shutting down before anyone asked")
	default:
	}
	st.WakeJournalWaiters()
	st.WakeJournalWaiters() // twice is fine
	select {
	case <-st.Journal().ShuttingDown():
	default:
		t.Fatal("WakeJournalWaiters did not signal")
	}
	must(t, st.CloseJournal())

	st2, err := storage.New(storage.Options{RootDir: root, TrashDir: filepath.Join(root, ".trash")})
	must(t, err)
	must(t, st2.OpenJournal(storage.JournalOptions{}))
	defer st2.CloseJournal()
	if e2, s2 := st2.Journal().State(); e2 != epoch || s2 != seq {
		t.Fatalf("after a clean stop and start: epoch %q seq %d, want %q %d", e2, s2, epoch, seq)
	}
	select {
	case <-st2.Journal().ShuttingDown():
		t.Fatal("the new journal starts out shutting down")
	default:
	}
}
