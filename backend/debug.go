package main

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// LogLevel defines the severity level of a log event.
type LogLevel string

const (
	LevelDebug LogLevel = "DEBUG"
	LevelInfo  LogLevel = "INFO"
	LevelWarn  LogLevel = "WARN"
	LevelError LogLevel = "ERROR"
)

// LogEntry represents a structured log event in CloudVault.
type LogEntry struct {
	ID         int64     `json:"id"`
	Timestamp  time.Time `json:"timestamp"`
	Level      LogLevel  `json:"level"`
	Category   string    `json:"category"`
	Message    string    `json:"message"`
	Details    string    `json:"details,omitempty"`
	StatusCode int       `json:"status_code,omitempty"`
	LatencyMs  int64     `json:"latency_ms,omitempty"`
	ClientIP   string    `json:"client_ip,omitempty"`
	Method     string    `json:"method,omitempty"`
	Path       string    `json:"path,omitempty"`
}

var logCounter int64

// RingBuffer stores a thread-safe circular list of recent log events in memory.
type RingBuffer struct {
	mu       sync.RWMutex
	entries  []LogEntry
	capacity int
	head     int
	count    int
}

// NewRingBuffer creates a new circular log buffer with the given capacity.
func NewRingBuffer(capacity int) *RingBuffer {
	if capacity <= 0 {
		capacity = 1000
	}
	return &RingBuffer{
		entries:  make([]LogEntry, capacity),
		capacity: capacity,
	}
}

// Add appends a new log entry to the circular buffer.
func (rb *RingBuffer) Add(entry LogEntry) {
	rb.mu.Lock()
	defer rb.mu.Unlock()

	entry.ID = atomic.AddInt64(&logCounter, 1)
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now()
	}

	rb.entries[rb.head] = entry
	rb.head = (rb.head + 1) % rb.capacity
	if rb.count < rb.capacity {
		rb.count++
	}
}

// GetEntries returns the most recent entries up to limit, optionally filtered by level and category.
func (rb *RingBuffer) GetEntries(limit int, minLevel LogLevel, category string) []LogEntry {
	rb.mu.RLock()
	defer rb.mu.RUnlock()

	if limit <= 0 || limit > rb.count {
		limit = rb.count
	}

	category = strings.ToUpper(strings.TrimSpace(category))
	minWeight := levelWeight(minLevel)

	results := make([]LogEntry, 0, limit)
	// Iterate backwards from newest to oldest
	for i := 0; i < rb.count && len(results) < limit; i++ {
		idx := (rb.head - 1 - i + rb.capacity) % rb.capacity
		entry := rb.entries[idx]

		if levelWeight(entry.Level) < minWeight {
			continue
		}
		if category != "" && strings.ToUpper(entry.Category) != category {
			continue
		}

		results = append(results, entry)
	}

	return results
}

// GetErrors returns recent warnings and errors.
func (rb *RingBuffer) GetErrors(limit int) []LogEntry {
	return rb.GetEntries(limit, LevelWarn, "")
}

// Clear flushes the circular buffer.
func (rb *RingBuffer) Clear() {
	rb.mu.Lock()
	defer rb.mu.Unlock()
	rb.head = 0
	rb.count = 0
}

// Count returns the number of active entries in the buffer.
func (rb *RingBuffer) Count() int {
	rb.mu.RLock()
	defer rb.mu.RUnlock()
	return rb.count
}

func levelWeight(lvl LogLevel) int {
	switch lvl {
	case LevelDebug:
		return 1
	case LevelInfo:
		return 2
	case LevelWarn:
		return 3
	case LevelError:
		return 4
	default:
		return 0
	}
}

// GlobalLogBuffer is the central in-memory circular buffer for CloudVault diagnostics.
var GlobalLogBuffer = NewRingBuffer(1000)

var (
	verboseDebugMu sync.RWMutex
	verboseDebug   bool
)

// SetVerboseDebug dynamically enables or disables verbose debug logging.
func SetVerboseDebug(enabled bool) {
	verboseDebugMu.Lock()
	verboseDebug = enabled
	verboseDebugMu.Unlock()
}

