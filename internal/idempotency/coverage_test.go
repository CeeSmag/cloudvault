package idempotency

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("io boom") }

func TestIdempotency_PersistenceErrorsAndCompaction(t *testing.T) {
	// Memory-only Close is a no-op.
	mem := NewStore(Options{})
	if err := mem.Close(); err != nil {
		t.Fatalf("memory Close: %v", err)
	}

	// parseFile error paths
	if _, _, err := parseFile(errReader{}); err == nil {
		t.Fatal("expected read error from parseFile")
	}
	if _, _, err := parseFile(strings.NewReader("{\"v\":1}\n{\"k\":\"\",\"f\":\"x\",\"s\":200}\n")); err == nil {
		t.Fatal("expected unknown line error for empty key")
	}
	if _, _, err := parseFile(strings.NewReader("{\"v\":1}\n{\"k\":\"a\",\"f\":\"x\",\"s\":50}\n")); err == nil {
		t.Fatal("expected unknown line error for status < 100")
	}

	// Open errors: directory creation blocked, lock blocked, directory-as-file read error
	tmp := t.TempDir()
	blocker := filepath.Join(tmp, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	st := NewStore(Options{})
	if err := st.Open(filepath.Join(blocker, "idem.log")); err == nil {
		t.Fatal("expected MkdirAll error")
	}

	// Path is a directory so os.Open + parseFile / writeFile fails.
	dirAsFile := filepath.Join(tmp, "dir-as-file")
	if err := os.MkdirAll(dirAsFile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := st.Open(dirAsFile); err == nil {
		t.Fatal("expected error opening directory as idempotency file")
	}

	// SyncDir error injected via WithSyncDir fails Open cleanly.
	failSync := NewStore(Options{
		SyncDir: func(string) error { return errors.New("sync failed") },
	})
	if err := failSync.Open(filepath.Join(tmp, "syncfail.log")); err == nil {
		t.Fatal("expected SyncDir error on Open")
	}

	// Test snapshot skipping expired entries, flushLocked compaction, and broken write handling.
	now := time.Now()
	clock := now
	var warns []string
	s := NewStore(Options{
		TTL:        time.Minute,
		MaxEntries: 10,
		MaxBytes:   1 << 20,
		Now:        func() time.Time { return clock },
		LogWarn:    func(f string, a ...any) { warns = append(warns, f) },
		LogDebug:   func(string, ...any) {},
		LogInfo:    func(string, ...any) {},
	})
	logPath := filepath.Join(tmp, "compact.log")
	if err := s.Open(logPath); err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Store entry 1, expire it, store entry 2, force compaction via huge simulated size.
	e1, _ := s.Begin("k1", "fp1")
	s.Finish("k1", e1, &Response{Status: http.StatusOK, Body: []byte("one")})
	clock = now.Add(2 * time.Minute)
	e2, _ := s.Begin("k2", "fp2")
	s.Finish("k2", e2, &Response{Status: http.StatusOK, Body: []byte("two")})

	// Force compaction branch in flushLocked and verify expired k1 is dropped.
	s.file.fmu.Lock()
	s.file.size = maxFileBytes + 1
	s.file.flushLocked()
	s.file.fmu.Unlock()
	if snap := s.snapshot(); len(snap) != 1 || snap[0].Key != "k2" {
		t.Fatalf("snapshot after expiry = %+v", snap)
	}

	// queue(nil) is ignored cleanly.
	s.file.queue(nil)

	// Closing the underlying fd makes the next write trigger jf.fail().
	s.file.fmu.Lock()
	_ = s.file.f.Close()
	s.file.fmu.Unlock()
	e3, _ := s.Begin("k3", "fp3")
	s.Finish("k3", e3, &Response{Status: http.StatusOK, Body: []byte("three")})
	s.file.flush()
	if !s.file.isBroken() || len(warns) == 0 {
		t.Fatalf("expected broken fileLog with warning, broken=%v warns=%d", s.file.isBroken(), len(warns))
	}
	// Close returns error from already-closed fd; second Close is a no-op.
	_ = s.Close()
	if err := s.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}
