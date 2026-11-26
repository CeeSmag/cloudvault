package journal

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("read boom") }

func TestJournal_ErrorAndFlushEdges(t *testing.T) {
	if _, err := parseJournal(errReader{}, 4); err == nil {
		t.Fatal("expected parseJournal read error")
	}

	// More than 2*ring events triggers rolling slice trim in parseJournal.
	var sb strings.Builder
	sb.WriteString(`{"v":1,"epoch":"0123456789abcdef0123456789abcdef"}` + "\n")
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&sb, `{"seq":%d,"op":"add","path":"/%d"}`+"\n", i, i)
	}
	sb.WriteString(`{"closed":true}` + "\n")
	loaded, err := parseJournal(strings.NewReader(sb.String()), 3)
	if err != nil || !loaded.clean || len(loaded.events) != 3 || loaded.events[0].Seq != 8 {
		t.Fatalf("parseJournal trim = (%+v, %v)", loaded, err)
	}

	// OpenJournalFile error paths
	tmp := t.TempDir()
	blocker := filepath.Join(tmp, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	j := New(Options{RingSize: 3, MaxFileBytes: 128, FlushInterval: 5 * time.Millisecond})
	if err := j.OpenJournalFile(filepath.Join(blocker, "changes.log")); err == nil {
		t.Fatal("expected MkdirAll error")
	}
	dirAsFile := filepath.Join(tmp, "dir-as-file")
	if err := os.MkdirAll(dirAsFile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := j.OpenJournalFile(dirAsFile); err == nil {
		t.Fatal("expected error opening directory as journal file")
	}

	// syncDir error on missing directory
	if err := syncDir(filepath.Join(tmp, "does-not-exist")); err == nil {
		t.Fatal("expected syncDir error")
	}

	// Flush ticker + compaction + broken-fd error handling
	logPath := filepath.Join(tmp, "ok", "changes.log")
	if err := j.OpenJournalFile(logPath); err != nil {
		t.Fatalf("OpenJournalFile: %v", err)
	}
	// Normal append + flush (non-compact)
	j.Append(Event{Op: OpAdd, Path: "/a"})
	j.flush(j.file)
	// Trigger compaction branch in flush
	for i := range 6 {
		j.Append(Event{Op: OpAdd, Path: fmt.Sprintf("/long-file-name-%02d.txt", i)})
	}
	j.flush(j.file)
	// Force write error by closing underlying fd before next flush.
	_ = j.file.f.Close()
	j.Append(Event{Op: OpAdd, Path: "/after-close"})
	j.flush(j.file)
	if !j.file.broken {
		t.Fatal("expected jf.broken after flushing to closed fd")
	}
	_ = j.Close()
}
