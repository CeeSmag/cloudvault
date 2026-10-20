package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"cloudvault/internal/auth"
	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
)

const (
	hlsSegmentSeconds  = 4.0
	hlsTargetDuration  = 6
	hlsBatchSegments   = 20 // 80 seconds per ffmpeg batch to bound CPU & disk usage
	hlsSessionIdleTTL  = 5 * time.Minute
	hlsSegmentWaitMax  = 25 * time.Second
	hlsSegmentPollStep = 40 * time.Millisecond

	// Video segments live under .cache, which does not count toward the
	// storage limit but must never eat into the disk reserve.
	hlsCacheHeadroom = 256 << 20 // free room above the reserve needed to start a batch
	hlsRoomIdle      = 30 * time.Second
	hlsKeepBehind    = 10 // segments kept behind the one asked for when room is short
)

// errCacheNoRoom: the disk is down to its reserve, so no video can be
// prepared; the client gets 507 insufficient_storage.
var errCacheNoRoom = errors.New("not enough free disk space to prepare the video")

// hlsRoomCheck is how often a running batch looks at the free disk space.
var hlsRoomCheck = 2 * time.Second

type hlsSession struct {
	mu            sync.Mutex
	key           string
	relPath       string
	fullPath      string
	quality       string
	cacheDir      string
	meta          storage.VideoMetadata
	hwDevice      storage.TranscodeDevice
	fallbackChain []storage.TranscodeDevice
	cmd           *exec.Cmd
	cancel        context.CancelFunc
	cleanupDiag   func()
	startSeg      int
	endSeg        int
	running       bool
	lastAccess    time.Time
	doneCh        chan struct{}
	lastErr       string
	// room is the free disk space above the reserve (Storage.CacheRoom).
	room func() int64
	// noRoom: the last batch was stopped because the disk ran low, which is
	// not an encoder failure.
	noRoom bool
}

type hlsManager struct {
	mu          sync.Mutex
	sessions    map[string]*hlsSession
	janitorOnce sync.Once
}

var globalHLSManager = &hlsManager{
	sessions: make(map[string]*hlsSession),
}

func (m *hlsManager) startJanitor() {
	m.janitorOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				m.reapIdleSessions()
			}
		}()
	})
}

func (m *hlsManager) reapIdleSessions() {
	now := time.Now()
	var expired []*hlsSession

	ttl := hlsSessionIdleTTL
	m.mu.Lock()
	for _, sess := range m.sessions {
		if sess.room != nil && sess.room() < hlsCacheHeadroom {
			ttl = hlsRoomIdle // the disk is low: give back idle sessions sooner
		}
		break
	}
	for k, sess := range m.sessions {
		sess.mu.Lock()
		idle := now.Sub(sess.lastAccess)
		sess.mu.Unlock()
		if idle > ttl {
			delete(m.sessions, k)
			expired = append(expired, sess)
		}
	}
	m.mu.Unlock()

	for _, sess := range expired {
		sess.stopAndRemove()
	}
}

func buildSessionFallbackChain(hwAccelConfig string, available []storage.TranscodeDevice) (storage.TranscodeResolution, []storage.TranscodeDevice) {
	res := storage.ResolveTranscodeDeviceFromList(hwAccelConfig, available)
	if res.Mode == "auto" {
		chain := make([]storage.TranscodeDevice, 0, len(available))
		for i, d := range available {
			if i == 0 || d.ID != chain[len(chain)-1].ID {
				chain = append(chain, d)
			}
		}
		if len(chain) == 0 {
			chain = []storage.TranscodeDevice{res.Device}
		}
		return res, chain
	}

	chain := []storage.TranscodeDevice{res.Device}
	if res.Device.ID != "cpu" {
		for _, d := range available {
			if d.ID == "cpu" {
				chain = append(chain, d)
				break
			}
		}
	}
	return res, chain
}

