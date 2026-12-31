package diag_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
)

func TestRingBuffer_AddAndWrap(t *testing.T) {
	rb := diag.NewRingBuffer(5)
	if rb.Count() != 0 {
		t.Fatalf("Expected 0 count initially, got %d", rb.Count())
	}

	for i := 1; i <= 7; i++ {
		rb.Add(diag.LogEntry{
			Level:    diag.LevelInfo,
			Category: "TEST",
			Message:  "msg",
		})
	}

	if rb.Count() != 5 {
		t.Fatalf("Expected count to be capped at 5, got %d", rb.Count())
	}

	entries := rb.Entries(10, diag.LevelDebug, "")
	if len(entries) != 5 {
		t.Fatalf("Expected 5 entries, got %d", len(entries))
	}
}

func TestRingBuffer_FilterAndErrors(t *testing.T) {
	rb := diag.NewRingBuffer(10)
	rb.Add(diag.LogEntry{Level: diag.LevelDebug, Category: "NET", Message: "debug net"})
	rb.Add(diag.LogEntry{Level: diag.LevelInfo, Category: "FS", Message: "info fs"})
	rb.Add(diag.LogEntry{Level: diag.LevelWarn, Category: "AUTH", Message: "warn auth"})
	rb.Add(diag.LogEntry{Level: diag.LevelError, Category: "FS", Message: "error fs"})

	// Errors (WARN + ERROR)
	errs := rb.Issues(10)
	if len(errs) != 2 {
		t.Fatalf("Expected 2 error entries, got %d", len(errs))
	}

	// Filter by Category
	fsEntries := rb.Entries(10, diag.LevelDebug, "FS")
	if len(fsEntries) != 2 {
		t.Fatalf("Expected 2 FS entries, got %d", len(fsEntries))
	}

	// Filter by Level
	warnEntries := rb.Entries(10, diag.LevelWarn, "")
	if len(warnEntries) != 2 {
		t.Fatalf("Expected 2 entries >= WARN, got %d", len(warnEntries))
	}
}

func TestStreamTracker(t *testing.T) {
	// Let's test GlobalStreamTracker directly
	cleanup := diag.GlobalStreamTracker.RegisterStream("s1", "/video.mp4", "192.0.2.1", "720p")
	streams := diag.GlobalStreamTracker.ActiveStreams()
	if len(streams) != 1 || streams[0].Path != "/video.mp4" {
		t.Fatalf("Expected 1 active stream, got %+v", streams)
	}

	cleanup()
	streamsAfter := diag.GlobalStreamTracker.ActiveStreams()
	if len(streamsAfter) != 0 {
		t.Fatalf("Expected 0 active streams after cleanup, got %d", len(streamsAfter))
	}
}

func TestDoctorReport(t *testing.T) {
	tmp := t.TempDir()
	store, err := storage.New(storage.Options{
		RootDir:       filepath.Join(tmp, "vault"),
		TrashDir:      filepath.Join(tmp, "vault", ".trash"),
		DiskReserveMB: 1,
	})
	if err != nil {
		t.Fatalf("storage.New failed: %v", err)
	}

	cfg := &config.Config{
		StorageDir: store.RootDir(),
		TrashDir:   store.TrashDir(),
		ListenAddr: "127.0.0.1:0",
	}

	report := diag.RunCloudVaultDoctor(cfg, store)
	if report.OverallStatus == "" {
		t.Fatalf("Expected non-empty overall status")
	}
	if len(report.Checks) == 0 {
		t.Fatalf("Expected checks to be populated")
	}

	// An ffmpeg that is installed, and cannot convert.
	bin := t.TempDir()
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if err := os.WriteFile(filepath.Join(bin, tool), []byte("#!/bin/sh\n[ \"$2\" = -encoders ] || exit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	cfg.HardwareAccel = "cpu"
	report = diag.RunCloudVaultDoctor(cfg, store)
	last := report.Checks[len(report.Checks)-1]
	if report.OverallStatus != "DEGRADED" || last.Status != "WARN" || !strings.Contains(last.Details, "no H.264 encoder") || !strings.Contains(last.Error, "libx264") {
		t.Fatalf("without an encoder: %s, %+v", report.OverallStatus, last)
	}
}

func TestLoggingHelpers(t *testing.T) {
	diag.GlobalLogBuffer.Clear()
	diag.LogInfo("TEST", "hello info %d", 1)
	diag.LogWarn("TEST", "hello warn")
	diag.LogError("TEST", errors.New("underlying"), "hello error")

	entries := diag.GlobalLogBuffer.Entries(10, diag.LevelDebug, "")
	if len(entries) != 3 {
		t.Fatalf("Expected 3 entries in global buffer, got %d", len(entries))
	}
	if entries[0].Details != "underlying" {
		t.Fatalf("Expected error cause 'underlying', got %q", entries[0].Details)
	}
}
