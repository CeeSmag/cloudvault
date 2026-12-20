package diag

// The dashboard's Diagnostics & Logs window: the server's health report, its
// journal, the debug switch and the text report written to the home folder.
// Probing costs a request per refresh, so a Center only probes while the
// window is open (Want).

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
)

// JournalLine is one line of the service's journal.
type JournalLine struct {
	Level LogLevel // read from a [LEVEL] tag in the line; empty when it has none
	Text  string
}

// IsError reports whether the line is an error.
func (l JournalLine) IsError() bool { return l.Level == LevelError }

// IsWarn reports whether the line is a warning.
func (l JournalLine) IsWarn() bool { return l.Level == LevelWarn }

// IsInfo reports whether the line is informational.
func (l JournalLine) IsInfo() bool { return l.Level == LevelInfo }

// Snapshot is what the Diagnostics window shows.
type Snapshot struct {
	Ready   bool // a probe ran since the window opened
	Report  DoctorReport
	Trashed int           // items in the trash
	Journal []JournalLine // the service's last journal lines, oldest first; nil when unreadable
	// Own is this program's own log, newest first, shown when the journal
	// cannot be read.
	Own []LogEntry
	// Recent are the latest errors and warnings: the server's, or this
	// program's own when the server did not answer.
	Recent        []LogEntry
	Errors, Warns int // counts in Recent
	Debug         bool
}

// Center runs the Diagnostics window's probes. Its zero value is ready to use
// and it is safe for concurrent use.
type Center struct {
	API   *localapi.Client
	mu    sync.Mutex
	wants int // the screens that want the probes now
}

func (c *Center) client() *localapi.Client {
	if c != nil && c.API != nil {
		return c.API
	}
	return localapi.NewClient()
}

// Want(true) is called by each screen that needs the probes when it opens,
// and Want(false) when it closes; the probes run while any of them is open,
// whatever order they open and close in.
func (c *Center) Want(on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if on {
		c.wants++
	} else {
		c.wants = max(c.wants-1, 0)
	}
}

// wanted reports whether a screen wants the probes.
func (c *Center) wanted() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.wants > 0
}

// Read probes the server and the journal while the window is open; it returns
// an empty Snapshot otherwise.
func (c *Center) Read(ctx context.Context, cfg config.Config) Snapshot {
	if c == nil || !c.wanted() {
		return Snapshot{}
	}
	rep := reportWith(ctx, cfg, c.client())
	debugOn := cfg.Debug || IsVerboseDebug()
	if rep.OverallStatus != "UNKNOWN" {
		debugOn = rep.VerboseDebug
	}
	s := Snapshot{
		Ready:   true,
		Report:  rep,
		Trashed: countTrash(cfg),
		Journal: journal(ctx, 200),
		Own:     GetLogEntries(300, LevelDebug, "", "all"),
		Recent:  rep.RecentErrors,
		Debug:   debugOn,
	}
	if len(s.Recent) == 0 {
		s.Recent = GlobalLogBuffer.GetErrors(25)
	}
	for _, e := range s.Recent {
		switch {
		case e.IsError():
			s.Errors++
		case e.IsWarn():
			s.Warns++
		}
	}
	return s
}

// MetricFloat reads a numeric metric of the report, or 0.
func (r DoctorReport) MetricFloat(key string) float64 {
	switch v := r.Metrics[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	}
	return 0
}

// fetchReport asks the running server for its health report.
func fetchReport(ctx context.Context, cfg config.Config, client *localapi.Client) (DoctorReport, error) {
	var rep DoctorReport
	if err := client.GetDebugReport(ctx, cfg, &rep); err != nil {
		return DoctorReport{}, err
	}
	return rep, nil
}

// Report is the running server's health report, or, when it does not answer,
// the little this program can check itself.
func Report(ctx context.Context, cfg config.Config) DoctorReport {
	return reportWith(ctx, cfg, localapi.NewClient())
}

func reportWith(ctx context.Context, cfg config.Config, client *localapi.Client) DoctorReport {
	if rep, err := fetchReport(ctx, cfg, client); err == nil {
		return rep
	}
	hw := cfg.HardwareAccel
	if hw == "" {
		hw = "auto"
	}
	vt := BuildVideoTranscodingCheck(hw)
	return DoctorReport{
		Timestamp:     time.Now(),
		OverallStatus: "UNKNOWN",
		Checks:        []DoctorCheckItem{vt},
		Metrics:       map[string]any{"video_transcoding": vt.Details},
		RecentErrors:  GlobalLogBuffer.GetErrors(25),
	}
}