func (m *hlsManager) getOrCreateSession(
	cacheRoot, relPath, fullPath, quality, hwAccelConfig string,
	info os.FileInfo,
	meta storage.VideoMetadata,
	room func() int64,
) (*hlsSession, error) {
	m.startJanitor()

	normRel := normalizeRelPath(relPath)
	rawKey := fmt.Sprintf("%s|%d|%d|%s", fullPath, info.ModTime().UnixNano(), info.Size(), quality)
	sum := sha256.Sum256([]byte(rawKey))
	key := fmt.Sprintf("%x", sum[:12])

	m.mu.Lock()
	defer m.mu.Unlock()

	if existing, ok := m.sessions[key]; ok {
		existing.mu.Lock()
		existing.lastAccess = time.Now()
		existing.mu.Unlock()
		return existing, nil
	}

	sessionDir := filepath.Join(cacheRoot, "hls", key)
	if err := os.MkdirAll(sessionDir, 0755); err != nil {
		diag.LogError("VIDEO", err, "Failed to create HLS cache directory for %s", normRel)
		return nil, fmt.Errorf("failed to create HLS cache directory: %w", err)
	}

	available := storage.DetectAvailableTranscodeDevices()
	res, chain := buildSessionFallbackChain(hwAccelConfig, available)
	if res.Fallback {
		diag.LogWarn("VIDEO", "Video transcoding fallback for %s: %s", normRel, res.FallbackReason)
	}

	sess := &hlsSession{
		key:           key,
		relPath:       normRel,
		fullPath:      fullPath,
		quality:       quality,
		cacheDir:      sessionDir,
		meta:          meta,
		hwDevice:      res.Device,
		fallbackChain: chain,
		startSeg:      -1,
		endSeg:        -1,
		lastAccess:    time.Now(),
		room:          room,
	}
	m.sessions[key] = sess
	return sess, nil
}

func (m *hlsManager) stopByRelPath(relPath string) int {
	norm := normalizeRelPath(relPath)
	var matches []*hlsSession

	m.mu.Lock()
	for k, sess := range m.sessions {
		if sess.relPath == norm {
			delete(m.sessions, k)
			matches = append(matches, sess)
		}
	}
	m.mu.Unlock()

	for _, sess := range matches {
		sess.stopAndRemove()
	}
	return len(matches)
}

func (s *hlsSession) segmentPath(seg int) string {
	return filepath.Join(s.cacheDir, fmt.Sprintf("seg_%05d.ts", seg))
}

func (s *hlsSession) hasSegmentFile(seg int) bool {
	st, err := os.Stat(s.segmentPath(seg))
	return err == nil && st.Size() > 0
}

func (s *hlsSession) stopLocked() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	if s.cleanupDiag != nil {
		s.cleanupDiag()
		s.cleanupDiag = nil
	}
	s.running = false
}

func (s *hlsSession) stopAndRemove() {
	s.mu.Lock()
	s.stopLocked()
	dir := s.cacheDir
	s.mu.Unlock()

	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}

