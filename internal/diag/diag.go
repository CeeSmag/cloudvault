package diag

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/storage"
)

type LogLevel string

const (
	LevelDebug LogLevel = "DEBUG"
	LevelInfo  LogLevel = "INFO"
	LevelWarn  LogLevel = "WARN"
	LevelError LogLevel = "ERROR"
)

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

type RingBuffer struct {
	mu       sync.RWMutex
	entries  []LogEntry
	capacity int
	head     int
	count    int
}

func NewRingBuffer(capacity int) *RingBuffer {
	if capacity <= 0 {
		capacity = 1000
	}
	return &RingBuffer{
		entries:  make([]LogEntry, capacity),
		capacity: capacity,
	}
}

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

func (rb *RingBuffer) GetEntries(limit int, minLevel LogLevel, category string) []LogEntry {
	rb.mu.RLock()
	defer rb.mu.RUnlock()

	if limit <= 0 || limit > rb.count {
		limit = rb.count
	}

	category = strings.ToUpper(strings.TrimSpace(category))
	minWeight := levelWeight(minLevel)

	results := make([]LogEntry, 0, limit)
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

func (rb *RingBuffer) GetErrors(limit int) []LogEntry {
	return rb.GetEntries(limit, LevelWarn, "")
}

func (rb *RingBuffer) Clear() {
	rb.mu.Lock()
	defer rb.mu.Unlock()
	rb.head = 0
	rb.count = 0
}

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

var GlobalLogBuffer = NewRingBuffer(1000)

var (
	verboseDebugMu sync.RWMutex
	verboseDebug   bool
)

func SetVerboseDebug(enabled bool) {
	verboseDebugMu.Lock()
	verboseDebug = enabled
	verboseDebugMu.Unlock()
}

func IsVerboseDebug() bool {
	verboseDebugMu.RLock()
	defer verboseDebugMu.RUnlock()
	return verboseDebug
}

func LogDebug(category string, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	GlobalLogBuffer.Add(LogEntry{
		Level:    LevelDebug,
		Category: category,
		Message:  msg,
	})
	if IsVerboseDebug() {
		log.Printf("[DEBUG][%s] %s", category, msg)
	}
}

func LogInfo(category string, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	GlobalLogBuffer.Add(LogEntry{
		Level:    LevelInfo,
		Category: category,
		Message:  msg,
	})
	if IsVerboseDebug() {
		log.Printf("[INFO][%s] %s", category, msg)
	}
}

func LogWarn(category string, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	GlobalLogBuffer.Add(LogEntry{
		Level:    LevelWarn,
		Category: category,
		Message:  msg,
	})
	log.Printf("[WARN][%s] %s", category, msg)
}

func LogError(category string, err error, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	details := ""
	if err != nil {
		details = err.Error()
	}
	GlobalLogBuffer.Add(LogEntry{
		Level:    LevelError,
		Category: category,
		Message:  msg,
		Details:  details,
	})
	if details != "" {
		log.Printf("[ERROR][%s] %s (Cause: %s)", category, msg, details)
	} else {
		log.Printf("[ERROR][%s] %s", category, msg)
	}
}

type ActiveStreamInfo struct {
	ID        string    `json:"id"`
	Path      string    `json:"path"`
	ClientIP  string    `json:"client_ip"`
	Quality   string    `json:"quality"`
	StartTime time.Time `json:"start_time"`
	Duration  string    `json:"duration"`
}

type ActiveOptimizeInfo struct {
	SrcPath      string  `json:"src_path"`
	DestFilename string  `json:"dest_filename"`
	Status       string  `json:"status"`
	Progress     float64 `json:"progress"`
	Speed        string  `json:"speed"`
	ETASeconds   int     `json:"eta_seconds"`
	Duration     string  `json:"duration"`
}

type StreamTracker struct {
	mu      sync.RWMutex
	streams map[string]*ActiveStreamInfo
}

var GlobalStreamTracker = &StreamTracker{
	streams: make(map[string]*ActiveStreamInfo),
}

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

type DoctorCheckItem struct {
	Name    string `json:"name"`
	Status  string `json:"status"` // PASS, WARN, FAIL
	Details string `json:"details"`
	Error   string `json:"error,omitempty"`
}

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

func RunCloudVaultDoctor(cfg *config.Config, store *storage.Storage) DoctorReport {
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

	root := store.RootDir()
	if info, err := os.Stat(root); err != nil {
		addCheck("Root Storage Directory", "FAIL", fmt.Sprintf("Path does not exist: %s", root), err.Error())
	} else if !info.IsDir() {
		addCheck("Root Storage Directory", "FAIL", fmt.Sprintf("Path is not a directory: %s", root), "Not a directory")
	} else {
		testFile := filepath.Join(root, fmt.Sprintf(".cv_doctor_test_%d", time.Now().UnixNano()))
		if err := os.WriteFile(testFile, []byte("ok"), 0644); err != nil {
			addCheck("Storage Write Permission", "FAIL", fmt.Sprintf("Cannot write to storage dir %s", root), err.Error())
		} else {
			_ = os.Remove(testFile)
			fsType := getFilesystemType(root)
			addCheck("Root Storage Directory", "PASS", fmt.Sprintf("Writable (%s)", fsType), "")
		}
	}

	trashPath := store.TrashDir()
	if info, err := os.Stat(trashPath); err != nil {
		addCheck("Trash Directory", "WARN", fmt.Sprintf("Trash dir missing: %s", trashPath), err.Error())
	} else if !info.IsDir() {
		addCheck("Trash Directory", "FAIL", fmt.Sprintf("Trash path is not a directory: %s", trashPath), "Not a directory")
	} else {
		items, _ := store.ListTrash()
		addCheck("Trash Directory", "PASS", fmt.Sprintf("Writable (%d items in bin)", len(items)), "")
	}

	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		addCheck("FFmpeg Transcoder", "WARN", "ffmpeg binary not found in PATH", "Missing ffmpeg")
	} else if _, probeErr := exec.LookPath("ffprobe"); probeErr != nil {
		addCheck("FFmpeg Transcoder", "WARN", "ffmpeg installed; ffprobe missing in PATH", "Install ffprobe for video stream and subtitle inspection")
	} else {
		addCheck("FFmpeg Transcoder", "PASS", fmt.Sprintf("Installed at %s", ffmpegPath), "")
	}

	hwMode := config.HWAccelAuto
	if cfg != nil && cfg.HardwareAccel != "" {
		hwMode = cfg.HardwareAccel
	}
	vtCheck := BuildVideoTranscodingCheck(hwMode)
	addCheck(vtCheck.Name, vtCheck.Status, vtCheck.Details, vtCheck.Error)

	report.ActiveStreams = GlobalStreamTracker.GetActiveStreams()
	report.RecentErrors = GlobalLogBuffer.GetErrors(25)
	report.Metrics["log_buffer_count"] = GlobalLogBuffer.Count()
	report.Metrics["video_transcoding"] = vtCheck.Details

	if hasFail {
		report.OverallStatus = "CRITICAL"
	} else if hasWarn {
		report.OverallStatus = "DEGRADED"
	} else {
		report.OverallStatus = "HEALTHY"
	}

	return report
}