// IsVerboseDebug checks if verbose debug logging is currently enabled.
func IsVerboseDebug() bool {
	verboseDebugMu.RLock()
	defer verboseDebugMu.RUnlock()
	return verboseDebug
}

// LogDebug records a DEBUG level message.
func LogDebug(category string, format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	entry := LogEntry{
		Level:    LevelDebug,
		Category: category,
		Message:  msg,
	}
	GlobalLogBuffer.Add(entry)
	if IsVerboseDebug() {
		log.Printf("[DEBUG][%s] %s", category, msg)
	}
}

// LogInfo records an INFO level message.
func LogInfo(category string, format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	entry := LogEntry{
		Level:    LevelInfo,
		Category: category,
		Message:  msg,
	}
	GlobalLogBuffer.Add(entry)
	if IsVerboseDebug() {
		log.Printf("[INFO][%s] %s", category, msg)
	}
}

// LogWarn records a WARN level message.
func LogWarn(category string, format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	entry := LogEntry{
		Level:    LevelWarn,
		Category: category,
		Message:  msg,
	}
	GlobalLogBuffer.Add(entry)
	log.Printf("[WARN][%s] %s", category, msg)
}

// LogError records an ERROR level message with underlying error details.
func LogError(category string, err error, format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	details := ""
	if err != nil {
		details = err.Error()
	}
	entry := LogEntry{
		Level:    LevelError,
		Category: category,
		Message:  msg,
		Details:  details,
	}
	GlobalLogBuffer.Add(entry)
	if details != "" {
		log.Printf("[ERROR][%s] %s (Cause: %s)", category, msg, details)
	} else {
		log.Printf("[ERROR][%s] %s", category, msg)
	}
}

// =========================================================================
// Active Streaming & Background Job Tracking
// =========================================================================

// ActiveStreamInfo tracks an in-flight video remux/stream session.
type ActiveStreamInfo struct {
	ID        string    `json:"id"`
	Path      string    `json:"path"`
	ClientIP  string    `json:"client_ip"`
	Quality   string    `json:"quality"`
	StartTime time.Time `json:"start_time"`
	Duration  string    `json:"duration"`
}

// StreamTracker coordinates active video stream sessions.
type StreamTracker struct {
	mu      sync.RWMutex
	streams map[string]*ActiveStreamInfo
}

var GlobalStreamTracker = &StreamTracker{
	streams: make(map[string]*ActiveStreamInfo),
}

// RegisterStream registers an active stream and returns a cleanup callback.
func (st *StreamTracker) RegisterStream(id string, path string, clientIP string, quality string) func() {
	st.mu.Lock()
	info := &ActiveStreamInfo{
		ID:        id,
		Path:      path,
		ClientIP:  clientIP,
		Quality:   quality,
		StartTime: time.Now(),
	}
	st.streams[id] = info
	st.mu.Unlock()

	LogInfo("VIDEO", "Stream session started: %s (Quality: %s, Client: %s)", path, quality, clientIP)

	return func() {
		st.mu.Lock()
		delete(st.streams, id)
		st.mu.Unlock()
		LogInfo("VIDEO", "Stream session finished: %s (Duration: %v)", path, time.Since(info.StartTime).Round(time.Millisecond))
	}
}

// GetActiveStreams returns all current streaming sessions.
func (st *StreamTracker) GetActiveStreams() []ActiveStreamInfo {
	st.mu.RLock()
	defer st.mu.RUnlock()

	list := make([]ActiveStreamInfo, 0, len(st.streams))
	now := time.Now()
	for _, s := range st.streams {
		item := *s
		item.Duration = now.Sub(s.StartTime).Round(time.Second).String()
		list = append(list, item)
	}
	return list
}

// =========================================================================
// CloudVault Doctor / Automated System Health Check
// =========================================================================

// DoctorCheckItem represents a single system diagnostic check result.
type DoctorCheckItem struct {
	Name    string `json:"name"`
	Status  string `json:"status"` // PASS, WARN, FAIL
	Details string `json:"details"`
	Error   string `json:"error,omitempty"`
}

