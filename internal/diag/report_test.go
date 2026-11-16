package diag

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/config"
)

func offlineConfig() config.Config {
	cfg := *config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:1" // nothing answers there
	cfg.HardwareAccel = "cpu"
	cfg.StorageDir = "/nonexistent-cloudvault-test"
	return cfg
}

func TestGenerateDiagnosticReportOffline(t *testing.T) {
	cfg := offlineConfig()
	report := GenerateDiagnosticReport(Report(context.Background(), cfg), cfg)
	for _, bad := range []string{"%!f(<nil>)", "<nil>", "%!"} {
		if strings.Contains(report, bad) {
			t.Fatalf("report contains %q:\n%s", bad, report)
		}
	}
	for _, want := range []string{"CLOUDVAULT SYSTEM DIAGNOSTIC REPORT", "Overall Status:   UNKNOWN", "END OF REPORT"} {
		if !strings.Contains(report, want) {
			t.Fatalf("report lacks %q:\n%s", want, report)
		}
	}
}

func TestGenerateDiagnosticReportWithMetrics(t *testing.T) {
	rep := DoctorReport{
		Timestamp:     time.Now(),
		OverallStatus: "HEALTHY",
		Metrics: map[string]any{
			"goroutines": 15, "heap_alloc_mb": 42.5, "sys_ram_mb": 128.0, "num_gc": 10,
			"disk_total_gb": 256.0, "disk_free_gb": 180.5, "inodes_total": 1000000, "inodes_free": 950000,
			"log_buffer_count": 35, "video_transcoding": "CPU - libx264",
		},
	}
	out := GenerateDiagnosticReport(rep, offlineConfig())
	for _, want := range []string{"Heap Allocated:   42.50 MB", "Disk Total Space: 256.00 GB (Free: 180.50 GB)", "Video Transcode:  CPU - libx264"} {
		if !strings.Contains(out, want) {
			t.Fatalf("report lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "%!") {
		t.Fatalf("formatting error in report:\n%s", out)
	}
}

func TestCenterOnlyProbesWhenWanted(t *testing.T) {
	var c Center
	if s := c.Read(context.Background(), offlineConfig()); s.Ready {
		t.Fatal("a closed window must not be probed")
	}
	prev := readJournal
	readJournal = func(context.Context, int) ([]byte, error) {
		return []byte("Nov 17 host cloudvault[42]: [ERROR] boom\nNov 17 host cloudvault[42]: [INFO] started\tok\x1b[2J\n"), nil
	}
	t.Cleanup(func() { readJournal = prev })
	c.Want(true)
	s := c.Read(context.Background(), offlineConfig())
	if !s.Ready || s.Report.OverallStatus != "UNKNOWN" {
		t.Fatalf("snapshot: %+v", s)
	}
	if len(s.Journal) != 2 || !s.Journal[0].IsError() || s.Journal[0].Text != "[ERROR] boom" || !s.Journal[1].IsInfo() || s.Journal[1].Text != "[INFO] started ok[2J" {
		t.Fatalf("journal: %+v", s.Journal)
	}
}

func TestCenterCountsTheScreensThatWantIt(t *testing.T) {
	var c Center
	c.Want(true)  // the window
	c.Want(true)  // a view opened over it
	c.Want(false) // the window, covered
	if !c.wanted() {
		t.Fatal("the view still wants the probes")
	}
	c.Want(false)
	c.Want(false) // an extra close never goes below zero
	if c.wanted() {
		t.Fatal("nothing wants the probes")
	}
	c.Want(true)
	if !c.wanted() {
		t.Fatal("a screen opened again wants them")
	}
}

func TestJournalUnreadable(t *testing.T) {
	prev := readJournal
	readJournal = func(context.Context, int) ([]byte, error) { return nil, errors.New("no journal") }
	t.Cleanup(func() { readJournal = prev })
	if got := journal(context.Background(), 10); got != nil {
		t.Fatalf("journal = %v, want nil", got)
	}
}

func TestLogLevels(t *testing.T) {
	t.Parallel()
	if !(LogEntry{Level: LevelError}).IsError() || (LogEntry{Level: LevelInfo}).IsWarn() || !(LogEntry{Level: LevelWarn}).IsWarn() {
		t.Fatal("LogEntry level methods disagree with Level")
	}
}

func TestMetricFloat(t *testing.T) {
	t.Parallel()
	r := DoctorReport{Metrics: map[string]any{"a": 1.5, "b": 2, "c": int64(3), "d": "x"}}
	for key, want := range map[string]float64{"a": 1.5, "b": 2, "c": 3, "d": 0, "missing": 0} {
		if got := r.MetricFloat(key); got != want {
			t.Errorf("MetricFloat(%q) = %v, want %v", key, got, want)
		}
	}
}
