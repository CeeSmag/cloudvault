package journal_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cloudvault/internal/storage/journal"
)

func TestLogRingPaginationStaleAndWake(t *testing.T) {
	j := journal.New(journal.Options{RingSize: 3})
	epoch, seq := j.State()
	if len(epoch) != 32 || seq != 0 {
		t.Fatalf("initial state = (%q, %d), want 32-hex epoch and seq 0", epoch, seq)
	}

	// Bootstrap read (since == nil) returns current position and Wake channel.
	boot := j.Read(nil, "", 10)
	if boot.Epoch != epoch || boot.Seq != 0 || len(boot.Events) != 0 || boot.Reset {
		t.Fatalf("bootstrap = %+v", boot)
	}

	// Appending closes the prior Wake channel and increments sequence numbers.
	j.Append(journal.Event{Op: journal.OpAdd, Path: "/a"})
	select {
	case <-boot.Wake:
	default:
		t.Fatal("Wake channel was not closed after Append")
	}

	for _, p := range []string{"/b", "/c", "/d", "/e"} {
		j.Append(journal.Event{Op: journal.OpAdd, Path: p})
	}
	// Ring holds seq 3 (/c), 4 (/d), 5 (/e).
	since2 := int64(2)
	page := j.Read(&since2, epoch, 2)
	if page.Reset || !page.More || len(page.Events) != 2 || page.Events[0].Path != "/c" || page.Events[1].Path != "/d" {
		t.Fatalf("page = %+v", page)
	}

	// Reading up to latest returns empty without Reset.
	since5 := int64(5)
	atHead := j.Read(&since5, epoch, 10)
	if atHead.Reset || atHead.More || len(atHead.Events) != 0 {
		t.Fatalf("atHead = %+v", atHead)
	}

	// Position older than ring with matching epoch sets Reset and Stale.
	since1 := int64(1)
	stale := j.Read(&since1, epoch, 10)
	if !stale.Reset || !stale.Stale || len(stale.Events) != 0 {
		t.Fatalf("stale = %+v, want Reset=true Stale=true", stale)
	}

	// Wrong epoch, negative since, or ahead of seq set Reset=true, Stale=false.
	wrongEpoch := j.Read(&since2, "00000000000000000000000000000000", 10)
	if !wrongEpoch.Reset || wrongEpoch.Stale {
		t.Fatalf("wrongEpoch = %+v, want Reset=true Stale=false", wrongEpoch)
	}
	neg := int64(-1)
	if r := j.Read(&neg, epoch, 10); !r.Reset || r.Stale {
		t.Fatalf("negative since = %+v", r)
	}
	ahead := int64(99)
	if r := j.Read(&ahead, epoch, 10); !r.Reset || r.Stale {
		t.Fatalf("ahead since = %+v", r)
	}
}

func TestLogWaitersAndShutdownSignal(t *testing.T) {
	j := journal.New(journal.Options{})
	for i := range journal.MaxWaiters {
		if !j.AcquireWaiter() {
			t.Fatalf("AcquireWaiter failed at %d", i)
		}
	}
	if j.AcquireWaiter() {
		t.Fatal("AcquireWaiter exceeded MaxWaiters")
	}
	if got := j.WaitersNow(); got != journal.MaxWaiters {
		t.Fatalf("WaitersNow = %d, want %d", got, journal.MaxWaiters)
	}
	j.ReleaseWaiter()
	if got := j.WaitersNow(); got != journal.MaxWaiters-1 {
		t.Fatalf("WaitersNow after release = %d", got)
	}

	select {
	case <-j.ShuttingDown():
		t.Fatal("ShuttingDown closed before WakeWaiters")
	default:
	}
	j.WakeWaiters()
	j.WakeWaiters() // idempotent
	select {
	case <-j.ShuttingDown():
	default:
		t.Fatal("ShuttingDown not closed after WakeWaiters")
	}
	// Closing a memory-only journal is a no-op.
	if err := j.Close(); err != nil {
		t.Fatalf("Close memory-only: %v", err)
	}
}