// DoctorReport aggregates all diagnostic check items and runtime metrics.
type DoctorReport struct {
	Timestamp           time.Time              `json:"timestamp"`
	OverallStatus       string                 `json:"overall_status"` // HEALTHY, DEGRADED, CRITICAL
	Checks              []DoctorCheckItem      `json:"checks"`
	Metrics             map[string]interface{} `json:"metrics"`
	ActiveStreams       []ActiveStreamInfo     `json:"active_streams"`
	ActiveOptimizations []ActiveOptimizeInfo   `json:"active_optimizations,omitempty"`
	RecentErrors        []LogEntry             `json:"recent_errors"`
	VerboseDebug        bool                   `json:"verbose_debug"`
}

// getFilesystemType identifies the filesystem format (ext4, btrfs, xfs, zfs) for the given path.
func getFilesystemType(path string) string {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return "Unknown"
	}
	switch uint32(stat.Type) {
	case 0xEF53:
		return "ext4/ext3/ext2"
	case 0x9123683E:
		return "btrfs"
	case 0x58465342:
		return "xfs"
	case 0x01021994:
		return "tmpfs"
	case 0x2FC12FC1:
		return "zfs"
	default:
		return fmt.Sprintf("fs_0x%x", stat.Type)
	}
}

// RunCloudVaultDoctor performs a comprehensive automated check of the local system.
func RunCloudVaultDoctor(cfg *Config) DoctorReport {
	report := DoctorReport{
		Timestamp:    time.Now(),
		Checks:       make([]DoctorCheckItem, 0),
		Metrics:      make(map[string]interface{}),
		VerboseDebug: IsVerboseDebug(),
	}

	hasFail := false
	hasWarn := false

	addCheck := func(name string, status string, details string, errStr string) {
		report.Checks = append(report.Checks, DoctorCheckItem{
			Name:    name,
			Status:  status,
			Details: details,
			Error:   errStr,
		})
		if status == "FAIL" {
			hasFail = true
		} else if status == "WARN" {
			hasWarn = true
		}
	}

	// 1. Root Storage Directory Check
	root := cfg.StorageDir
	if root == "" {
		root = rootDir
	}
	if info, err := os.Stat(root); err != nil {
		addCheck("Root Storage Directory", "FAIL", fmt.Sprintf("Path does not exist: %s", root), err.Error())
	} else if !info.IsDir() {
		addCheck("Root Storage Directory", "FAIL", fmt.Sprintf("Path is not a directory: %s", root), "Not a directory")
	} else {
		// Test write permission
		testFile := filepath.Join(root, fmt.Sprintf(".cv_doctor_test_%d", time.Now().UnixNano()))
		if err := os.WriteFile(testFile, []byte("ok"), 0644); err != nil {
			addCheck("Storage Write Permission", "FAIL", fmt.Sprintf("Cannot write to storage dir %s", root), err.Error())
		} else {
			_ = os.Remove(testFile)
			// Check filesystem type & birthtime
			fsType := getFilesystemType(root)
			var btimeSupport string
			if testStat, err := os.Stat(root); err == nil {
				bt := getFileBirthtime(root, testStat)
				if bt > 0 {
					btimeSupport = "statx birthtime supported"
				} else {
					btimeSupport = "mtime fallback"
				}
			}
			addCheck("Root Storage Directory", "PASS", fmt.Sprintf("Writable (%s, %s)", fsType, btimeSupport), "")
		}
	}

	// 2. Trash Storage Directory Check
	trashPath := cfg.TrashDir
	if trashPath == "" {
		trashPath = trashDirPath
	}
	if info, err := os.Stat(trashPath); err != nil {
		addCheck("Trash Directory", "WARN", fmt.Sprintf("Trash dir missing, will be auto-created: %s", trashPath), err.Error())
	} else if !info.IsDir() {
		addCheck("Trash Directory", "FAIL", fmt.Sprintf("Trash path is not a directory: %s", trashPath), "Not a directory")
	} else {
		items, _ := listTrashItems()
		addCheck("Trash Directory", "PASS", fmt.Sprintf("Writable (%d items in bin, %d-day TTL)", len(items), cfg.TrashTTLDays), "")
	}

	// 3. Port & Network Listener Check
	listen := cfg.ListenAddr
	if listen == "" {
		listen = listenAddr
	}
	l, err := net.Listen("tcp", listen)
	if err == nil {
		_ = l.Close()
		addCheck("Network Port Binding", "PASS", fmt.Sprintf("Port %s is available", listen), "")
	} else {
		// If port is occupied, check if it's our own cloudvault process
		sysStatus := getCloudVaultServiceStatus()
		if sysStatus.Active {
			addCheck("Network Port Binding", "PASS", fmt.Sprintf("Port %s in use by active cloudvault.service (PID %d)", listen, sysStatus.PID), "")
		} else {
			addCheck("Network Port Binding", "WARN", fmt.Sprintf("Port %s currently in use: %v", listen, err), err.Error())
		}
	}

	// 4. FFmpeg Media Processor Check
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		addCheck("FFmpeg Transcoder", "WARN", "ffmpeg binary not found in PATH; fast-start streaming disabled", "Missing ffmpeg")
	} else {
		out, _ := exec.Command(ffmpegPath, "-version").Output()
		firstLine := strings.Split(string(out), "\n")[0]
		addCheck("FFmpeg Transcoder", "PASS", fmt.Sprintf("%s (%s)", firstLine, ffmpegPath), "")
	}

	// 5. FFprobe Metadata Probe Check
	ffprobePath, err := exec.LookPath("ffprobe")
	if err != nil {
		addCheck("FFprobe Inspector", "WARN", "ffprobe binary not found in PATH; video metadata probe will be limited", "Missing ffprobe")
	} else {
		addCheck("FFprobe Inspector", "PASS", fmt.Sprintf("Installed at %s", ffprobePath), "")
	}

	// 6. Systemd Service Integration Check
	if _, err := os.Stat(serviceUnitPath); err != nil {
		addCheck("Systemd Service Unit", "WARN", "cloudvault.service not installed in /etc/systemd/system", "Unit missing")
	} else {
		sysStatus := getCloudVaultServiceStatus()
		if sysStatus.Active {
			addCheck("Systemd Service Unit", "PASS", fmt.Sprintf("Active & Running (PID %d, Uptime: %s)", sysStatus.PID, sysStatus.UptimeStr), "")
		} else {
			addCheck("Systemd Service Unit", "WARN", "Installed but currently stopped or standby", "")
		}
	}

	// 7. Tailscale Mesh Network Check
	tsInfo := getTailscaleLiveInfo()
	if tsInfo.Connected {
		addCheck("Tailscale Mesh Network", "PASS", fmt.Sprintf("Connected (IP: %s, MagicDNS: %s)", tsInfo.IP, tsInfo.MagicDNS), "")
	} else if cfg.TailscaleEnabled {
		if tsInfo.AuthURL != "" {
			addCheck("Tailscale Mesh Network", "WARN", "Embedded node pending login authentication", tsInfo.AuthURL)
		} else {
			addCheck("Tailscale Mesh Network", "WARN", "Embedded node offline or connecting", "")
		}
	} else {
		addCheck("Tailscale Mesh Network", "PASS", "Embedded Tailscale disabled in configuration", "")
	}

	// 8. Master Access Password & Security Check
	if cfg.MasterPassword == "" {
		addCheck("Master Password", "FAIL", "Master password is empty; server will reject startup", "No password configured")
	} else {
		addCheck("Master Password", "PASS", "Configured and encrypted sessions active", "")
	}

	// Runtime metrics
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	report.Metrics["goroutines"] = runtime.NumGoroutine()
	report.Metrics["heap_alloc_mb"] = float64(mem.HeapAlloc) / 1024 / 1024
	report.Metrics["heap_sys_mb"] = float64(mem.HeapSys) / 1024 / 1024
	report.Metrics["sys_ram_mb"] = float64(mem.Sys) / 1024 / 1024
	report.Metrics["num_gc"] = mem.NumGC
	report.Metrics["go_version"] = runtime.Version()
	report.Metrics["cpu_cores"] = runtime.NumCPU()

	// Disk metrics
	var stat syscall.Statfs_t
	if err := syscall.Statfs(root, &stat); err == nil {
		total := stat.Blocks * uint64(stat.Bsize)
		free := stat.Bavail * uint64(stat.Bsize)
		report.Metrics["disk_total_gb"] = float64(total) / 1024 / 1024 / 1024
		report.Metrics["disk_free_gb"] = float64(free) / 1024 / 1024 / 1024
		report.Metrics["inodes_total"] = stat.Files
		report.Metrics["inodes_free"] = stat.Ffree
	}

	report.ActiveStreams = GlobalStreamTracker.GetActiveStreams()
	report.ActiveOptimizations = GlobalOptimizerTracker.GetActiveSummaries()
	report.RecentErrors = GlobalLogBuffer.GetErrors(25)
	report.Metrics["log_buffer_count"] = GlobalLogBuffer.Count()

	if hasFail {
		report.OverallStatus = "CRITICAL"
	} else if hasWarn {
		report.OverallStatus = "DEGRADED"
	} else {
		report.OverallStatus = "HEALTHY"
	}

	return report
}

