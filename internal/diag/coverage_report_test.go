package diag

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/config"
)

func TestDiag_CenterReportJournalToggleAndExport(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	// JournalLine predicates
	if !(JournalLine{Level: LevelError}).IsError() || !(JournalLine{Level: LevelWarn}).IsWarn() || !(JournalLine{Level: LevelInfo}).IsInfo() {
		t.Fatal("JournalLine level predicates failed")
	}

	// MetricFloat across types
	rep := DoctorReport{
		Timestamp:     time.Now(),
		OverallStatus: "HEALTHY",
		VerboseDebug:  true,
		Checks: []DoctorCheckItem{
			{Name: "Storage", Status: "PASS", Details: "Writable"},
			{Name: "Disk", Status: "WARN", Details: "Low space", Error: "almost full"},
			{Name: "FFmpeg", Status: "FAIL", Details: "Missing", Error: "not in PATH"},
		},
		Metrics: map[string]any{
			"f64":               1.5,
			"int":               4,
			"i64":               int64(8),
			"str":               "nope",
			"video_transcoding": "CPU",
			"goroutines":        12,
			"heap_alloc_mb":     24.5,
			"sys_ram_mb":        64.0,
			"num_gc":            3,
			"disk_total_gb":     100.0,
			"disk_free_gb":      50.0,
			"inodes_total":      1000,
			"inodes_free":       900,
			"log_buffer_count":  5,
		},
		ActiveStreams: []ActiveStreamInfo{{ID: "s1", Path: "/a.mkv", Quality: "720p", ClientIP: "127.0.0.1", Duration: "5s"}},
		RecentErrors:  []LogEntry{{Timestamp: time.Now(), Level: LevelError, Category: "API", Message: "boom", Details: "trace"}},
	}
	if rep.MetricFloat("f64") != 1.5 || rep.MetricFloat("int") != 4 || rep.MetricFloat("i64") != 8 || rep.MetricFloat("str") != 0 {
		t.Fatal("MetricFloat mismatch")
	}

	// Populate GlobalLogBuffer with both HTTP and non-HTTP entries for GenerateDiagnosticReport
	GlobalLogBuffer.Clear()
	GlobalLogBuffer.Add(LogEntry{Level: LevelInfo, Category: "HTTP", Method: "GET", Path: "/api/ping", StatusCode: 200, LatencyMs: 2})
	GlobalLogBuffer.Add(LogEntry{Level: LevelWarn, Category: "SYS", Message: "warn msg"})
	GlobalLogBuffer.Add(LogEntry{Level: LevelError, Category: "SYS", Message: "err msg"})

	text := GenerateDiagnosticReport(rep, config.Config{HardwareAccel: "auto"})
	for _, want := range []string{"[PASS]", "[WARN]", "[FAIL]", "Error Detail:", "ActiveStreams", "Video Transcode:", "GET /api/ping -> 200"} {
		if want == "ActiveStreams" {
			want = "ACTIVE VIDEO STREAMS (1 active):"
		}
		if !strings.Contains(text, want) {
			t.Errorf("report missing %q", want)
		}
	}
	// Empty streams/errors/no video_transcoding metric branch
	emptyText := GenerateDiagnosticReport(DoctorReport{Timestamp: time.Now(), Metrics: map[string]any{}}, config.Config{})
	if !strings.Contains(emptyText, "No video streams currently active.") || !strings.Contains(emptyText, "No recent errors or warnings recorded.") {
		t.Fatal("empty report branches missing")
	}

	// Stub readJournal to test journal parsing + printable sanitization
	origRead := readJournal
	t.Cleanup(func() { readJournal = origRead })
	readJournal = func(context.Context, int) ([]byte, error) {
		return []byte("Nov 26 host cloudvault[42]: [ERROR] fail\t\x1b[31mred\nNov 26 host cloudvault[42]: [WARN] care\n\nplain line\n"), nil
	}

	// Prepare trash dir with 2 manifests
	trashDir := filepath.Join(home, "vault", ".trash")
	_ = os.MkdirAll(trashDir, 0755)
	_ = os.WriteFile(filepath.Join(trashDir, "a.meta.json"), []byte("{}"), 0644)
	_ = os.WriteFile(filepath.Join(trashDir, "b.meta.json"), []byte("{}"), 0644)
	_ = os.WriteFile(filepath.Join(trashDir, "other.txt"), []byte("x"), 0644)

	cfg := config.Config{ListenAddr: "127.0.0.1:1", StorageDir: filepath.Join(home, "vault"), TrashDir: trashDir}
	var center Center
	// Not wanted -> empty snapshot
	if snap := center.Read(context.Background(), cfg); snap.Ready {
		t.Fatal("expected empty snapshot when not wanted")
	}
	center.Want(true)
	snap := center.Read(context.Background(), cfg)
	if !snap.Ready || snap.Trashed != 2 || len(snap.Journal) != 3 || !snap.Journal[0].IsError() || snap.Errors == 0 || snap.Warns == 0 {
		t.Fatalf("Center.Read snapshot = %+v", snap)
	}
	center.Want(false)
	center.Want(false) // clamped at 0

	// ToggleDebug on then off + ExportReport
	SetVerboseDebug(false)
	t.Cleanup(func() { SetVerboseDebug(false) })
	if msg, err := center.ToggleDebug(context.Background()); err != nil || !strings.Contains(msg, "enabled") {
		t.Fatalf("ToggleDebug on = (%q, %v)", msg, err)
	}
	if msg, err := center.ToggleDebug(context.Background()); err != nil || !strings.Contains(msg, "disabled") {
		t.Fatalf("ToggleDebug off = (%q, %v)", msg, err)
	}
	if msg, err := center.ExportReport(context.Background()); err != nil || !strings.Contains(msg, "Diagnostic report saved to") {
		t.Fatalf("ExportReport = (%q, %v)", msg, err)
	}
}
