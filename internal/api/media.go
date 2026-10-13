package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
)

func (s *Server) handleThumbnail(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		WriteError(w, r, http.StatusBadRequest, "path parameter required")
		return
	}

	fullPath, err := s.storage.SafePath(relPath)
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}

	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}

	ext := strings.ToLower(filepath.Ext(fullPath))
	kind := storage.ThumbKindFor(ext)
	if kind == storage.ThumbNone {
		if ext == ".svg" {
			// Vector images are already small; the browser draws them in <img>
			http.Redirect(w, r, "/api/fs/raw?path="+url.QueryEscape(relPath), http.StatusTemporaryRedirect)
			return
		}
		WriteError(w, r, http.StatusNotFound, "No preview for this file type")
		return
	}

	cacheDir := filepath.Join(s.storage.RootDir(), ".cache", "thumbnails")
	_ = os.MkdirAll(cacheDir, 0755)

	thumbFile, noneFile := storage.ThumbnailCachePaths(cacheDir, fullPath, info)

	// Check if already cached
	if thumbInfo, err := os.Stat(thumbFile); err == nil && thumbInfo.Size() > 0 {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, thumbFile)
		return
	}
	// A previous attempt found nothing to show
	if _, err := os.Stat(noneFile); err == nil {
		WriteError(w, r, http.StatusNotFound, "No preview available")
		return
	}

	if kind != storage.ThumbImage {
		s.serveExternalThumb(w, r, kind, fullPath, thumbFile, noneFile)
		return
	}

	// Open original image
	file, err := os.Open(fullPath)
	if err != nil {
		WriteError(w, r, http.StatusInternalServerError, "Failed to open image")
		return
	}
	defer file.Close()

	// Guard against decompression bombs by checking image dimensions first
	cfg, _, configErr := image.DecodeConfig(file)
	if configErr == nil {
		// Enforce maximum dimension limit of 25 megapixels (e.g. 5000x5000)
		if int64(cfg.Width)*int64(cfg.Height) > 25_000_000 || cfg.Width > 8000 || cfg.Height > 8000 {
			if storage.GenerateExternalThumb(r.Context(), storage.ThumbImage, fullPath, thumbFile) == nil {
				w.Header().Set("Cache-Control", "public, max-age=86400")
				http.ServeFile(w, r, thumbFile)
				return
			}
			w.Header().Set("Cache-Control", "public, max-age=86400")
			http.ServeFile(w, r, fullPath)
			return
		}
	}

	// Rewind file pointer after DecodeConfig
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		WriteError(w, r, http.StatusInternalServerError, "Failed to inspect image")
		return
	}

	// Decode image
	var img image.Image
	switch ext {
	case ".jpg", ".jpeg":
		img, err = jpeg.Decode(file)
	case ".png":
		img, err = png.Decode(file)
	case ".gif":
		img, err = gif.Decode(file)
	default:
		img, _, err = image.Decode(file)
	}

	if err != nil {
		// Formats Go cannot decode (WebP, BMP, AVIF, HEIC, TIFF...): try external generator
		if storage.GenerateExternalThumb(r.Context(), storage.ThumbImage, fullPath, thumbFile) == nil {
			w.Header().Set("Cache-Control", "public, max-age=86400")
			http.ServeFile(w, r, thumbFile)
			return
		}
		// Fallback: serve original file
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, fullPath)
		return
	}

	// Downsample to max 256x256 using smooth box filtering
	thumb := storage.ResizeImage(img, 256, 256)

	// Save to temporary cache file then atomically rename to avoid race conditions
	tmpThumb := thumbFile + ".tmp." + strconv.Itoa(os.Getpid())
	out, err := os.Create(tmpThumb)
	if err != nil {
		w.Header().Set("Content-Type", "image/jpeg")
		_ = jpeg.Encode(w, thumb, &jpeg.Options{Quality: 85})
		return
	}
	err = jpeg.Encode(out, thumb, &jpeg.Options{Quality: 85})
	_ = out.Close()
	if err != nil {
		_ = os.Remove(tmpThumb)
		w.Header().Set("Content-Type", "image/jpeg")
		_ = jpeg.Encode(w, thumb, &jpeg.Options{Quality: 85})
		return
	}

	_ = os.Rename(tmpThumb, thumbFile)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, thumbFile)
}

