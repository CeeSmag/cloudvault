package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type VideoMetadata struct {
	Duration    float64 `json:"duration"`
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	VideoCodec  string  `json:"video_codec"`
	AudioCodec  string  `json:"audio_codec"`
	FormatName  string  `json:"format_name"`
	Bitrate     int64   `json:"bitrate"`
	IsFastStart bool    `json:"is_faststart"`
	NeedsStream bool    `json:"needs_stream"`
	Recommended string  `json:"recommended"` // "direct" or "stream"
}

// isMP4FastStart reads container atoms to check if 'moov' appears before 'mdat'.
func isMP4FastStart(filePath string) bool {
	f, err := os.Open(filePath)
	if err != nil {
		return false
	}
	defer f.Close()

	var buf [8]byte
	for {
		n, err := io.ReadFull(f, buf[:])
		if err != nil || n < 8 {
			return false
		}

		size := binary.BigEndian.Uint32(buf[0:4])
		atom := string(buf[4:8])

		if atom == "moov" {
			return true // moov found before mdat!
		}
		if atom == "mdat" {
			return false // mdat found before moov!
		}

		var offset int64
		if size == 1 {
			var size64Buf [8]byte
			if _, err := io.ReadFull(f, size64Buf[:]); err != nil {
				return false
			}
			size64 := binary.BigEndian.Uint64(size64Buf[:])
			offset = int64(size64) - 16
		} else if size == 0 {
			return false
		} else {
			offset = int64(size) - 8
		}

		if offset < 0 {
			return false
		}
		if _, err := f.Seek(offset, io.SeekCurrent); err != nil {
			return false
		}
	}
}

// getVideoMetadata uses ffprobe to analyze video and audio streams.
func getVideoMetadata(fullPath string) (VideoMetadata, error) {
	meta := VideoMetadata{}

	ext := strings.ToLower(filepath.Ext(fullPath))
	isMP4Like := ext == ".mp4" || ext == ".m4v" || ext == ".mov"
	if isMP4Like {
		meta.IsFastStart = isMP4FastStart(fullPath)
	}

	cmd := exec.Command("ffprobe",
		"-v", "quiet",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		fullPath,
	)

	out, err := cmd.Output()
	if err != nil {
		// Fallback for basic format detection if ffprobe fails
		meta.NeedsStream = ext == ".mkv" || ext == ".avi" || ext == ".wmv" || ext == ".flv"
		if meta.NeedsStream {
			meta.Recommended = "stream"
		} else {
			meta.Recommended = "direct"
		}
		return meta, nil
	}

	var probeData struct {
		Format struct {
			Duration   string `json:"duration"`
			FormatName string `json:"format_name"`
			BitRate    string `json:"bit_rate"`
		} `json:"format"`
		Streams []struct {
			CodecType string `json:"codec_type"`
			CodecName string `json:"codec_name"`
			Width     int    `json:"width"`
			Height    int    `json:"height"`
		} `json:"streams"`
	}

	if err := json.Unmarshal(out, &probeData); err != nil {
		return meta, err
	}

	if d, err := strconv.ParseFloat(probeData.Format.Duration, 64); err == nil {
		meta.Duration = d
	}
	if br, err := strconv.ParseInt(probeData.Format.BitRate, 10, 64); err == nil {
		meta.Bitrate = br
	}
	meta.FormatName = probeData.Format.FormatName

	for _, s := range probeData.Streams {
		if s.CodecType == "video" && meta.VideoCodec == "" {
			meta.VideoCodec = s.CodecName
			meta.Width = s.Width
			meta.Height = s.Height
		} else if s.CodecType == "audio" && meta.AudioCodec == "" {
			meta.AudioCodec = s.CodecName
		}
	}

	// Determine if browser needs transcoding/remuxing:
	// 1. Container is not MP4/WebM/MOV (e.g. MKV, AVI, FLV, TS)
	// 2. Audio is not AAC/MP3/Opus (e.g. EAC3, AC3, DTS, FLAC)
	// 3. For MP4/MOV, moov atom is at the end (not faststart)
	isBrowserContainer := ext == ".mp4" || ext == ".m4v" || ext == ".webm"
	isBrowserAudio := meta.AudioCodec == "aac" || meta.AudioCodec == "mp3" || meta.AudioCodec == "opus" || meta.AudioCodec == ""
	isBrowserVideo := meta.VideoCodec == "h264" || meta.VideoCodec == "vp8" || meta.VideoCodec == "vp9" || meta.VideoCodec == "av1"

	if !isBrowserContainer || !isBrowserAudio || !isBrowserVideo || (!meta.IsFastStart && isMP4Like) {
		meta.NeedsStream = true
		meta.Recommended = "stream"
	} else {
		meta.NeedsStream = false
		meta.Recommended = "direct"
	}

	return meta, nil
}

