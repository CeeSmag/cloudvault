package diag

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/logbuf"
	"cloudvault/internal/media"
)

// Type aliases preserve the domain vocabulary while keeping the core log
// buffer and stream tracker in the zero-dependency inner package logbuf.
type (
	LogLevel         = logbuf.Level
	LogEntry         = logbuf.Entry
	RingBuffer       = logbuf.RingBuffer
	ActiveStreamInfo = logbuf.ActiveStream
	StreamTracker    = logbuf.StreamTracker
)

const (
	LevelDebug = logbuf.LevelDebug
	LevelInfo  = logbuf.LevelInfo
	LevelWarn  = logbuf.LevelWarn
	LevelError = logbuf.LevelError
)

// NewRingBuffer creates a bounded in-memory log ring buffer.
func NewRingBuffer(capacity int) *RingBuffer {
	return logbuf.NewRingBuffer(capacity)
}

// DefaultLogger, GlobalLogBuffer (normal operation logs), GlobalDebugBuffer
// (verbose debug traces), and GlobalStreamTracker back process-level diagnostics.
var (
	DefaultLogger       = logbuf.NewLogger(logbuf.NewRingBuffer(1000))
	GlobalLogBuffer     = DefaultLogger.Buffer()
	GlobalDebugBuffer   = DefaultLogger.DebugBuffer()
	GlobalStreamTracker = logbuf.NewStreamTracker(DefaultLogger)
)

func SetVerboseDebug(enabled bool) { DefaultLogger.SetVerbose(enabled) }
func IsVerboseDebug() bool         { return DefaultLogger.IsVerbose() }

func LogDebug(category, format string, args ...any) { DefaultLogger.Debug(category, format, args...) }
func LogInfo(category, format string, args ...any)  { DefaultLogger.Info(category, format, args...) }
func LogWarn(category, format string, args ...any)  { DefaultLogger.Warn(category, format, args...) }
func LogError(category string, err error, format string, args ...any) {
	DefaultLogger.Error(category, err, format, args...)
}
func RecordHTTP(entry LogEntry) { DefaultLogger.RecordHTTP(entry) }
func GetLogEntries(limit int, minLevel LogLevel, category, stream string) []LogEntry {
	return DefaultLogger.Entries(limit, minLevel, category, stream)
}
func ClearLogs() { DefaultLogger.Clear() }

// StorageProbe is the minimal read-only storage interface needed by the health
// doctor, decoupling diag from the concrete internal/storage implementation.
type StorageProbe interface {
	RootDir() string
	TrashDir() string
	TrashCount() (int, error)
}

type DoctorCheckItem struct {
	Name    string `json:"name"`
	Status  string `json:"status"` // PASS, WARN, FAIL
	Details string `json:"details"`
	Error   string `json:"error,omitempty"`
}