func (s *Server) serveExternalThumb(w http.ResponseWriter, r *http.Request, kind storage.ThumbKind, fullPath, thumbFile, noneFile string) {
	err := storage.GenerateExternalThumb(r.Context(), kind, fullPath, thumbFile)
	if err == nil {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, thumbFile)
		return
	}
	if r.Context().Err() != nil {
		return
	}
	if errors.Is(err, storage.ErrNoThumb) {
		_ = os.WriteFile(noneFile, nil, 0644)
	}
	WriteError(w, r, http.StatusNotFound, "No preview available")
}

func (s *Server) handleVideoInfo(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		WriteError(w, r, http.StatusBadRequest, "Path is required")
		return
	}

	fullPath, err := s.storage.SafePath(relPath)
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}

	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		WriteError(w, r, http.StatusNotFound, "File not found")
		return
	}

	meta, err := storage.GetVideoMetadata(fullPath)
	if err != nil {
		ServerError(w, r, "Could not read this video's details", err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(meta)
}

func (s *Server) handleVideoStream(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		WriteError(w, r, http.StatusBadRequest, "Path is required")
		return
	}

	fullPath, err := s.storage.SafePath(relPath)
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid path")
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
	cleanupStream := diag.GlobalStreamTracker.RegisterStream(streamID, relPath, r.RemoteAddr, quality)
	defer cleanupStream()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	args := []string{"-v", "warning"}

	if ss != "" {
		if sec, err := strconv.ParseFloat(ss, 64); err == nil && sec > 0 {
			args = append(args, "-ss", fmt.Sprintf("%.2f", sec))
		}
	}

	args = append(args, "-i", fullPath)
	args = append(args, "-map", "0:v:0", "-map", "0:a:0?")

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
		meta, probeErr := storage.GetVideoMetadata(fullPath)
		if probeErr == nil && meta.VideoCodec == "h264" {
			args = append(args, "-c:v", "copy")
		} else {
			args = append(args, "-c:v", "libx264", "-preset", "ultrafast", "-crf", "22")
		}
		args = append(args, "-c:a", "aac", "-b:a", "192k", "-ac", "2")
	}

	args = append(args,
		"-movflags", "frag_keyframe+empty_moov+default_base_moof+delay_moov+negative_cts_offsets",
		"-f", "mp4",
		"pipe:1",
	)

	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		WriteError(w, r, http.StatusInternalServerError, "Failed to start streaming pipeline")
		return
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		if r.Context().Err() != nil {
			return
		}
		ServerError(w, r, "Failed to run video transcoder", err)
		return
	}

	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	buf := make([]byte, 64*1024)
	_, _ = io.CopyBuffer(w, stdout, buf)

	if waitErr := cmd.Wait(); waitErr != nil && ctx.Err() == nil {
		if stderrBuf.Len() > 0 && diag.IsVerboseDebug() {
			diag.LogDebug("VIDEO", "ffmpeg streaming error (%v): %s", waitErr, stderrBuf.String())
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

func (s *Server) handleVideoOptimize(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path   string `json:"path"`
		Action string `json:"action,omitempty"`
		Force  bool   `json:"force,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Path == "" {
		WriteError(w, r, http.StatusBadRequest, "Valid path is required")
		return
	}

	normPath := normalizeRelPath(req.Path)

	if req.Action == "cancel" {
		cancelled := GlobalOptimizerTracker.CancelJob(normPath)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success":   true,
			"cancelled": cancelled,
			"message":   "Optimization cancelled",
		})
		return
	}

	if activeJob := GlobalOptimizerTracker.GetJob(normPath); activeJob != nil && activeJob.Status == "converting" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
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

	fullPath, err := s.storage.SafePath(normPath)
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}

	fi, err := os.Stat(fullPath)
	if err != nil || fi.IsDir() {
		WriteError(w, r, http.StatusNotFound, "File not found")
		return
	}

	dir := filepath.Dir(fullPath)
	base := filepath.Base(fullPath)
	ext := filepath.Ext(base)
	nameWithoutExt := strings.TrimSuffix(base, ext)

	optimizedFilename := fmt.Sprintf("%s_web.mp4", nameWithoutExt)
	destFullPath := filepath.Join(dir, optimizedFilename)
	destRelPath := s.storage.ToRelPath(destFullPath)

	if !req.Force {
		if destFi, err := os.Stat(destFullPath); err == nil && destFi.Size() > 0 {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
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

	meta, _ := storage.GetVideoMetadata(fullPath)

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
		WriteError(w, r, http.StatusInternalServerError, "Failed to create ffmpeg stdout pipe")
		return
	}

	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		ServerError(w, r, "Could not start video conversion", err)
		return
	}

	job := GlobalOptimizerTracker.RegisterJob(normPath, destRelPath, optimizedFilename, meta.Duration, cmd)
	diag.LogInfo("VIDEO", "Started background video optimization: %s -> %s", normPath, destRelPath)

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
				diag.LogInfo("VIDEO", "Cancelled video optimization cleaned up: %s", dst)
				return
			}
			_ = os.Remove(dst)
			errMsg := strings.TrimSpace(stderrBuf.String())
			if errMsg == "" {
				errMsg = err.Error()
			}
			GlobalOptimizerTracker.FailJob(relPath, "Video conversion failed. The file may be damaged or in an unsupported format.")
			diag.LogWarn("VIDEO", "Failed video optimization for %s: %s", relPath, errMsg)
			return
		}

		storage.SetFileCreatedAttr(dst, time.Now().UnixMilli())
		GlobalOptimizerTracker.CompleteJob(relPath)
		diag.LogInfo("VIDEO", "Successfully created web-optimized video %s", dst)
	}(normPath, destFullPath, meta.Duration, cmd, stdout)

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success":     true,
		"status":      "converting",
		"message":     "Optimization started in background",
		"target":      optimizedFilename,
		"target_path": destRelPath,
		"progress":    0.0,
		"job":         job,
	})
}

func (s *Server) handleVideoOptimizeStatus(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		jobs := GlobalOptimizerTracker.GetAllJobs()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jobs": jobs,
		})
		return
	}

	normPath := normalizeRelPath(relPath)

	if job := GlobalOptimizerTracker.GetJob(normPath); job != nil {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(job)
		return
	}

	fullPath, err := s.storage.SafePath(normPath)
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}

	dir := filepath.Dir(fullPath)
	base := filepath.Base(fullPath)
	ext := filepath.Ext(base)
	nameWithoutExt := strings.TrimSuffix(base, ext)

	optimizedFilename := fmt.Sprintf("%s_web.mp4", nameWithoutExt)
	destFullPath := filepath.Join(dir, optimizedFilename)
	destRelPath := s.storage.ToRelPath(destFullPath)

	if destFi, err := os.Stat(destFullPath); err == nil && destFi.Size() > 0 {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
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
	_ = json.NewEncoder(w).Encode(map[string]any{
		"src_path":       normPath,
		"dest_path":      destRelPath,
		"dest_filename":  optimizedFilename,
		"status":         "idle",
		"already_exists": false,
		"progress":       0.0,
	})
}

func (s *Server) handleVideoOptimizeCancel(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		WriteError(w, r, http.StatusBadRequest, "Path is required")
		return
	}

	normPath := normalizeRelPath(relPath)
	cancelled := GlobalOptimizerTracker.CancelJob(normPath)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success":   true,
		"cancelled": cancelled,
		"message":   "Optimization cancelled",
	})
}
