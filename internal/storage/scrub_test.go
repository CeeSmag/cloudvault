package storage_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"cloudvault/internal/storage"
)

// instant is a Sleep that never waits, so a pass runs at once.
func instant(time.Duration, <-chan struct{}) bool { return true }

type scrubFixture struct {
	t     *testing.T
	st    *storage.Storage
	root  string
	found []string
	mu    sync.Mutex
}

func newScrubFixture(t *testing.T) *scrubFixture {
	t.Helper()
	dir := t.TempDir()
	st, err := storage.New(storage.Options{RootDir: filepath.Join(dir, "vault"), TrashDir: filepath.Join(dir, "vault", ".trash")})
	if err != nil {
		t.Fatal(err)
	}
	return &scrubFixture{t: t, st: st, root: st.RootDir()}
}

// file writes a file under the vault and, when record is set, lets the server
// record its checksum.
func (f *scrubFixture) file(rel, content string, record bool) string {
	f.t.Helper()
	p := filepath.Join(f.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
	if record {
		if _, err := storage.CheckFile(context.Background(), p, storage.CheckOptions{}); err != nil {
			f.t.Fatal(err)
		}
	}
	return p
}

func (f *scrubFixture) opts() storage.ScrubOptions {
	return storage.ScrubOptions{Sleep: instant, OnDamaged: func(rel string, _ storage.ChecksumResult) {
		f.mu.Lock()
		f.found = append(f.found, rel)
		f.mu.Unlock()
	}}
}

func TestScrubFindsSilentDamageAndLeavesOtherFilesAlone(t *testing.T) {
	f := newScrubFixture(t)
	bad := f.file("docs/bad.bin", "will be damaged", true)
	good := f.file("docs/good.bin", "stays fine", true)
	unrecorded := f.file("docs/none.bin", "no record", false)
	f.file(".trash/old.bin", "in the trash", true)
	f.file(".cache/thumb.bin", "cache", true)
	info, _ := os.Stat(good)
	if rec := storage.RecordedChecksum(good, info); rec.SHA256 == "" {
		t.Skip("filesystem keeps no extended attributes")
	}
	damageFile(t, bad)

	stop := make(chan struct{})
	if !f.st.ScrubOnce(stop, f.opts()) {
		t.Fatal("the pass was interrupted")
	}

	if !slices.Equal(f.found, []string{"/docs/bad.bin"}) {
		t.Fatalf("damage reported for %v, want only /docs/bad.bin", f.found)
	}
	st := f.st.ScrubStatus()
	if st.Damaged != 1 || !slices.Equal(st.DamagedFiles, []string{"/docs/bad.bin"}) {
		t.Fatalf("status: %+v", st)
	}
	if st.Recorded != 2 || st.Due != 2 || st.Checked != 2 || st.LastPass == 0 || st.Running {
		t.Fatalf("pass counts: %+v (only the two recorded files in the vault count)", st)
	}
	// The good file was confirmed; the unrecorded one still has no record.
	if rec := storage.RecordedChecksum(good, mustStat(t, good)); rec.VerifiedAt == 0 || rec.Damaged {
		t.Fatalf("good file: %+v", rec)
	}
	if rec := storage.RecordedChecksum(unrecorded, mustStat(t, unrecorded)); rec.SHA256 != "" {
		t.Fatal("the scrub recorded a hash for a file that had none")
	}
	// The record of the damaged file is still the good one.
	if rec := storage.RecordedChecksum(bad, mustStat(t, bad)); !rec.Damaged || rec.SHA256 != sumOf([]byte("will be damaged")) {
		t.Fatalf("damaged file: %+v", rec)
	}
}

func mustStat(t *testing.T, p string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func TestScrubOnlyReadsFilesThatAreDue(t *testing.T) {
	f := newScrubFixture(t)
	p := f.file("a.bin", "verified recently", true)
	if rec := storage.RecordedChecksum(p, mustStat(t, p)); rec.SHA256 == "" {
		t.Skip("filesystem keeps no extended attributes")
	}
	stop := make(chan struct{})
	f.st.ScrubOnce(stop, f.opts()) // first pass: never verified, so due; stamps it

	damageFile(t, p)
	f.st.ScrubOnce(stop, f.opts()) // verified a moment ago: not due, not read
	if len(f.found) != 0 || f.st.ScrubStatus().Due != 0 {
		t.Fatalf("a file verified a moment ago was read again: found %v, %+v", f.found, f.st.ScrubStatus())
	}

	later := f.opts()
	later.Now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	f.st.ScrubOnce(stop, later) // a week later it is due and the damage shows
	if !slices.Equal(f.found, []string{"/a.bin"}) {
		t.Fatalf("after a week: found %v", f.found)
	}

	// A second pass does not announce the same damage again.
	f.st.ScrubOnce(stop, later)
	if len(f.found) != 1 {
		t.Fatalf("damage announced twice: %v", f.found)
	}
}

func TestScrubCountsMarksThatWereThereBeforeARestart(t *testing.T) {
	f := newScrubFixture(t)
	p := f.file("x.bin", "marked before restart", true)
	if rec := storage.RecordedChecksum(p, mustStat(t, p)); rec.SHA256 == "" {
		t.Skip("filesystem keeps no extended attributes")
	}
	damageFile(t, p)
	if res, _ := storage.CheckFile(context.Background(), p, storage.CheckOptions{Refresh: true}); !res.Damaged {
		t.Fatal("damage not found")
	}

	fresh, err := storage.New(storage.Options{RootDir: f.root, TrashDir: filepath.Join(f.root, ".trash")})
	if err != nil {
		t.Fatal(err)
	}
	opts := f.opts()
	opts.MaxAge = 1000 * 24 * time.Hour // nothing is due: only the walk counts
	fresh.ScrubOnce(make(chan struct{}), opts)
	if st := fresh.ScrubStatus(); st.Damaged != 1 || len(f.found) != 0 {
		t.Fatalf("status %+v, announced %v", st, f.found)
	}
	fresh.ClearDamaged("/x.bin")
	if fresh.ScrubStatus().Damaged != 0 {
		t.Fatal("ClearDamaged did not clear")
	}
	fresh.NoteDamaged("/y.bin")
	if st := fresh.ScrubStatus(); st.Damaged != 1 || st.DamagedFiles[0] != "/y.bin" {
		t.Fatalf("NoteDamaged: %+v", st)
	}
}

func TestScrubStopsWhenAsked(t *testing.T) {
	f := newScrubFixture(t)
	for _, n := range []string{"1", "2", "3"} {
		f.file(n+".bin", "content "+n, true)
	}
	stop := make(chan struct{})
	opts := f.opts()
	calls := 0
	opts.Sleep = func(time.Duration, <-chan struct{}) bool {
		calls++
		if calls == 1 {
			close(stop) // asked to stop after the first file
			return false
		}
		return true
	}
	if f.st.ScrubOnce(stop, opts) {
		t.Fatal("the pass ignored the stop signal")
	}
	if st := f.st.ScrubStatus(); st.Running || st.Checked > 1 {
		t.Fatalf("after the stop: %+v", st)
	}
}

func TestScrubWorkerRunsAndStops(t *testing.T) {
	f := newScrubFixture(t)
	p := f.file("w.bin", "worker file", true)
	if rec := storage.RecordedChecksum(p, mustStat(t, p)); rec.SHA256 == "" {
		t.Skip("filesystem keeps no extended attributes")
	}
	damageFile(t, p)
	stop := make(chan struct{})
	opts := f.opts()
	opts.StartDelay, opts.Interval = time.Millisecond, time.Hour
	opts.Sleep = nil // the real sleep, so the stop channel is honoured
	f.st.StartScrubWorker(stop, opts)
	deadline := time.Now().Add(5 * time.Second)
	for f.st.ScrubStatus().Damaged == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	close(stop)
	if st := f.st.ScrubStatus(); !st.Enabled || st.Damaged != 1 {
		t.Fatalf("worker status: %+v", st)
	}
}
