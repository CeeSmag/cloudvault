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

	// Normal operation buffer holds INFO/WARN/ERROR only; debug buffer holds DEBUG only.
	opsEntries := logger.Buffer().GetEntries(10, LevelDebug, "SYS")
	dbgEntries := logger.DebugBuffer().GetEntries(10, LevelDebug, "SYS")
	if len(opsEntries) != 4 || len(dbgEntries) != 1 || !dbgEntries[0].IsDebug() {
		t.Fatalf("ops=%d dbg=%d, want 4 and 1", len(opsEntries), len(dbgEntries))
	}
	// Merged stream preserves exact newest-first causal order across both buffers.
	merged := logger.GetEntries(10, LevelDebug, "SYS", StreamAll)
	if len(merged) != 5 || merged[1].Details != "boom" || merged[0].Details != "" || merged[4].Message != "dbg 1" {
		t.Fatalf("unexpected merged logger entries: %+v", merged)
	}

	tracker := NewStreamTracker(logger)
	stop := tracker.RegisterStream("s1", "/clip.mkv", "192.0.2.1", "720p")
	active := tracker.GetActiveStreams()
	if len(active) != 1 || active[0].ID != "s1" {
		t.Fatalf("active streams = %+v", active)
	}
	stop()
	if got := tracker.GetActiveStreams(); len(got) != 0 {
		t.Fatalf("streams after stop = %+v, want empty", got)
	}
}

func TestLoggerSeparatesOpsAndDebugStreams(t *testing.T) {
	t.Parallel()
	logger := NewLogger(NewRingBuffer(8))

	// 1. With verbose OFF: Debug and 2xx HTTP requests write 0 entries anywhere.
	logger.Warn("SYS", "important warning")
	logger.RecordHTTP(Entry{Category: "HTTP", Method: "GET", Path: "/api/bad", StatusCode: 500, RequestID: "r-500"})
	for range 500 {
		logger.Debug("TSNET", "chatty line %d", 1)
		logger.RecordHTTP(Entry{Category: "HTTP", Method: "GET", Path: "/assets/app.js", StatusCode: 200, RequestID: "r-200"})
	}
	if got := logger.DebugBuffer().Count(); got != 0 {
		t.Fatalf("debugBuf count with verbose=false = %d, want 0", got)
	}
	if got := logger.Buffer().Count(); got != 2 {
		t.Fatalf("opsBuf count = %d, want 2", got)
	}

	// 2. With verbose ON: flooding debugBuf MUST NOT evict opsBuf errors/warnings.
	logger.SetVerbose(true)
	for i := range defaultDebugCapacity + 100 {
		logger.Debug("TSNET", "trace %d", i)
	}
	logger.RecordHTTP(Entry{Category: "FS", Method: "GET", Path: "/api/fs/list", StatusCode: 200, LatencyMs: 4, RequestID: "r-ok"})
	logger.RecordHTTP(Entry{Category: "AUTH", Method: "POST", Path: "/api/login", StatusCode: 401, LatencyMs: 2, RequestID: "r-401"})

	if errs := logger.Buffer().GetErrors(10); len(errs) != 3 {
		t.Fatalf("opsBuf errors were evicted by debug flood: got %d, want 3", len(errs))
	}
	if opsOnly := logger.GetEntries(20, LevelDebug, "", StreamOps); len(opsOnly) != 3 {
		t.Fatalf("StreamOps count = %d, want 3", len(opsOnly))
	}
	if dbgOnly := logger.GetEntries(5, LevelDebug, "", StreamDebug); len(dbgOnly) != 5 || !dbgOnly[0].IsDebug() {
		t.Fatalf("StreamDebug = %+v", dbgOnly)
	}
	if infoOnly := logger.GetEntries(20, LevelInfo, "", StreamAll); len(infoOnly) != 3 {
		t.Fatalf("minLevel=INFO should skip debugBuf, got %d", len(infoOnly))
	}

	logger.Clear()
	if logger.Buffer().Count() != 0 || logger.DebugBuffer().Count() != 0 {
		t.Fatalf("Clear did not empty both buffers: ops=%d dbg=%d", logger.Buffer().Count(), logger.DebugBuffer().Count())
	}
}

func BenchmarkLoggerDebugOff(b *testing.B) {
	logger := NewLogger(NewRingBuffer(64))
	logger.SetVerbose(false)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		logger.Debug("FS", "hot path check")
	}
}