// countTrash counts the trash's manifest files (0 when unreadable).
func countTrash(cfg config.Config) int {
	dir := strings.TrimSpace(cfg.TrashDir)
	if dir != "" {
		dir = config.ResolveStorageDir(dir)
	} else {
		dir = filepath.Join(config.ResolveStorageDir(cfg.StorageDir), ".trash")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".meta.json") {
			n++
		}
	}
	return n
}

// readJournal runs journalctl for the service's last n lines (a variable so
// tests never read the real journal).
var readJournal = func(ctx context.Context, n int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "journalctl", "-u", "cloudvault", "-n", strconv.Itoa(n), "--no-pager", "-q").Output()
}

// journal returns the service's last n journal lines, with the
// "cloudvault[pid]: " prefix removed, or nil when the journal is unreadable.
func journal(ctx context.Context, n int) []JournalLine {
	out, err := readJournal(ctx, n)
	if err != nil || len(out) == 0 {
		return nil
	}
	var lines []JournalLine
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		if idx := strings.Index(line, "cloudvault["); idx != -1 {
			if end := strings.Index(line[idx:], ": "); end != -1 {
				line = line[idx+end+2:]
			}
		}
		l := JournalLine{Text: printable(line)}
		for _, lvl := range []LogLevel{LevelError, LevelWarn, LevelInfo, LevelDebug} {
			if strings.Contains(line, "["+string(lvl)+"]") {
				l.Level = lvl
				break
			}
		}
		lines = append(lines, l)
	}
	return lines
}

// printable makes a journal line safe to draw: a tab becomes a space and
// other control characters (which would move the cursor or restyle the
// screen) are dropped.
func printable(line string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, line)
}

// ToggleDebug turns detailed debug logging on or off, saves it, and pushes
// the live state to the running server without requiring a restart.
func (c *Center) ToggleDebug(ctx context.Context) (string, error) {
	cfg := *config.LoadConfig()
	current := cfg.Debug || IsVerboseDebug()
	if rep, err := fetchReport(ctx, cfg, c.client()); err == nil {
		current = rep.VerboseDebug
	}
	on := !current
	SetVerboseDebug(on)
	if err := config.Update(func(saved *config.Config) {
		saved.Debug = on
	}); err != nil {
		return "", fmt.Errorf("could not save the debug setting: %w", err)
	}
	cfg.Debug = on
	// Best effort: a server that is not running has no debug mode to update,
	// and reads the saved setting when it starts.
	_ = c.client().SetDebug(ctx, cfg, on)
	if on {
		return "Detailed debug logging enabled.", nil
	}
	return "Detailed debug logging disabled.", nil
}

// ExportReport writes the full diagnostic report to the home folder.
func (c *Center) ExportReport(ctx context.Context) (string, error) {
	cfg := *config.LoadConfig()
	text := GenerateDiagnosticReport(reportWith(ctx, cfg, c.client()), cfg)
	name := fmt.Sprintf("cloudvault-diagnostics-%s.txt", time.Now().Format("20060102-150405"))
	path := filepath.Join(config.GetUserHome(), name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return "", fmt.Errorf("writing the diagnostic report: %w", err)
	}
	return fmt.Sprintf("Diagnostic report saved to %s (%d bytes).", path, len(text)), nil
}

// GenerateDiagnosticReport writes a health report as plain text.
func GenerateDiagnosticReport(report DoctorReport, cfg config.Config) string {
	var b strings.Builder
	rule := strings.Repeat("=", 80) + "\n"
	thin := strings.Repeat("-", 80) + "\n"

	b.WriteString(rule)
	b.WriteString("                  CLOUDVAULT SYSTEM DIAGNOSTIC REPORT\n")
	b.WriteString(rule)
	fmt.Fprintf(&b, "Generated At:     %s\n", report.Timestamp.Format(time.RFC1123))
	fmt.Fprintf(&b, "Overall Status:   %s\n", report.OverallStatus)
	fmt.Fprintf(&b, "Verbose Debug:    %v\n", report.VerboseDebug)
	fmt.Fprintf(&b, "Go Version:       %s\n", runtime.Version())
	fmt.Fprintf(&b, "OS / Arch:        %s / %s (CPUs: %d)\n", runtime.GOOS, runtime.GOARCH, runtime.NumCPU())

	writeReportChecks(&b, thin, report.Checks)
	writeReportMetrics(&b, thin, report, cfg)
	writeReportStreams(&b, thin, report.ActiveStreams)
	writeReportErrors(&b, thin, report.RecentErrors)
	writeReportRecentLogs(&b, thin)

	b.WriteString(rule)
	b.WriteString("                             END OF REPORT\n")
	b.WriteString(rule)
	return b.String()
}