func (s *hlsSession) startFFmpegLocked(startSeg int, clientIP string) error {
	s.stopLocked()

	// A batch needs room on the disk above the reserve. makeRoom has
	// already tried to free some; without it nothing is started.
	if s.room != nil && s.room() < hlsCacheHeadroom {
		s.noRoom = true
		return errCacheNoRoom
	}
	s.noRoom = false

	if err := os.MkdirAll(s.cacheDir, 0755); err != nil {
		diag.LogError("VIDEO", err, "Failed to ensure HLS cache directory for %s", s.relPath)
		return fmt.Errorf("failed to ensure HLS cache dir: %w", err)
	}

	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		diag.LogError("VIDEO", err, "Video transcoding failed for %s: ffmpeg executable not found in PATH", s.relPath)
		return fmt.Errorf("ffmpeg executable not found: %w", err)
	}

	startTime := float64(startSeg) * hlsSegmentSeconds
	batchDuration := float64(hlsBatchSegments) * hlsSegmentSeconds
	endSeg := startSeg + hlsBatchSegments - 1

	ctx, cancel := context.WithCancel(context.Background())
	args := buildHLSFFmpegArgs(s.fullPath, s.cacheDir, s.quality, s.hwDevice, startSeg, startTime, batchDuration)

	cmd := exec.CommandContext(ctx, bin, args...)
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		cancel()
		diag.LogError("VIDEO", err, "Failed to start ffmpeg HLS process for %s (encoder: %s)", s.relPath, s.hwDevice.Name)
		return fmt.Errorf("failed to start ffmpeg HLS process: %w", err)
	}

	streamID := fmt.Sprintf("hls-%s-%d", s.key[:8], startSeg)
	qualityLabel := fmt.Sprintf("hls:%s:%s (%s)", s.quality, s.hwDevice.Name, s.hwDevice.Encoder)
	cleanupDiag := diag.GlobalStreamTracker.RegisterStream(streamID, s.relPath, clientIP, qualityLabel)

	doneCh := make(chan struct{})
	s.cmd = cmd
	s.cancel = cancel
	s.cleanupDiag = cleanupDiag
	s.startSeg = startSeg
	s.endSeg = endSeg
	s.running = true
	s.doneCh = doneCh
	s.lastErr = ""
	go s.watchRoom(ctx, doneCh)

	go func(c *exec.Cmd, done chan struct{}, cleanup func()) {
		waitErr := c.Wait()
		s.mu.Lock()
		if s.doneCh == done {
			s.running = false
			if s.cleanupDiag != nil {
				s.cleanupDiag()
				s.cleanupDiag = nil
			}
			if waitErr != nil && ctx.Err() == nil {
				s.lastErr = strings.TrimSpace(stderrBuf.String())
				if s.lastErr == "" {
					s.lastErr = waitErr.Error()
				}
				if diag.IsVerboseDebug() {
					diag.LogDebug("VIDEO", "HLS ffmpeg exited (%v): %s", waitErr, s.lastErr)
				}
			}
		} else if cleanup != nil {
			cleanup()
		}
		s.mu.Unlock()
		close(done)
	}(cmd, doneCh, cleanupDiag)

	return nil
}

func buildHLSFFmpegArgs(fullPath, cacheDir, quality string, dev storage.TranscodeDevice, startSeg int, startTime, batchDuration float64) []string {
	args := []string{
		"-nostdin",
		"-hide_banner",
		"-loglevel", "warning",
	}

	if dev.Encoder == "vaapi" {
		renderNode := dev.RenderNode
		if renderNode == "" {
			renderNode = "/dev/dri/renderD128"
		}
		args = append(args, "-vaapi_device", renderNode)
	}

	if startTime > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", startTime))
	}

	args = append(args,
		"-i", "file:"+fullPath,
		"-t", fmt.Sprintf("%.3f", batchDuration),
		"-map", "0:v:0",
		"-map", "0:a:0?",
	)

	var scaleExpr string
	var maxRate, bufSize, audioBitrate string
	var crf string

	switch quality {
	case "720p":
		scaleExpr = "scale=-2:min(720\\,ih):force_divisible_by=2"
		maxRate = "2500k"
		bufSize = "5000k"
		audioBitrate = "128k"
		crf = "23"
	case "480p":
		scaleExpr = "scale=-2:min(480\\,ih):force_divisible_by=2"
		maxRate = "1200k"
		bufSize = "2400k"
		audioBitrate = "96k"
		crf = "25"
	default:
		scaleExpr = "scale=-2:min(1080\\,ih):force_divisible_by=2"
		maxRate = "6000k"
		bufSize = "12000k"
		audioBitrate = "160k"
		crf = "21"
	}

	switch dev.Encoder {
	case "nvenc":
		args = append(args,
			"-vf", scaleExpr+",format=yuv420p",
			"-c:v", "h264_nvenc",
			"-preset", "p2",
			"-maxrate", maxRate,
			"-bufsize", bufSize,
		)
	case "vaapi":
		args = append(args,
			"-vf", scaleExpr+",format=nv12,hwupload",
			"-c:v", "h264_vaapi",
			"-maxrate", maxRate,
			"-bufsize", bufSize,
		)
	case "qsv":
		args = append(args,
			"-vf", scaleExpr+",format=nv12",
			"-c:v", "h264_qsv",
			"-preset", "veryfast",
			"-maxrate", maxRate,
			"-bufsize", bufSize,
		)
	default:
		args = append(args,
			"-vf", scaleExpr,
			"-c:v", "libx264",
			"-pix_fmt", "yuv420p",
			"-preset", "ultrafast",
			"-crf", crf,
			"-maxrate", maxRate,
			"-bufsize", bufSize,
			"-sc_threshold", "0",
		)
	}

	keyExpr := fmt.Sprintf("expr:gte(t,n_forced*%.0f)", hlsSegmentSeconds)
	args = append(args,
		"-force_key_frames:0", keyExpr,
		"-c:a", "aac",
		"-b:a", audioBitrate,
		"-ac", "2",
		"-output_ts_offset", fmt.Sprintf("%.3f", startTime),
		"-muxdelay", "0",
		"-muxpreload", "0",
		"-f", "hls",
		"-hls_time", fmt.Sprintf("%.0f", hlsSegmentSeconds),
		"-hls_list_size", "0",
		"-start_number", strconv.Itoa(startSeg),
		"-hls_flags", "temp_file",
		"-hls_segment_filename", filepath.Join(cacheDir, "seg_%05d.ts"),
		filepath.Join(cacheDir, fmt.Sprintf("live_%05d.m3u8", startSeg)),
	)

	return args
}