// GET /api/fs/video/info?path=<FILE>
func handleVideoInfo(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		writeError(w, r, http.StatusBadRequest, "Path is required")
		return
	}

	fullPath, err := safePath(relPath)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}

	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		writeError(w, r, http.StatusNotFound, "File not found")
		return
	}

	meta, err := getVideoMetadata(fullPath)
	if err != nil {
		serverError(w, r, "Could not read this video's details", err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(meta)
}

// GET /api/fs/video/stream?path=<FILE>&ss=<START_SECONDS>&quality=<auto|original|720p|480p>
func handleVideoStream(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		writeError(w, r, http.StatusBadRequest, "Path is required")
		return
	}

	fullPath, err := safePath(relPath)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}

	fileInfo, err := os.Stat(fullPath)
	if err != nil || fileInfo.IsDir() {
		http.NotFound(w, r)
		return
	}

	ss := r.URL.Query().Get("ss")
	quality := r.URL.Query().Get("quality")
	if quality == "" {
		quality = "auto"
	}

	streamID := fmt.Sprintf("%d-%s", time.Now().UnixNano(), filepath.Base(relPath))
	cleanupStream := GlobalStreamTracker.RegisterStream(streamID, relPath, r.RemoteAddr, quality)
	defer cleanupStream()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Build ffmpeg command args
	args := []string{"-v", "warning"}

	// Seek to timestamp if requested (fast keyframe seek before -i)
	if ss != "" {
		if sec, err := strconv.ParseFloat(ss, 64); err == nil && sec > 0 {
			args = append(args, "-ss", fmt.Sprintf("%.2f", sec))
		}
	}

	args = append(args, "-i", fullPath)
	args = append(args, "-map", "0:v:0", "-map", "0:a:0?")

	// Quality & Transcoding logic
	switch quality {
	case "720p":
		args = append(args,
			"-vf", "scale=-2:min(720\\,ih)",
			"-c:v", "libx264",
			"-preset", "veryfast",
			"-crf", "23",
			"-maxrate", "2500k",
			"-bufsize", "5000k",
			"-c:a", "aac",
			"-b:a", "128k",
			"-ac", "2",
		)
	case "480p":
		args = append(args,
			"-vf", "scale=-2:min(480\\,ih)",
			"-c:v", "libx264",
			"-preset", "veryfast",
			"-crf", "25",
			"-maxrate", "1200k",
			"-bufsize", "2400k",
			"-c:a", "aac",
			"-b:a", "96k",
			"-ac", "2",
		)
	default:
		// "auto" or "original":
		// Probe to see if video stream can be copied directly with 0% CPU!
		meta, probeErr := getVideoMetadata(fullPath)
		if probeErr == nil && meta.VideoCodec == "h264" {
			args = append(args, "-c:v", "copy")
		} else {
			// Incompatible video codec (e.g. HEVC/VC1/MPEG2): encode to H.264 ultrafast
			args = append(args, "-c:v", "libx264", "-preset", "ultrafast", "-crf", "22")
		}

		// Convert audio to stereo AAC for 100% universal browser compatibility
		args = append(args, "-c:a", "aac", "-b:a", "192k", "-ac", "2")
	}

	// Fragmented MP4 flags for instant playback streaming with iOS Safari compatibility
	args = append(args,
		"-movflags", "frag_keyframe+empty_moov+default_base_moof+delay_moov+negative_cts_offsets",
		"-f", "mp4",
		"pipe:1",
	)

	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "Failed to start streaming pipeline")
		return
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		// Players often open a duplicate request and cancel it at once; if the
		// client is already gone this is not a server error.
		if r.Context().Err() != nil {
			return
		}
		serverError(w, r, "Failed to run video transcoder", err)
		return
	}

	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	// Stream stdout to HTTP response writer
	buf := make([]byte, 64*1024) // 64KB buffer for smooth streaming
	_, _ = io.CopyBuffer(w, stdout, buf)

	// Ensure process terminates
	if waitErr := cmd.Wait(); waitErr != nil && ctx.Err() == nil {
		if stderrBuf.Len() > 0 && IsVerboseDebug() {
			LogDebug("VIDEO", "ffmpeg streaming error (%v): %s", waitErr, stderrBuf.String())
		}
	}
}