// BuildVideoTranscodingCheck inspects FFmpeg and hardware encoder availability for Video Transcoding.
func BuildVideoTranscodingCheck(hwAccel string) DoctorCheckItem {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return DoctorCheckItem{
			Name:    "Video Transcoding",
			Status:  "WARN",
			Details: "Unavailable (ffmpeg not found in PATH)",
			Error:   "Install ffmpeg to enable on-the-fly HLS video transcoding",
		}
	}

	available := storage.DetectAvailableTranscodeDevices()
	res := storage.ResolveTranscodeDeviceFromList(hwAccel, available)

	names := make([]string, 0, len(available))
	for _, d := range available {
		names = append(names, d.Name)
	}
	modeLabel := "Auto"
	if res.Mode != "auto" {
		modeLabel = "Manual"
	}
	details := fmt.Sprintf("%s - %s (%s) · Available: %s",
		modeLabel, res.Device.Name, strings.ToUpper(res.Device.Encoder), strings.Join(names, ", "))

	if res.Fallback {
		return DoctorCheckItem{
			Name:    "Video Transcoding",
			Status:  "WARN",
			Details: details,
			Error:   res.FallbackReason,
		}
	}
	return DoctorCheckItem{
		Name:    "Video Transcoding",
		Status:  "PASS",
		Details: details,
	}
}