// advanceFallbackDeviceLocked moves s.hwDevice to the next device in s.fallbackChain
// (e.g. dGPU -> iGPU -> CPU) and returns true if a fallback device was available.
func (s *hlsSession) advanceFallbackDeviceLocked() (storage.TranscodeDevice, bool) {
	for i, d := range s.fallbackChain {
		if d.ID == s.hwDevice.ID && i+1 < len(s.fallbackChain) {
			next := s.fallbackChain[i+1]
			s.hwDevice = next
			return next, true
		}
	}
	if s.hwDevice.ID != "cpu" {
		cpuDev := storage.ResolveTranscodeDeviceFromList("cpu", nil).Device
		s.hwDevice = cpuDev
		return cpuDev, true
	}
	return s.hwDevice, false
}

// ensureSegment waits for seg_NNNNN.ts to be generated on disk, starting or
// restarting the session's FFmpeg process if needed (including on seek or GPU fallback).
func (s *hlsSession) ensureSegment(ctx context.Context, seg int, clientIP string) (string, error) {
	segFile := s.segmentPath(seg)
	if s.hasSegmentFile(seg) {
		s.mu.Lock()
		s.lastAccess = time.Now()
		s.mu.Unlock()
		return segFile, nil
	}

	maxAttempts := 3
	for attempt := 0; attempt < maxAttempts; attempt++ {
		globalHLSManager.makeRoom(s, seg)
		s.mu.Lock()
		s.lastAccess = time.Now()

		if s.hasSegmentFile(seg) {
			s.mu.Unlock()
			return segFile, nil
		}

		// Determine if the active ffmpeg process is already on track to produce `seg`.
		needRestart := !s.running || seg < s.startSeg || seg > s.endSeg
		if !needRestart && seg > s.startSeg {
			// Check if any of the preceding 3 segments exist; if none do and seg > startSeg+2,
			// the user jumped ahead inside the batch window before ffmpeg got there.
			hasRecent := s.hasSegmentFile(seg-1) || s.hasSegmentFile(seg-2) || (seg-s.startSeg <= 2)
			if !hasRecent {
				needRestart = true
			}
		}

		if needRestart {
			if err := s.startFFmpegLocked(seg, clientIP); err != nil {
				s.mu.Unlock()
				return "", err
			}
		}

		doneCh := s.doneCh
		devUsed := s.hwDevice
		s.mu.Unlock()

		waitCtx, cancel := context.WithTimeout(ctx, hlsSegmentWaitMax)
		ticker := time.NewTicker(hlsSegmentPollStep)
		produced := false
		processExited := false

		for !produced && !processExited {
			select {
			case <-waitCtx.Done():
				ticker.Stop()
				cancel()
				if ctx.Err() == nil {
					diag.LogError("VIDEO", waitCtx.Err(), "Timed out waiting for HLS segment %d on %s (encoder: %s)", seg, s.relPath, devUsed.Name)
				}
				return "", waitCtx.Err()
			case <-doneCh:
				processExited = true
				if s.hasSegmentFile(seg) {
					produced = true
				}
			case <-ticker.C:
				if s.hasSegmentFile(seg) {
					produced = true
				}
			}
		}
		ticker.Stop()
		cancel()

		if produced {
			return segFile, nil
		}

		// Near the very end of the file, keyframe rounding may have placed the final
		// frames into the preceding segment.
		if seg > 0 && s.hasSegmentFile(seg-1) {
			return s.segmentPath(seg - 1), nil
		}

		// If a hardware encoder failed to produce the segment, fall back along the chain (dGPU -> iGPU -> CPU).
		s.mu.Lock()
		if s.noRoom {
			// Stopped because the disk ran low: no encoder is to blame.
			s.mu.Unlock()
			return "", errCacheNoRoom
		}
		lastErr := s.lastErr
		if nextDev, ok := s.advanceFallbackDeviceLocked(); ok {
			if lastErr != "" {
				diag.LogWarn("VIDEO", "Hardware encoder %s (%s) failed on %s (%s); falling back to %s", devUsed.Name, devUsed.Encoder, s.relPath, lastErr, nextDev.Name)
			} else {
				diag.LogWarn("VIDEO", "Hardware encoder %s (%s) failed on %s; falling back to %s", devUsed.Name, devUsed.Encoder, s.relPath, nextDev.Name)
			}
			s.mu.Unlock()
			continue
		}
		s.mu.Unlock()

		var cause error
		if lastErr != "" {
			cause = fmt.Errorf("%s", lastErr)
		}
		diag.LogError("VIDEO", cause, "Video transcoding failed to generate segment %d for %s (encoder: %s)", seg, s.relPath, devUsed.Name)
		break
	}

	return "", fmt.Errorf("failed to generate HLS segment %d", seg)
}

