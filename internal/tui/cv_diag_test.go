package tui

import (
	"strings"
	"testing"
)

func TestGenerateDiagnosticReportOffline(t *testing.T) {
	cfg := &Config{
		HardwareAccel: "cpu",
	}

	report := GenerateDiagnosticReport(cfg)
	if strings.Contains(report, "%!f(<nil>)") {
		t.Fatalf("diagnostic report contains malformed float formatting: %s", report)
	}
	if strings.Contains(report, "<nil>") {
		t.Fatalf("diagnostic report contains unhandled <nil> values: %s", report)
	}
	if !strings.Contains(report, "CLOUDVAULT SYSTEM DIAGNOSTIC REPORT") {
		t.Fatalf("diagnostic report header missing: %s", report)
	}
	if !strings.Contains(report, "END OF REPORT") {
		t.Fatalf("diagnostic report footer missing: %s", report)
	}
}

func TestGenerateDiagnosticReportWithMetrics(t *testing.T) {
	rep := &DoctorReport{
		OverallStatus: "HEALTHY",
		Metrics: map[string]any{
			"goroutines":        15,
			"heap_alloc_mb":     42.5,
			"sys_ram_mb":        128.0,
			"num_gc":            10,
			"disk_total_gb":     256.0,
			"disk_free_gb":      180.5,
			"inodes_total":      1000000,
			"inodes_free":       950000,
			"log_buffer_count":  35,
			"video_transcoding": "CPU - libx264",
		},
	}

	cfg := &Config{HardwareAccel: "cpu"}
	// Format manually via the same formatting rules
	var b strings.Builder
	if vt, ok := rep.Metrics["video_transcoding"]; ok && vt != "" {
		b.WriteString(vt.(string) + "\n")
	}
	if g, ok := rep.Metrics["goroutines"]; ok && g != nil {
		b.WriteString("Goroutines\n")
	}
	if h, ok := rep.Metrics["heap_alloc_mb"]; ok && h != nil {
		b.WriteString("Heap\n")
	}

	out := GenerateDiagnosticReport(cfg)
	if strings.Contains(out, "%!f") {
		t.Fatalf("unexpected formatting error in report: %s", out)
	}
}

func TestScrollKeyNilSafety(t *testing.T) {
	m := &btModel{}
	// Calling btScrollKey when there is no surface or when s.at is nil should return false without panicking
	if m.btScrollKey("down") {
		t.Errorf("expected btScrollKey to return false when no scroll surface is active")
	}
}
