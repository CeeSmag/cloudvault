package tui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"time"
)

// FetchDaemonDiagnostics queries the running background CloudVault server daemon via HTTP.
func FetchDaemonDiagnostics(cfg *Config) (*DoctorReport, error) {
	data, status, err := callService(cfg, http.MethodGet, "/api/system/debug", nil, 350*time.Millisecond)
	if err != nil {
		return nil, fmt.Errorf("fetching the server diagnostics: %w", err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("server returned HTTP %d", status)
	}
	var rep DoctorReport
	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, fmt.Errorf("reading the server diagnostics: %w", err)
	}
	return &rep, nil
}

// GetDiagnosticsReport returns diagnostics from the active server daemon.
func GetDiagnosticsReport(cfg *Config) *DoctorReport {
	if rep, err := FetchDaemonDiagnostics(cfg); err == nil && rep != nil {
		return rep
	}
	hwMode := "auto"
	if cfg != nil && cfg.HardwareAccel != "" {
		hwMode = cfg.HardwareAccel
	}
	vtCheck := buildVideoTranscodingCheck(hwMode)
	return &DoctorReport{
		Timestamp:     time.Now(),
		OverallStatus: "UNKNOWN",
		Checks:        []DoctorCheckItem{vtCheck},
		Metrics: map[string]any{
			"video_transcoding": vtCheck.Details,
		},
		RecentErrors: GlobalLogBuffer.GetErrors(25),
	}
}

// GenerateDiagnosticReport generates an extensive text report of CloudVault system health.
func GenerateDiagnosticReport(cfg *Config) string {
	report := GetDiagnosticsReport(cfg)
	var b strings.Builder

	b.WriteString("================================================================================\n")
	b.WriteString("                  CLOUDVAULT SYSTEM DIAGNOSTIC REPORT                          \n")
	b.WriteString("================================================================================\n")
	b.WriteString(fmt.Sprintf("Generated At:     %s\n", report.Timestamp.Format(time.RFC1123)))
	b.WriteString(fmt.Sprintf("Overall Status:   %s\n", report.OverallStatus))
	b.WriteString(fmt.Sprintf("Verbose Debug:    %v\n", report.VerboseDebug))
	b.WriteString(fmt.Sprintf("Go Version:       %s\n", runtime.Version()))
	b.WriteString(fmt.Sprintf("OS / Arch:        %s / %s (CPUs: %d)\n", runtime.GOOS, runtime.GOARCH, runtime.NumCPU()))
	b.WriteString("--------------------------------------------------------------------------------\n")
	b.WriteString("AUTOMATED SYSTEM HEALTH CHECKS:\n")
	b.WriteString("--------------------------------------------------------------------------------\n")
	for _, c := range report.Checks {
		mark := "[PASS]"
		if c.Status == "WARN" {
			mark = "[WARN]"
		} else if c.Status == "FAIL" {
			mark = "[FAIL]"
		}
		b.WriteString(fmt.Sprintf("%-7s %-28s : %s\n", mark, c.Name, c.Details))
		if c.Error != "" {
			b.WriteString(fmt.Sprintf("        Error Detail: %s\n", c.Error))
		}
	}

	b.WriteString("\n--------------------------------------------------------------------------------\n")
	b.WriteString("RUNTIME & HARDWARE METRICS:\n")
	b.WriteString("--------------------------------------------------------------------------------\n")
	if vt, ok := report.Metrics["video_transcoding"]; ok && vt != "" {
		b.WriteString(fmt.Sprintf("Video Transcode:  %v\n", vt))
	} else if cfg != nil {
		b.WriteString(fmt.Sprintf("Video Transcode:  %s\n", describeHardwareAccelFull(cfg.HardwareAccel)))
	}
	if g, ok := report.Metrics["goroutines"]; ok && g != nil {
		b.WriteString(fmt.Sprintf("Goroutines:       %v\n", g))
	}
	if h, ok := report.Metrics["heap_alloc_mb"]; ok && h != nil {
		b.WriteString(fmt.Sprintf("Heap Allocated:   %.2f MB\n", h))
	}
	if m, ok := report.Metrics["sys_ram_mb"]; ok && m != nil {
		b.WriteString(fmt.Sprintf("System RAM Used:  %.2f MB\n", m))
	}
	if gc, ok := report.Metrics["num_gc"]; ok && gc != nil {
		b.WriteString(fmt.Sprintf("Garbage Collects: %v cycles\n", gc))
	}
	if tot, ok := report.Metrics["disk_total_gb"]; ok && tot != nil {
		b.WriteString(fmt.Sprintf("Disk Total Space: %.2f GB (Free: %.2f GB)\n", tot, report.Metrics["disk_free_gb"]))
	}
	if in, ok := report.Metrics["inodes_total"]; ok && in != nil {
		b.WriteString(fmt.Sprintf("Inodes Total:     %v (Free: %v)\n", in, report.Metrics["inodes_free"]))
	}
	if logCount, ok := report.Metrics["log_buffer_count"]; ok && logCount != nil {
		b.WriteString(fmt.Sprintf("Log Buffer Items: %v\n", logCount))
	}

	b.WriteString("\n--------------------------------------------------------------------------------\n")
	b.WriteString(fmt.Sprintf("ACTIVE VIDEO STREAMS (%d active):\n", len(report.ActiveStreams)))
	b.WriteString("--------------------------------------------------------------------------------\n")
	if len(report.ActiveStreams) == 0 {
		b.WriteString("No video streams currently active.\n")
	} else {
		for _, s := range report.ActiveStreams {
			b.WriteString(fmt.Sprintf("• [%s] File: %s | Quality: %s | Client: %s | Uptime: %s\n", s.ID, s.Path, s.Quality, s.ClientIP, s.Duration))
		}
	}

	b.WriteString("\n--------------------------------------------------------------------------------\n")
	b.WriteString(fmt.Sprintf("RECENT ERRORS & WARNINGS (Last %d captured):\n", len(report.RecentErrors)))
	b.WriteString("--------------------------------------------------------------------------------\n")
	if len(report.RecentErrors) == 0 {
		b.WriteString("No recent errors or warnings recorded. All systems operational!\n")
	} else {
		for _, e := range report.RecentErrors {
			b.WriteString(fmt.Sprintf("[%s] %s [%s] %s\n", e.Timestamp.Format("15:04:05"), e.Level, e.Category, e.Message))
			if e.Details != "" {
				b.WriteString(fmt.Sprintf("    Details: %s\n", e.Details))
			}
		}
	}

	b.WriteString("\n--------------------------------------------------------------------------------\n")
	b.WriteString("RECENT LOG STREAM (Last 50 entries):\n")
	b.WriteString("--------------------------------------------------------------------------------\n")
	recentLogs := GlobalLogBuffer.GetEntries(50, LevelDebug, "")
	for i := len(recentLogs) - 1; i >= 0; i-- {
		e := recentLogs[i]
		if e.Method != "" {
			b.WriteString(fmt.Sprintf("[%s] %-5s [%s] %s %s -> %d (%dms)\n",
				e.Timestamp.Format("15:04:05.000"), e.Level, e.Category, e.Method, e.Path, e.StatusCode, e.LatencyMs))
		} else {
			b.WriteString(fmt.Sprintf("[%s] %-5s [%s] %s\n",
				e.Timestamp.Format("15:04:05.000"), e.Level, e.Category, e.Message))
		}
	}
	b.WriteString("================================================================================\n")
	b.WriteString("                             END OF REPORT                                      \n")
	b.WriteString("================================================================================\n")

	return b.String()
}