func computeHLSSegmentDurations(totalDuration float64) []float64 {
	if totalDuration <= 0 {
		return []float64{hlsSegmentSeconds}
	}
	fullCount := int(math.Floor(totalDuration / hlsSegmentSeconds))
	rem := totalDuration - float64(fullCount)*hlsSegmentSeconds

	if fullCount == 0 {
		return []float64{math.Max(0.5, totalDuration)}
	}

	segments := make([]float64, fullCount)
	for i := 0; i < fullCount; i++ {
		segments[i] = hlsSegmentSeconds
	}

	// Fold tiny sub-0.3s tail remainders into the final segment so ffmpeg never
	// attempts to seek to the last 0.1s of a file where 0 video frames remain.
	if rem >= 0.3 {
		segments = append(segments, rem)
	} else if rem > 0 {
		segments[len(segments)-1] += rem
	}
	return segments
}

func (s *Server) handleHLSPlaylist(w http.ResponseWriter, r *http.Request) {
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
		WriteErrorCode(w, r, http.StatusNotFound, "File not found", "not_found")
		return
	}

	quality := normalizeHLSQuality(r.URL.Query().Get("quality"))
	meta, err := storage.GetVideoMetadata(fullPath)
	if err != nil {
		diag.LogError("VIDEO", err, "Failed to read video metadata for HLS playlist: %s", relPath)
		ServerError(w, r, "Could not read video details for streaming", err)
		return
	}

	cacheRoot := filepath.Join(s.storage.RootDir(), ".cache")
	cfg := s.config()
	sess, err := globalHLSManager.getOrCreateSession(cacheRoot, relPath, fullPath, quality, cfg.HardwareAccel, info, meta, s.storage.CacheRoom)
	if err != nil {
		ServerError(w, r, "Could not initialize video stream session", err)
		return
	}

	// Pre-start segment 0 generation in the background so it is already encoding
	// when the mobile browser requests seg=0 moments after parsing the playlist.
	clientIP := auth.ClientIP(r)
	globalHLSManager.makeRoom(sess, 0)
	sess.mu.Lock()
	if !sess.running && !sess.hasSegmentFile(0) {
		err = sess.startFFmpegLocked(0, clientIP)
	}
	sess.mu.Unlock()
	if errors.Is(err, errCacheNoRoom) {
		writeVideoNoRoom(w, r, relPath)
		return
	}

	segDurations := computeHLSSegmentDurations(meta.Duration)

	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	b.WriteString("#EXT-X-VERSION:3\n")
	b.WriteString(fmt.Sprintf("#EXT-X-TARGETDURATION:%d\n", hlsTargetDuration))
	b.WriteString("#EXT-X-MEDIA-SEQUENCE:0\n")
	b.WriteString("#EXT-X-PLAYLIST-TYPE:VOD\n")

	escPath := url.QueryEscape(relPath)
	escQuality := url.QueryEscape(quality)
	for i, dur := range segDurations {
		b.WriteString(fmt.Sprintf("#EXTINF:%.6f,\n", dur))
		b.WriteString(fmt.Sprintf("/api/fs/video/hls/segment?path=%s&quality=%s&seg=%d\n", escPath, escQuality, i))
	}
	b.WriteString("#EXT-X-ENDLIST\n")

	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte(b.String()))
}