func TestLogPersistenceReopenLockAndCompaction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal", "changes.log")
	opts := journal.Options{
		RingSize:      4,
		MaxFileBytes:  400,
		FlushInterval: 10 * time.Millisecond,
	}

	j := journal.New(opts)
	if err := j.OpenJournalFile(path); err != nil {
		t.Fatalf("OpenJournalFile: %v", err)
	}
	epoch1, _ := j.State()

	// Another Log cannot open the same file while it is locked.
	other := journal.New(opts)
	if err := other.OpenJournalFile(path); !errors.Is(err, journal.ErrLocked) {
		t.Fatalf("second OpenJournalFile err = %v, want ErrLocked", err)
	}

	for i := range 10 {
		j.Append(journal.Event{Op: journal.OpAdd, Path: fmt.Sprintf("/file-%02d.txt", i)})
	}
	if err := j.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Double Close is safe.
	if err := j.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	// Clean reopen keeps the same epoch and the last RingSize events.
	j2 := journal.New(opts)
	if err := j2.OpenJournalFile(path); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	epoch2, seq2 := j2.State()
	if epoch2 != epoch1 || seq2 != 10 {
		t.Fatalf("reopen state = (%q, %d), want (%q, 10)", epoch2, seq2, epoch1)
	}
	since6 := int64(6)
	res := j2.Read(&since6, epoch2, 10)
	if res.Reset || len(res.Events) != 4 || res.Events[0].Seq != 7 || res.Events[3].Seq != 10 {
		t.Fatalf("reopen events = %+v", res)
	}

	// Reopening with a smaller MaxFileBytes compacts on open while keeping epoch.
	if err := j2.Close(); err != nil {
		t.Fatalf("Close j2: %v", err)
	}
	j3 := journal.New(journal.Options{RingSize: 4, MaxFileBytes: 10, FlushInterval: time.Hour})
	if err := j3.OpenJournalFile(path); err != nil {
		t.Fatalf("compact reopen: %v", err)
	}
	epoch3, seq3 := j3.State()
	if epoch3 != epoch1 || seq3 != 10 {
		t.Fatalf("compact reopen state = (%q, %d), want (%q, 10)", epoch3, seq3, epoch1)
	}
	if err := j3.Close(); err != nil {
		t.Fatalf("Close j3: %v", err)
	}
}

func TestLogRecoveryOnUncleanOrDamagedFile(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{
			name:    "unclean_without_closed_marker",
			content: `{"v":1,"epoch":"0123456789abcdef0123456789abcdef"}` + "\n" + `{"seq":1,"op":"add","path":"/a"}` + "\n",
		},
		{
			name:    "torn_trailing_line",
			content: `{"v":1,"epoch":"0123456789abcdef0123456789abcdef"}` + "\n" + `{"seq":1,"op":"add"`,
		},
		{
			name:    "bad_header",
			content: `{"v":99,"epoch":"short"}` + "\n" + `{"closed":true}` + "\n",
		},
		{
			name:    "sequence_gap",
			content: `{"v":1,"epoch":"0123456789abcdef0123456789abcdef"}` + "\n" + `{"seq":1,"op":"add","path":"/a"}` + "\n" + `{"seq":3,"op":"add","path":"/c"}` + "\n" + `{"closed":true}` + "\n",
		},
		{
			name:    "corrupt_json",
			content: `{"v":1,"epoch":"0123456789abcdef0123456789abcdef"}` + "\nnot-json\n",
		},
		{
			name:    "unknown_line",
			content: `{"v":1,"epoch":"0123456789abcdef0123456789abcdef"}` + "\n" + `{"seq":0,"op":"bogus"}` + "\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "changes.log")
			if err := os.WriteFile(path, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
			j := journal.New(journal.Options{RingSize: 8, FlushInterval: time.Hour})
			if err := j.OpenJournalFile(path); err != nil {
				t.Fatalf("OpenJournalFile: %v", err)
			}
			defer func() { _ = j.Close() }() // test cleanup

			epoch, seq := j.State()
			if epoch == "0123456789abcdef0123456789abcdef" || len(epoch) != 32 || seq != 0 {
				t.Fatalf("recovered state = (%q, %d), want fresh epoch and seq 0", epoch, seq)
			}
		})
	}
}