// Active video optimization tracking
type OptimizeJob struct {
	SrcPath      string    `json:"src_path"`
	DestPath     string    `json:"dest_path"`
	DestFilename string    `json:"dest_filename"`
	Status       string    `json:"status"` // "idle", "converting", "completed", "failed", "exists", "cancelled"
	ProgressPct  float64   `json:"progress"`
	Speed        string    `json:"speed"`
	ETASeconds   int       `json:"eta_seconds"`
	Error        string    `json:"error,omitempty"`
	StartTime    time.Time `json:"start_time,omitempty"`
	Duration     float64   `json:"duration,omitempty"`
	speedFloat   float64   `json:"-"`
	cmd          *exec.Cmd `json:"-"`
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

type OptimizerTracker struct {
	mu   sync.RWMutex
	jobs map[string]*OptimizeJob
}

var GlobalOptimizerTracker = &OptimizerTracker{
	jobs: make(map[string]*OptimizeJob),
}

func normalizeRelPath(p string) string {
	return strings.TrimPrefix(filepath.ToSlash(filepath.Clean("/"+p)), "/")
}

func (ot *OptimizerTracker) GetJob(relPath string) *OptimizeJob {
	ot.mu.RLock()
	defer ot.mu.RUnlock()
	key := normalizeRelPath(relPath)
	if j, ok := ot.jobs[key]; ok {
		copyJob := *j
		return &copyJob
	}
	return nil
}

func (ot *OptimizerTracker) GetAllJobs() []*OptimizeJob {
	ot.mu.RLock()
	defer ot.mu.RUnlock()
	list := make([]*OptimizeJob, 0, len(ot.jobs))
	for _, j := range ot.jobs {
		copyJob := *j
		list = append(list, &copyJob)
	}
	return list
}

func (ot *OptimizerTracker) GetActiveSummaries() []ActiveOptimizeInfo {
	ot.mu.RLock()
	defer ot.mu.RUnlock()
	list := make([]ActiveOptimizeInfo, 0)
	now := time.Now()
	for _, j := range ot.jobs {
		if j.Status == "converting" {
			list = append(list, ActiveOptimizeInfo{
				SrcPath:      j.SrcPath,
				DestFilename: j.DestFilename,
				Status:       j.Status,
				Progress:     j.ProgressPct,
				Speed:        j.Speed,
				ETASeconds:   j.ETASeconds,
				Duration:     now.Sub(j.StartTime).Round(time.Second).String(),
			})
		}
	}
	return list
}

func (ot *OptimizerTracker) RegisterJob(relPath, destRelPath, destFilename string, duration float64, cmd *exec.Cmd) *OptimizeJob {
	ot.mu.Lock()
	defer ot.mu.Unlock()
	key := normalizeRelPath(relPath)
	job := &OptimizeJob{
		SrcPath:      key,
		DestPath:     destRelPath,
		DestFilename: destFilename,
		Status:       "converting",
		ProgressPct:  0,
		Speed:        "starting...",
		ETASeconds:   0,
		StartTime:    time.Now(),
		Duration:     duration,
		cmd:          cmd,
	}
	ot.jobs[key] = job
	return job
}

func (ot *OptimizerTracker) ProcessProgressLine(relPath, key, val string, duration float64) {
	ot.mu.Lock()
	defer ot.mu.Unlock()
	keyNorm := normalizeRelPath(relPath)
	job, ok := ot.jobs[keyNorm]
	if !ok || job.Status != "converting" {
		return
	}

	switch key {
	case "out_time_us":
		if us, err := strconv.ParseInt(val, 10, 64); err == nil && duration > 0 {
			sec := float64(us) / 1e6
			pct := (sec / duration) * 100.0
			if pct > 99.0 {
				pct = 99.0
			}
			job.ProgressPct = math.Round(pct*10) / 10
			if job.speedFloat > 0 && duration > sec {
				job.ETASeconds = int((duration - sec) / job.speedFloat)
			} else {
				elapsed := time.Since(job.StartTime).Seconds()
				if job.ProgressPct > 2 && elapsed > 2 {
					total := elapsed / (job.ProgressPct / 100.0)
					job.ETASeconds = int(total - elapsed)
				}
			}
		}
	case "speed":
		job.Speed = val
		cleanSpeed := strings.TrimSpace(strings.TrimSuffix(val, "x"))
		if sp, err := strconv.ParseFloat(cleanSpeed, 64); err == nil && sp > 0 {
			job.speedFloat = sp
		}
	case "progress":
		if val == "end" {
			job.ProgressPct = 100.0
			job.ETASeconds = 0
			job.Status = "completed"
		}
	}
}

func (ot *OptimizerTracker) CompleteJob(relPath string) {
	ot.mu.Lock()
	defer ot.mu.Unlock()
	key := normalizeRelPath(relPath)
	if job, ok := ot.jobs[key]; ok {
		job.Status = "completed"
		job.ProgressPct = 100.0
		job.ETASeconds = 0
	}
}

func (ot *OptimizerTracker) FailJob(relPath, errMsg string) {
	ot.mu.Lock()
	defer ot.mu.Unlock()
	key := normalizeRelPath(relPath)
	if job, ok := ot.jobs[key]; ok {
		job.Status = "failed"
		job.Error = errMsg
		job.ETASeconds = 0
	}
}

func (ot *OptimizerTracker) CancelJob(relPath string) bool {
	ot.mu.Lock()
	defer ot.mu.Unlock()
	key := normalizeRelPath(relPath)
	job, ok := ot.jobs[key]
	if !ok {
		return false
	}
	if job.Status == "converting" {
		job.Status = "cancelled"
		if job.cmd != nil && job.cmd.Process != nil {
			_ = job.cmd.Process.Kill()
		}
		return true
	}
	return false
}

// POST /api/fs/video/optimize
// Converts or remuxes a video file to web-optimized FastStart MP4 with live progress tracking.
func handleVideoOptimize(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path   string `json:"path"`
		Action string `json:"action,omitempty"`
		Force  bool   `json:"force,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Path == "" {
		writeError(w, r, http.StatusBadRequest, "Valid path is required")
		return
	}

	normPath := normalizeRelPath(req.Path)

	if req.Action == "cancel" {
		cancelled := GlobalOptimizerTracker.CancelJob(normPath)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success":   true,
			"cancelled": cancelled,
			"message":   "Optimization cancelled",
		})
		return
	}

	// 1. Check if already converting in background
	if activeJob := GlobalOptimizerTracker.GetJob(normPath); activeJob != nil && activeJob.Status == "converting" {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success":        true,
			"status":         "converting",
			"already_active": true,
			"message":        "Optimization already in progress",
			"job":            activeJob,
			"target":         activeJob.DestFilename,
			"target_path":    activeJob.DestPath,
			"progress":       activeJob.ProgressPct,
		})
		return
	}

	fullPath, err := safePath(normPath)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}

	fi, err := os.Stat(fullPath)
	if err != nil || fi.IsDir() {
		writeError(w, r, http.StatusNotFound, "File not found")
		return
	}

	dir := filepath.Dir(fullPath)
	base := filepath.Base(fullPath)
	ext := filepath.Ext(base)
	nameWithoutExt := strings.TrimSuffix(base, ext)

	optimizedFilename := fmt.Sprintf("%s_web.mp4", nameWithoutExt)
	destFullPath := filepath.Join(dir, optimizedFilename)
	destRelPath := toRelPath(destFullPath)

	// 2. Check if output file already exists on disk
	if !req.Force {
		if destFi, err := os.Stat(destFullPath); err == nil && destFi.Size() > 0 {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]interface{}{
				"success":        true,
				"status":         "exists",
				"already_exists": true,
				"message":        "Web-optimized video already exists",
				"target":         optimizedFilename,
				"target_path":    destRelPath,
				"progress":       100.0,
			})
			return
		}
	}

	// 3. Probe video metadata for duration and codec
	meta, _ := getVideoMetadata(fullPath)

	args := []string{
		"-progress", "pipe:1",
		"-v", "error",
		"-i", fullPath,
		"-map", "0:v:0",
		"-map", "0:a:0?",
	}

	if meta.VideoCodec == "h264" {
		args = append(args, "-c:v", "copy")
	} else {
		args = append(args, "-c:v", "libx264", "-preset", "veryfast", "-crf", "22")
	}

	args = append(args,
		"-c:a", "aac",
		"-b:a", "192k",
		"-ac", "2",
		"-movflags", "+faststart+negative_cts_offsets",
		"-y",
		destFullPath,
	)

	cmd := exec.Command("ffmpeg", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "Failed to create ffmpeg stdout pipe")
		return
	}

	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		serverError(w, r, "Could not start video conversion", err)
		return
	}

	job := GlobalOptimizerTracker.RegisterJob(normPath, destRelPath, optimizedFilename, meta.Duration, cmd)
	LogInfo("VIDEO", "Started background video optimization: %s -> %s", normPath, destRelPath)

	go func(relPath, dst string, duration float64, cmd *exec.Cmd, stdout io.ReadCloser) {
		defer stdout.Close()
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			parts := strings.SplitN(line, "=", 2)
			if len(parts) == 2 {
				GlobalOptimizerTracker.ProcessProgressLine(relPath, parts[0], parts[1], duration)
			}
		}

		err := cmd.Wait()
		if err != nil {
			curJob := GlobalOptimizerTracker.GetJob(relPath)
			if curJob != nil && curJob.Status == "cancelled" {
				_ = os.Remove(dst)
				LogInfo("VIDEO", "Cancelled video optimization cleaned up: %s", dst)
				return
			}
			_ = os.Remove(dst)
			errMsg := strings.TrimSpace(stderrBuf.String())
			if errMsg == "" {
				errMsg = err.Error()
			}
			// The ffmpeg output contains host paths: log it, show the client a generic message.
			GlobalOptimizerTracker.FailJob(relPath, "Video conversion failed. The file may be damaged or in an unsupported format.")
			LogWarn("VIDEO", "Failed video optimization for %s: %s", relPath, errMsg)
			return
		}

		setFileCreatedAttr(dst, time.Now().UnixMilli())
		GlobalOptimizerTracker.CompleteJob(relPath)
		LogInfo("VIDEO", "Successfully created web-optimized video %s", dst)
	}(normPath, destFullPath, meta.Duration, cmd, stdout)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success":     true,
		"status":      "converting",
		"message":     "Optimization started in background",
		"target":      optimizedFilename,
		"target_path": destRelPath,
		"progress":    0.0,
		"job":         job,
	})
}

// GET /api/fs/video/optimize?path=<path>
func handleVideoOptimizeStatus(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		jobs := GlobalOptimizerTracker.GetAllJobs()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"jobs": jobs,
		})
		return
	}

	normPath := normalizeRelPath(relPath)

	// 1. Check in-memory tracker
	if job := GlobalOptimizerTracker.GetJob(normPath); job != nil {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(job)
		return
	}

	// 2. Check if already exists on disk
	fullPath, err := safePath(normPath)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}

	dir := filepath.Dir(fullPath)
	base := filepath.Base(fullPath)
	ext := filepath.Ext(base)
	nameWithoutExt := strings.TrimSuffix(base, ext)

	optimizedFilename := fmt.Sprintf("%s_web.mp4", nameWithoutExt)
	destFullPath := filepath.Join(dir, optimizedFilename)
	destRelPath := toRelPath(destFullPath)

	if destFi, err := os.Stat(destFullPath); err == nil && destFi.Size() > 0 {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"src_path":       normPath,
			"dest_path":      destRelPath,
			"dest_filename":  optimizedFilename,
			"status":         "exists",
			"already_exists": true,
			"progress":       100.0,
		})
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"src_path":       normPath,
		"dest_path":      destRelPath,
		"dest_filename":  optimizedFilename,
		"status":         "idle",
		"already_exists": false,
		"progress":       0.0,
	})
}

// DELETE /api/fs/video/optimize?path=<path>
func handleVideoOptimizeCancel(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		writeError(w, r, http.StatusBadRequest, "Path is required")
		return
	}

	normPath := normalizeRelPath(relPath)
	cancelled := GlobalOptimizerTracker.CancelJob(normPath)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success":   true,
		"cancelled": cancelled,
		"message":   "Optimization cancelled",
	})
}