// FetchDaemonDiagnostics queries the running background CloudVault server daemon via HTTP.
func FetchDaemonDiagnostics(cfg *Config) (*DoctorReport, error) {
	addr := dialListenAddr(cfg.ListenAddr)
	targetURL := fmt.Sprintf("http://%s/api/system/debug", addr)
	client := http.Client{Timeout: 350 * time.Millisecond}
	req, err := http.NewRequest(http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	if cfg.MasterPassword != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.MasterPassword)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("server returned HTTP %d", resp.StatusCode)
	}
	var rep DoctorReport
	if err := json.NewDecoder(resp.Body).Decode(&rep); err != nil {
		return nil, err
	}
	return &rep, nil
}

// GetDiagnosticsReport returns diagnostics from the active server daemon, falling back to local analysis if offline.
func GetDiagnosticsReport(cfg *Config) *DoctorReport {
	if rep, err := FetchDaemonDiagnostics(cfg); err == nil && rep != nil {
		return rep
	}
	r := RunCloudVaultDoctor(cfg)
	return &r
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
	b.WriteString(fmt.Sprintf("Goroutines:       %v\n", report.Metrics["goroutines"]))
	b.WriteString(fmt.Sprintf("Heap Allocated:   %.2f MB\n", report.Metrics["heap_alloc_mb"]))
	b.WriteString(fmt.Sprintf("System RAM Used:  %.2f MB\n", report.Metrics["sys_ram_mb"]))
	b.WriteString(fmt.Sprintf("Garbage Collects: %v cycles\n", report.Metrics["num_gc"]))
	if tot, ok := report.Metrics["disk_total_gb"]; ok {
		b.WriteString(fmt.Sprintf("Disk Total Space: %.2f GB (Free: %.2f GB)\n", tot, report.Metrics["disk_free_gb"]))
	}
	if in, ok := report.Metrics["inodes_total"]; ok {
		b.WriteString(fmt.Sprintf("Inodes Total:     %v (Free: %v)\n", in, report.Metrics["inodes_free"]))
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

// =========================================================================
// HTTP Debug & Request Logging Middleware
// =========================================================================

type responseRecorder struct {
	http.ResponseWriter
	statusCode   int
	bytesWritten int64
}

func (rec *responseRecorder) WriteHeader(code int) {
	rec.statusCode = code
	rec.ResponseWriter.WriteHeader(code)
}

func (rec *responseRecorder) Write(b []byte) (int, error) {
	n, err := rec.ResponseWriter.Write(b)
	rec.bytesWritten += int64(n)
	return n, err
}

// debugLoggingMiddleware logs every incoming HTTP request and measures latency.
// Panics are recovered by recoverMiddleware, which runs inside it.
func debugLoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		rec := &responseRecorder{
			ResponseWriter: w,
			statusCode:     http.StatusOK,
		}

		defer func() {
			latency := time.Since(start).Milliseconds()
			clientIP, _, _ := net.SplitHostPort(r.RemoteAddr)
			if clientIP == "" {
				clientIP = r.RemoteAddr
			}

			level := LevelInfo
			if rec.statusCode >= 500 {
				level = LevelError
			} else if rec.statusCode >= 400 {
				level = LevelWarn
			} else if strings.HasPrefix(r.URL.Path, "/assets/") {
				level = LevelDebug
			}

			category := "HTTP"
			if strings.HasPrefix(r.URL.Path, "/api/fs/video") {
				category = "VIDEO"
			} else if strings.HasPrefix(r.URL.Path, "/api/fs/trash") {
				category = "TRASH"
			} else if strings.HasPrefix(r.URL.Path, "/api/fs") {
				category = "FS"
			} else if strings.HasPrefix(r.URL.Path, "/api/login") || strings.HasPrefix(r.URL.Path, "/api/logout") {
				category = "AUTH"
			}

			entry := LogEntry{
				Level:      level,
				Category:   category,
				Message:    fmt.Sprintf("%s %s", r.Method, r.URL.Path),
				StatusCode: rec.statusCode,
				LatencyMs:  latency,
				ClientIP:   clientIP,
				Method:     r.Method,
				Path:       r.URL.Path,
			}
			GlobalLogBuffer.Add(entry)

			if IsVerboseDebug() || level == LevelWarn || level == LevelError {
				log.Printf("[%s][%s] %s %s -> %d (%dms) [%s]",
					level, category, r.Method, r.URL.Path, rec.statusCode, latency, clientIP)
			}
		}()

		next.ServeHTTP(rec, r)
	})
}