type DoctorReport struct {
	Timestamp     time.Time          `json:"timestamp"`
	OverallStatus string             `json:"overall_status"` // HEALTHY, DEGRADED, CRITICAL
	Checks        []DoctorCheckItem  `json:"checks"`
	Metrics       map[string]any     `json:"metrics"`
	ActiveStreams []ActiveStreamInfo `json:"active_streams"`
	RecentErrors  []LogEntry         `json:"recent_errors"`
	VerboseDebug  bool               `json:"verbose_debug"`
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

var writeProbeCache struct {
	mu     sync.Mutex
	root   string
	fsType string
	at     time.Time
}

const writeProbeCacheTTL = 30 * time.Second

func checkStorageWritable(root string) (fsType string, err error) {
	if accessErr := syscall.Access(root, 2); accessErr != nil { // W_OK
		return "", accessErr
	}
	writeProbeCache.mu.Lock()
	if writeProbeCache.root == root && !writeProbeCache.at.IsZero() && time.Since(writeProbeCache.at) < writeProbeCacheTTL {
		cachedFS := writeProbeCache.fsType
		writeProbeCache.mu.Unlock()
		return cachedFS, nil
	}
	writeProbeCache.mu.Unlock()

	testFile := filepath.Join(root, fmt.Sprintf(".cv_doctor_test_%d", time.Now().UnixNano()))
	if err := os.WriteFile(testFile, []byte("ok"), 0o600); err != nil {
		return "", err
	}
	_ = os.Remove(testFile) // best effort cleanup of doctor probe file
	fsType = getFilesystemType(root)

	writeProbeCache.mu.Lock()
	writeProbeCache.root = root
	writeProbeCache.fsType = fsType
	writeProbeCache.at = time.Now()
	writeProbeCache.mu.Unlock()
	return fsType, nil
}

// RunCloudVaultDoctor evaluates storage health, FFmpeg availability, and hardware transcoding.
func RunCloudVaultDoctor(cfg *config.Config, probe StorageProbe) DoctorReport {
	report := DoctorReport{
		Timestamp:    time.Now(),
		Checks:       make([]DoctorCheckItem, 0),
		Metrics:      make(map[string]any),
		VerboseDebug: IsVerboseDebug(),
	}

	hasFail := false
	hasWarn := false
	addCheck := func(name, status, details, errStr string) {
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

	root := probe.RootDir()
	if info, err := os.Stat(root); err != nil {
		addCheck("Root Storage Directory", "FAIL", fmt.Sprintf("Path does not exist: %s", root), err.Error())
	} else if !info.IsDir() {
		addCheck("Root Storage Directory", "FAIL", fmt.Sprintf("Path is not a directory: %s", root), "Not a directory")
	} else {
		fsType, werr := checkStorageWritable(root)
		if werr != nil {
			addCheck("Storage Write Permission", "FAIL", fmt.Sprintf("Cannot write to storage dir %s", root), werr.Error())
		} else {
			addCheck("Root Storage Directory", "PASS", fmt.Sprintf("Writable (%s)", fsType), "")
		}
	}

	trashPath := probe.TrashDir()
	if info, err := os.Stat(trashPath); err != nil {
		addCheck("Trash Directory", "WARN", fmt.Sprintf("Trash dir missing: %s", trashPath), err.Error())
	} else if !info.IsDir() {
		addCheck("Trash Directory", "FAIL", fmt.Sprintf("Trash path is not a directory: %s", trashPath), "Not a directory")
	} else {
		// Unreadable trash count defaults to 0 while reporting directory existence.
		count, _ := probe.TrashCount()
		addCheck("Trash Directory", "PASS", fmt.Sprintf("Writable (%d items in trash)", count), "")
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

	report.ActiveStreams = GlobalStreamTracker.ActiveStreams()
	report.RecentErrors = GlobalLogBuffer.Issues(25)
	report.Metrics["log_buffer_count"] = GlobalLogBuffer.Count()
	report.Metrics["debug_log_buffer_count"] = GlobalDebugBuffer.Count()
	report.Metrics["video_transcoding"] = vtCheck.Details
	populateDoctorRuntimeMetrics(report.Metrics, root)

	switch {
	case hasFail:
		report.OverallStatus = "CRITICAL"
	case hasWarn:
		report.OverallStatus = "DEGRADED"
	default:
		report.OverallStatus = "HEALTHY"
	}

	return report
}

func populateDoctorRuntimeMetrics(metrics map[string]any, root string) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	metrics["goroutines"] = runtime.NumGoroutine()
	metrics["heap_alloc_mb"] = math.Round((float64(mem.HeapAlloc)/(1024*1024))*100) / 100
	metrics["sys_ram_mb"] = math.Round((float64(mem.Sys)/(1024*1024))*100) / 100
	metrics["num_gc"] = int(mem.NumGC)

	var st syscall.Statfs_t
	if err := syscall.Statfs(root, &st); err == nil && st.Blocks > 0 {
		total := float64(st.Blocks*uint64(st.Bsize)) / (1024 * 1024 * 1024)
		free := float64(st.Bavail*uint64(st.Bsize)) / (1024 * 1024 * 1024)
		metrics["disk_total_gb"] = math.Round(total*100) / 100
		metrics["disk_free_gb"] = math.Round(free*100) / 100
		metrics["inodes_total"] = int64(st.Files)
		metrics["inodes_free"] = int64(st.Ffree)
	}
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

	available := media.DetectAvailableDevices()
	res := media.ResolveDevice(hwAccel, available)

	if _, err := media.CPUEncoder(); err != nil && res.Device.ID == "cpu" {
		return DoctorCheckItem{
			Name:    "Video Transcoding",
			Status:  "WARN",
			Details: "Unavailable (ffmpeg has no H.264 encoder)",
			Error:   "Install OpenH264 or an ffmpeg build with libx264 to transcode formats that browsers cannot play",
		}
	}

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
