package logbuf

import (
	"errors"
	"testing"
)

func TestRingBufferWrapFilterAndClear(t *testing.T) {
	t.Parallel()
	rb := NewRingBuffer(3)
	if rb.Count() != 0 {
		t.Fatalf("initial count = %d, want 0", rb.Count())
	}
	rb.Add(Entry{Level: LevelDebug, Category: "NET", Message: "m1"})
	rb.Add(Entry{Level: LevelInfo, Category: "FS", Message: "m2"})
	rb.Add(Entry{Level: LevelWarn, Category: "AUTH", Message: "m3"})
	rb.Add(Entry{Level: LevelError, Category: "FS", Message: "m4"})

	if rb.Count() != 3 {
		t.Fatalf("wrapped count = %d, want 3", rb.Count())
	}
	all := rb.GetEntries(0, LevelDebug, "")
	if len(all) != 3 || all[0].Message != "m4" || all[2].Message != "m2" {
		t.Fatalf("entries newest-first = %+v", all)
	}
	if errs := rb.GetErrors(10); len(errs) != 2 {
		t.Fatalf("errors = %d, want 2", len(errs))
	}
	if fsOnly := rb.GetEntries(10, LevelDebug, "fs"); len(fsOnly) != 2 {
		t.Fatalf("FS entries = %d, want 2", len(fsOnly))
	}
	if !all[0].IsError() || !all[1].IsWarn() || !all[2].IsInfo() {
		t.Fatal("level helper predicates disagreed with entry levels")
	}

	rb.Clear()
	if rb.Count() != 0 {
		t.Fatalf("count after clear = %d, want 0", rb.Count())
	}
}

func TestLoggerAndStreamTracker(t *testing.T) {
	t.Parallel()
	logger := NewLogger(NewRingBuffer(16))
	if logger.IsVerbose() {
		t.Fatal("expected verbose=false by default")
	}
	logger.SetVerbose(true)
	if !logger.IsVerbose() {
		t.Fatal("expected verbose=true after SetVerbose")
	}

	logger.Debug("SYS", "dbg %d", 1)
	logger.Info("SYS", "inf %d", 2)
	logger.Warn("SYS", "wrn %d", 3)
	logger.Error("SYS", errors.New("boom"), "err %d", 4)
	logger.Error("SYS", nil, "err-no-cause")

	entries := logger.Buffer().GetEntries(10, LevelDebug, "SYS")
	if len(entries) != 5 || entries[1].Details != "boom" || entries[0].Details != "" {
		t.Fatalf("unexpected logger entries: %+v", entries)
	}

	tracker := NewStreamTracker(logger)
	stop := tracker.RegisterStream("s1", "/clip.mkv", "192.0.2.1", "720p")
	active := tracker.GetActiveStreams()
	if len(active) != 1 || active[0].ID != "s1" || active[0].Path != "/clip.mkv" {
		t.Fatalf("active streams = %+v", active)
	}
	stop()
	if got := tracker.GetActiveStreams(); len(got) != 0 {
		t.Fatalf("streams after stop = %+v, want empty", got)
	}
}