// =========================================================================
// Debug HTTP API Handlers
// =========================================================================

// runtimeConfig is the saved configuration overlaid with the settings the
// running server actually uses (CLI flags such as --dir/--addr win), so
// health checks describe the live instance rather than the config file.
func runtimeConfig() *Config {
	cfg := loadConfig()
	if rootDir != "" {
		cfg.StorageDir = rootDir
	}
	if trashDirPath != "" {
		cfg.TrashDir = trashDirPath
	}
	if listenAddr != "" {
		cfg.ListenAddr = listenAddr
	}
	// The running password can come from --password instead of the config
	// file, so report what the server actually uses: otherwise a server
	// started with the flag is reported as having no password at all.
	if masterPassword != "" {
		cfg.MasterPassword = masterPassword
	}
	return cfg
}

// handleSystemDebug returns doctor report (GET) or toggles verbose debug (POST).
func handleSystemDebug(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var payload struct {
			Verbose *bool `json:"verbose"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err == nil && payload.Verbose != nil {
			SetVerboseDebug(*payload.Verbose)
		} else {
			SetVerboseDebug(!IsVerboseDebug())
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success":       true,
			"verbose_debug": IsVerboseDebug(),
		})
		return
	}

	cfg := runtimeConfig()
	report := RunCloudVaultDoctor(cfg)
	for i := range report.Checks {
		detail := report.Checks[i].Details
		if strings.Contains(detail, "/home/") || strings.Contains(detail, "/usr/") {
			if report.Checks[i].Status == "PASS" {
				report.Checks[i].Details = "Operational"
			} else {
				report.Checks[i].Details = "Check failed"
			}
		}
		if strings.Contains(detail, "PID") {
			report.Checks[i].Details = "Active and listening"
		}
		if strings.Contains(detail, "btrfs") || strings.Contains(detail, "ext4") || strings.Contains(detail, "xfs") {
			report.Checks[i].Details = "Storage is writable and healthy"
		}
		report.Checks[i].Error = ""
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(report)
}

// handleSystemLogs returns recent structured logs with filtering.
func handleSystemLogs(w http.ResponseWriter, r *http.Request) {
	limitStr := r.URL.Query().Get("limit")
	limit := 100
	if l, err := strconv.Atoi(limitStr); err == nil && l > 0 {
		limit = l
	}

	minLevel := LogLevel(strings.ToUpper(r.URL.Query().Get("level")))
	if minLevel == "" {
		minLevel = LevelDebug
	}

	category := r.URL.Query().Get("category")
	logs := GlobalLogBuffer.GetEntries(limit, minLevel, category)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"total": len(logs),
		"logs":  logs,
	})
}

// handleSystemLogsClear clears the in-memory log buffer.
func handleSystemLogsClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	GlobalLogBuffer.Clear()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Log buffer cleared",
	})
}

var serverStartTime = time.Now()

// HealthSummary provides a concise, high-speed status report for UI widgets, plasmoids, and monitoring.
type HealthSummary struct {
	Timestamp  string `json:"timestamp"`
	CloudVault struct {
		Online           bool    `json:"online"`
		PID              int     `json:"pid"`
		Uptime           string  `json:"uptime"`
		UptimeSeconds    int64   `json:"uptime_seconds"`
		ListenAddr       string  `json:"listen_addr"`
		StorageDir       string  `json:"storage_dir"`
		DiskFreeGB       float64 `json:"disk_free_gb"`
		DiskTotalGB      float64 `json:"disk_total_gb"`
		DiskUsagePercent float64 `json:"disk_usage_percent"`
	} `json:"cloudvault"`
	Tailscale struct {
		Enabled      bool   `json:"enabled"`
		Connected    bool   `json:"connected"`
		Mode         string `json:"mode"`
		Hostname     string `json:"hostname"`
		MagicDNS     string `json:"magic_dns"`
		IP           string `json:"ip"`
		ServeURL     string `json:"serve_url"`
		HTTPSEnabled bool   `json:"https_enabled"`
		AuthURL      string `json:"auth_url,omitempty"`
	} `json:"tailscale"`
	Health struct {
		Status       string            `json:"status"` // "HEALTHY", "DEGRADED", "ERROR"
		ScorePercent int               `json:"score_percent"`
		ChecksPassed int               `json:"checks_passed"`
		ChecksTotal  int               `json:"checks_total"`
		Checks       []DoctorCheckItem `json:"checks"`
	} `json:"health"`
	Errors struct {
		Count       int        `json:"count"`
		HasCritical bool       `json:"has_critical"`
		Recent      []LogEntry `json:"recent"`
	} `json:"errors"`
	Metrics struct {
		HeapAllocMB float64 `json:"heap_alloc_mb"`
		SysRAMMB    float64 `json:"sys_ram_mb"`
		Goroutines  int     `json:"goroutines"`
	} `json:"metrics"`
}

// GetHealthSummary generates a fast, consolidated system health report.
func GetHealthSummary(cfg *Config) HealthSummary {
	var summary HealthSummary
	summary.Timestamp = time.Now().Format(time.RFC3339)

	// 1. CloudVault Core
	summary.CloudVault.Online = true
	summary.CloudVault.PID = os.Getpid()
	uptimeDuration := time.Since(serverStartTime).Round(time.Second)
	summary.CloudVault.Uptime = uptimeDuration.String()
	summary.CloudVault.UptimeSeconds = int64(uptimeDuration.Seconds())
	summary.CloudVault.ListenAddr = formatListenAddr(cfg.ListenAddr)
	summary.CloudVault.StorageDir = cfg.StorageDir

	var stat syscall.Statfs_t
	if err := syscall.Statfs(cfg.StorageDir, &stat); err == nil && stat.Blocks > 0 {
		total := stat.Blocks * uint64(stat.Bsize)
		free := stat.Bavail * uint64(stat.Bsize)
		totGB := float64(total) / (1024 * 1024 * 1024)
		freeGB := float64(free) / (1024 * 1024 * 1024)
		summary.CloudVault.DiskTotalGB = math.Round(totGB*10) / 10
		summary.CloudVault.DiskFreeGB = math.Round(freeGB*10) / 10
		used := float64(total - free)
		summary.CloudVault.DiskUsagePercent = math.Round((used/float64(total))*1000) / 10
	}

	// 2. Tailscale
	tsInfo := getTailscaleLiveInfo()
	summary.Tailscale.Enabled = cfg.TailscaleEnabled
	summary.Tailscale.Connected = tsInfo.Connected
	summary.Tailscale.Mode = "embedded"
	summary.Tailscale.Hostname = cfg.TailscaleHostname
	summary.Tailscale.MagicDNS = tsInfo.MagicDNS
	summary.Tailscale.IP = tsInfo.IP
	summary.Tailscale.ServeURL = tsInfo.ServeURL
	summary.Tailscale.HTTPSEnabled = cfg.TailscaleHTTPS
	summary.Tailscale.AuthURL = tsInfo.AuthURL

	// 3. Overall Health & Doctor Checks
	doc := RunCloudVaultDoctor(cfg)
	summary.Health.Status = string(doc.OverallStatus)
	summary.Health.Checks = doc.Checks
	summary.Health.ChecksTotal = len(doc.Checks)
	passed := 0
	for _, c := range doc.Checks {
		if c.Status == "PASS" {
			passed++
		}
	}
	summary.Health.ChecksPassed = passed
	if summary.Health.ChecksTotal > 0 {
		summary.Health.ScorePercent = int(float64(passed) / float64(summary.Health.ChecksTotal) * 100)
	} else {
		summary.Health.ScorePercent = 100
	}

	// 4. Errors & Diagnostics
	recentErrors := GlobalLogBuffer.GetErrors(10)
	summary.Errors.Count = len(recentErrors)
	summary.Errors.Recent = recentErrors
	for _, errLog := range recentErrors {
		if errLog.Level == LevelError {
			summary.Errors.HasCritical = true
			break
		}
	}

	// 5. Lightweight Metrics
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	summary.Metrics.HeapAllocMB = math.Round((float64(mem.HeapAlloc)/(1024*1024))*10) / 10
	summary.Metrics.SysRAMMB = math.Round((float64(mem.Sys)/(1024*1024))*10) / 10
	summary.Metrics.Goroutines = runtime.NumGoroutine()

	return summary
}

// sanitizeHealthSummaryForClient returns a version of HealthSummary safe to send over HTTP without leaking host OS details.
func sanitizeHealthSummaryForClient(s HealthSummary) HealthSummary {
	s.CloudVault.StorageDir = "/"
	s.CloudVault.PID = 0
	if s.CloudVault.ListenAddr != "" {
		s.CloudVault.ListenAddr = formatListenAddr(s.CloudVault.ListenAddr)
	}

	var sanitizedChecks []DoctorCheckItem
	for _, c := range s.Health.Checks {
		detail := c.Details
		// Mask any host paths (e.g. /home/..., /usr/...)
		if strings.Contains(detail, "/home/") || strings.Contains(detail, "/usr/") {
			if c.Status == "PASS" {
				detail = "Operational"
			} else {
				detail = "Check failed"
			}
		}
		// Mask process IDs
		if strings.Contains(detail, "PID") {
			detail = "Service is active and listening"
		}
		// Mask filesystem names (e.g. btrfs, ext4, xfs)
		if strings.Contains(detail, "btrfs") || strings.Contains(detail, "ext4") || strings.Contains(detail, "xfs") {
			detail = "Storage is writable and healthy"
		}
		sanitizedChecks = append(sanitizedChecks, DoctorCheckItem{
			Name:    c.Name,
			Status:  c.Status,
			Details: detail,
		})
	}
	s.Health.Checks = sanitizedChecks

	// Strip internal error log objects which might contain stack traces, host paths, or IPs
	s.Errors.Recent = nil

	return s
}

// handleSystemHealth serves GET /api/system/health.
func handleSystemHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, r, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	cfg := runtimeConfig()
	summary := GetHealthSummary(cfg)
	sanitized := sanitizeHealthSummaryForClient(summary)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(sanitized)
}