func writeReportChecks(b *strings.Builder, thin string, checks []DoctorCheckItem) {
	b.WriteString(thin)
	b.WriteString("AUTOMATED SYSTEM HEALTH CHECKS:\n")
	b.WriteString(thin)
	for _, c := range checks {
		mark := "[PASS]"
		switch c.Status {
		case "WARN":
			mark = "[WARN]"
		case "FAIL":
			mark = "[FAIL]"
		}
		fmt.Fprintf(b, "%-7s %-28s : %s\n", mark, c.Name, c.Details)
		if c.Error != "" {
			fmt.Fprintf(b, "        Error Detail: %s\n", c.Error)
		}
	}
}

func writeReportMetrics(b *strings.Builder, thin string, report DoctorReport, cfg config.Config) {
	b.WriteString("\n" + thin)
	b.WriteString("RUNTIME & HARDWARE METRICS:\n")
	b.WriteString(thin)
	if vt, ok := report.Metrics["video_transcoding"]; ok && vt != "" {
		fmt.Fprintf(b, "Video Transcode:  %v\n", vt)
	} else {
		fmt.Fprintf(b, "Video Transcode:  %s\n", config.NormalizeHardwareAccel(cfg.HardwareAccel))
	}
	if g, ok := report.Metrics["goroutines"]; ok && g != nil {
		fmt.Fprintf(b, "Goroutines:       %v\n", g)
	}
	if _, ok := report.Metrics["heap_alloc_mb"]; ok {
		fmt.Fprintf(b, "Heap Allocated:   %.2f MB\n", report.MetricFloat("heap_alloc_mb"))
	}
	if _, ok := report.Metrics["sys_ram_mb"]; ok {
		fmt.Fprintf(b, "System RAM Used:  %.2f MB\n", report.MetricFloat("sys_ram_mb"))
	}
	if gc, ok := report.Metrics["num_gc"]; ok && gc != nil {
		fmt.Fprintf(b, "Garbage Collects: %v cycles\n", gc)
	}
	if _, ok := report.Metrics["disk_total_gb"]; ok {
		fmt.Fprintf(b, "Disk Total Space: %.2f GB (Free: %.2f GB)\n", report.MetricFloat("disk_total_gb"), report.MetricFloat("disk_free_gb"))
	}
	if in, ok := report.Metrics["inodes_total"]; ok && in != nil {
		fmt.Fprintf(b, "Inodes Total:     %v (Free: %v)\n", in, report.Metrics["inodes_free"])
	}
	if n, ok := report.Metrics["log_buffer_count"]; ok && n != nil {
		fmt.Fprintf(b, "Log Buffer Items: %v\n", n)
	}
}

func writeReportStreams(b *strings.Builder, thin string, streams []ActiveStreamInfo) {
	b.WriteString("\n" + thin)
	fmt.Fprintf(b, "ACTIVE VIDEO STREAMS (%d active):\n", len(streams))
	b.WriteString(thin)
	if len(streams) == 0 {
		b.WriteString("No video streams currently active.\n")
	}
	for _, s := range streams {
		fmt.Fprintf(b, "- [%s] File: %s | Quality: %s | Client: %s | Uptime: %s\n", s.ID, s.Path, s.Quality, s.ClientIP, s.Duration)
	}
}

func writeReportErrors(b *strings.Builder, thin string, errs []LogEntry) {
	b.WriteString("\n" + thin)
	fmt.Fprintf(b, "RECENT ERRORS & WARNINGS (Last %d captured):\n", len(errs))
	b.WriteString(thin)
	if len(errs) == 0 {
		b.WriteString("No recent errors or warnings recorded. All systems operational!\n")
	}
	for _, e := range errs {
		fmt.Fprintf(b, "[%s] %s [%s] %s\n", e.Timestamp.Format("15:04:05"), e.Level, e.Category, e.Message)
		if e.Details != "" {
			fmt.Fprintf(b, "    Details: %s\n", e.Details)
		}
	}
}

func writeReportRecentLogs(b *strings.Builder, thin string) {
	b.WriteString("\n" + thin)
	b.WriteString("RECENT LOG STREAM (Last 50 entries):\n")
	b.WriteString(thin)
	recent := GlobalLogBuffer.GetEntries(50, LevelDebug, "")
	for i := len(recent) - 1; i >= 0; i-- {
		e := recent[i]
		if e.Method != "" {
			fmt.Fprintf(b, "[%s] %-5s [%s] %s %s -> %d (%dms)\n",
				e.Timestamp.Format("15:04:05.000"), e.Level, e.Category, e.Method, e.Path, e.StatusCode, e.LatencyMs)
		} else {
			fmt.Fprintf(b, "[%s] %-5s [%s] %s\n", e.Timestamp.Format("15:04:05.000"), e.Level, e.Category, e.Message)
		}
	}
}