func (s *Server) handleHLSSegment(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		WriteError(w, r, http.StatusBadRequest, "Path is required")
		return
	}

	segStr := r.URL.Query().Get("seg")
	seg, err := strconv.Atoi(segStr)
	if err != nil || seg < 0 {
		WriteError(w, r, http.StatusBadRequest, "Valid segment index is required")
		return
	}

	fullPath, err := s.storage.SafePath(relPath)
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}

	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		WriteErrorCode(w, r, http.StatusNotFound, "File not found", "not_found")
		return
	}

	quality := normalizeHLSQuality(r.URL.Query().Get("quality"))
	meta, _ := storage.GetVideoMetadata(fullPath)
	cacheRoot := filepath.Join(s.storage.RootDir(), ".cache")
	cfg := s.config()

	sess, err := globalHLSManager.getOrCreateSession(cacheRoot, relPath, fullPath, quality, cfg.HardwareAccel, info, meta, s.storage.CacheRoom)
	if err != nil {
		ServerError(w, r, "Could not access video stream session", err)
		return
	}

	segFile, err := sess.ensureSegment(r.Context(), seg, auth.ClientIP(r))
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		if errors.Is(err, errCacheNoRoom) {
			writeVideoNoRoom(w, r, relPath)
			return
		}
		WriteError(w, r, http.StatusInternalServerError, "Failed to generate video segment")
		return
	}

	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, segFile)
}

func (s *Server) handleHLSStop(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		WriteError(w, r, http.StatusBadRequest, "Path is required")
		return
	}

	stopped := globalHLSManager.stopByRelPath(relPath)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": true,
		"stopped": stopped,
	})
}

func (s *Server) handleVideoSubtitles(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		WriteError(w, r, http.StatusBadRequest, "Path is required")
		return
	}

	trackStr := r.URL.Query().Get("track")
	trackIdx := 0
	if trackStr != "" {
		parsed, err := strconv.Atoi(trackStr)
		if err != nil || parsed < 0 {
			WriteError(w, r, http.StatusBadRequest, "Invalid subtitle track index")
			return
		}
		trackIdx = parsed
	}

	fullPath, err := s.storage.SafePath(relPath)
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}

	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		WriteErrorCode(w, r, http.StatusNotFound, "File not found", "not_found")
		return
	}

	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		diag.LogWarn("VIDEO", "Subtitle extraction unavailable for %s: ffmpeg not found in PATH", relPath)
		WriteError(w, r, http.StatusNotFound, "Subtitle extractor unavailable")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin,
		"-nostdin",
		"-hide_banner",
		"-loglevel", "error",
		"-i", "file:"+fullPath,
		"-map", fmt.Sprintf("0:s:%d", trackIdx),
		"-f", "webvtt",
		"pipe:1",
	)

	out, err := cmd.Output()
	if err != nil {
		if r.Context().Err() == nil {
			diag.LogWarn("VIDEO", "Failed to extract subtitle track %d from %s: %v", trackIdx, relPath, err)
		}
		WriteError(w, r, http.StatusNotFound, "Subtitle track could not be extracted")
		return
	}

	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(out)
}

func normalizeHLSQuality(q string) string {
	switch strings.ToLower(strings.TrimSpace(q)) {
	case "720p":
		return "720p"
	case "480p":
		return "480p"
	default:
		return "original"
	}
}

// writeVideoNoRoom answers a video that cannot be prepared because the disk
// is down to its reserve.
func writeVideoNoRoom(w http.ResponseWriter, r *http.Request, relPath string) {
	diag.LogWarn("VIDEO", "Not enough free disk space to prepare %s for streaming", relPath)
	WriteErrorCode(w, r, http.StatusInsufficientStorage, "Not enough free disk space on the server to prepare this video", "insufficient_storage")
}

// makeRoom frees disk space for keep's next batch when the disk is close to
// its reserve, cheapest first: sessions nobody watched for a while (oldest
// first), then keep's own segments well behind the one asked for.
func (m *hlsManager) makeRoom(keep *hlsSession, seg int) {
	if keep.room == nil || keep.room() >= hlsCacheHeadroom {
		return
	}
	type idleSession struct {
		key  string
		sess *hlsSession
		last time.Time
	}
	var idle []idleSession
	m.mu.Lock()
	for k, sess := range m.sessions {
		if sess == keep {
			continue
		}
		sess.mu.Lock()
		last := sess.lastAccess
		sess.mu.Unlock()
		if time.Since(last) > hlsRoomIdle {
			idle = append(idle, idleSession{k, sess, last})
		}
	}
	m.mu.Unlock()
	sort.Slice(idle, func(i, j int) bool { return idle[i].last.Before(idle[j].last) })
	for _, it := range idle {
		if keep.room() >= hlsCacheHeadroom {
			return
		}
		m.mu.Lock()
		if m.sessions[it.key] == it.sess {
			delete(m.sessions, it.key)
		}
		m.mu.Unlock()
		it.sess.stopAndRemove()
	}
	if keep.room() < hlsCacheHeadroom {
		keep.trimBefore(seg - hlsKeepBehind)
	}
}

// trimBefore deletes the session's segments before seg; seeking back to them
// prepares them again.
func (s *hlsSession) trimBefore(seg int) {
	entries, err := os.ReadDir(s.cacheDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		var n int
		if _, err := fmt.Sscanf(e.Name(), "seg_%05d.ts", &n); err == nil && n < seg {
			_ = os.Remove(filepath.Join(s.cacheDir, e.Name()))
		}
	}
}

// watchRoom stops a running batch when the disk is down to its reserve. The
// segments made so far stay; the next request answers 507 until there is
// room again.
func (s *hlsSession) watchRoom(ctx context.Context, done chan struct{}) {
	if s.room == nil {
		return
	}
	ticker := time.NewTicker(hlsRoomCheck)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-ticker.C:
			if s.room() > 0 {
				continue
			}
			s.mu.Lock()
			if s.doneCh == done {
				s.noRoom = true
				s.stopLocked()
				diag.LogWarn("VIDEO", "Stopped preparing %s: the disk is down to its reserve", s.relPath)
			}
			s.mu.Unlock()
			return
		}
	}
}
