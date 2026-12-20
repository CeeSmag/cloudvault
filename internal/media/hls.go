package media

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	hlsSegmentSeconds  = 4.0
	hlsTargetDuration  = 6
	hlsBatchSegments   = 20 // 80 seconds per ffmpeg batch to bound CPU & disk usage
	hlsSessionIdleTTL  = 5 * time.Minute
	hlsSegmentWaitMax  = 25 * time.Second
	hlsSegmentPollStep = 40 * time.Millisecond
	hlsJanitorInterval = 30 * time.Second

	// Video segments live under .cache, which does not count toward the
	// storage limit but must never eat into the disk reserve.
	hlsCacheHeadroom = 256 << 20 // free room above the reserve needed to start a batch
	hlsRoomIdle      = 30 * time.Second
	hlsKeepBehind    = 10 // segments kept behind the one asked for when room is short
	hlsRoomCheck     = 2 * time.Second
)

// ErrCacheNoRoom reports that the disk is down to its reserve so no video can
// be prepared; the HTTP layer translates this to 507 insufficient_storage.
var ErrCacheNoRoom = errors.New("not enough free disk space to prepare the video")

// HLSOptions configures an HLSManager constructed with NewHLSManager.
type HLSOptions struct {
	Devices        *DeviceDetector
	RegisterStream func(id, path, clientIP, quality string) func()
	LogWarn        func(format string, args ...any)
	LogError       func(err error, format string, args ...any)
	LogDebug       func(format string, args ...any)
	RoomCheckEvery time.Duration
}

// HLSManager owns active on-demand HLS transcoding sessions and their janitor
// lifecycle. Call Close during server shutdown to stop the janitor and every
// running FFmpeg process cleanly.
type HLSManager struct {
	devices        *DeviceDetector
	registerStream func(id, path, clientIP, quality string) func()
	logWarn        func(format string, args ...any)
	logError       func(err error, format string, args ...any)
	logDebug       func(format string, args ...any)
	roomCheckEvery time.Duration

	mu          sync.Mutex
	sessions    map[string]*hlsSession
	closed      bool
	janitorOnce sync.Once
	cancel      context.CancelFunc
	ctx         context.Context
	wg          sync.WaitGroup
}

// NewHLSManager creates a lifecycle-managed HLS session manager.
func NewHLSManager(opts HLSOptions) *HLSManager {
	devices := opts.Devices
	if devices == nil {
		devices = NewDeviceDetector()
	}
	roomCheck := opts.RoomCheckEvery
	if roomCheck <= 0 {
		roomCheck = hlsRoomCheck
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &HLSManager{
		devices:        devices,
		registerStream: opts.RegisterStream,
		logWarn:        opts.LogWarn,
		logError:       opts.LogError,
		logDebug:       opts.LogDebug,
		roomCheckEvery: roomCheck,
		sessions:       make(map[string]*hlsSession),
		ctx:            ctx,
		cancel:         cancel,
	}
}

// Close stops the janitor goroutine, terminates all active FFmpeg processes,
// deletes temporary session cache directories, and waits for goroutines to exit.
func (m *HLSManager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	active := make([]*hlsSession, 0, len(m.sessions))
	for k, sess := range m.sessions {
		active = append(active, sess)
		delete(m.sessions, k)
	}
	m.mu.Unlock()

	m.cancel()
	for _, sess := range active {
		sess.stopAndRemove()
	}
	m.wg.Wait()
}

func (m *HLSManager) startJanitor() {
	m.janitorOnce.Do(func() {
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			ticker := time.NewTicker(hlsJanitorInterval)
			defer ticker.Stop()
			for {
				select {
				case <-m.ctx.Done():
					return
				case <-ticker.C:
					m.reapIdleSessions()
				}
			}
		}()
	})
}

func (m *HLSManager) reapIdleSessions() {
	now := time.Now()
	var expired []*hlsSession

	ttl := hlsSessionIdleTTL
	m.mu.Lock()
	for _, sess := range m.sessions {
		if sess.room != nil && sess.room() < hlsCacheHeadroom {
			ttl = hlsRoomIdle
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
	if len(expired) > 0 && m.logDebug != nil {
		m.logDebug("Reaped %d idle HLS session(s)", len(expired))
	}
}

type hlsSession struct {
	mgr           *HLSManager
	mu            sync.Mutex
	key           string
	relPath       string
	fullPath      string
	quality       string
	cacheDir      string
	meta          VideoMetadata
	hwDevice      Device
	fallbackChain []Device
	cmd           *exec.Cmd
	cancel        context.CancelFunc
	cleanupDiag   func()
	startSeg      int
	endSeg        int
	running       bool
	lastAccess    time.Time
	doneCh        chan struct{}
	lastErr       string
	room          func() int64
	noRoom        bool
}

// NormalizeHLSQuality returns "720p", "480p", or "original".
func NormalizeHLSQuality(q string) string {
	switch strings.ToLower(strings.TrimSpace(q)) {
	case "720p":
		return "720p"
	case "480p":
		return "480p"
	default:
		return "original"
	}
}

// PreparePlaylist initializes or reuses an HLS session, pre-warms segment 0,
// and returns the VOD M3U8 playlist text.
func (m *HLSManager) PreparePlaylist(
	cacheRoot, relPath, fullPath, quality, hwAccelConfig, clientIP string,
	info os.FileInfo,
	meta VideoMetadata,
	room func() int64,
) (string, error) {
	sess, err := m.getOrCreateSession(cacheRoot, relPath, fullPath, quality, hwAccelConfig, info, meta, room)
	if err != nil {
		return "", err
	}

	m.makeRoom(sess, 0)
	sess.mu.Lock()
	var startErr error
	if !sess.running && !sess.hasSegmentFile(0) {
		startErr = sess.startFFmpegLocked(0, clientIP)
	}
	sess.mu.Unlock()
	if errors.Is(startErr, ErrCacheNoRoom) {
		return "", ErrCacheNoRoom
	}

	return RenderHLSPlaylist(relPath, quality, meta.Duration), nil
}

// EnsureSegment ensures segment seg is ready on disk and returns its file path.
func (m *HLSManager) EnsureSegment(
	ctx context.Context,
	cacheRoot, relPath, fullPath, quality, hwAccelConfig, clientIP string,
	seg int,
	info os.FileInfo,
	meta VideoMetadata,
	room func() int64,
) (string, error) {
	sess, err := m.getOrCreateSession(cacheRoot, relPath, fullPath, quality, hwAccelConfig, info, meta, room)
	if err != nil {
		return "", err
	}
	return sess.ensureSegment(ctx, seg, clientIP)
}

// StopPath stops and removes all active HLS sessions for relPath.
func (m *HLSManager) StopPath(relPath string) int {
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

// RenderHLSPlaylist formats the VOD M3U8 playlist referencing /api/fs/video/hls/segment.
func RenderHLSPlaylist(relPath, quality string, duration float64) string {
	segDurations := computeHLSSegmentDurations(duration)

	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	b.WriteString("#EXT-X-VERSION:3\n")
	fmt.Fprintf(&b, "#EXT-X-TARGETDURATION:%d\n", hlsTargetDuration)
	b.WriteString("#EXT-X-MEDIA-SEQUENCE:0\n")
	b.WriteString("#EXT-X-PLAYLIST-TYPE:VOD\n")

	escPath := url.QueryEscape(relPath)
	escQuality := url.QueryEscape(quality)
	for i, dur := range segDurations {
		fmt.Fprintf(&b, "#EXTINF:%.6f,\n", dur)
		fmt.Fprintf(&b, "/api/fs/video/hls/segment?path=%s&quality=%s&seg=%d\n", escPath, escQuality, i)
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	return b.String()
}

func (m *HLSManager) getOrCreateSession(
	cacheRoot, relPath, fullPath, quality, hwAccelConfig string,
	info os.FileInfo,
	meta VideoMetadata,
	room func() int64,
) (*hlsSession, error) {
	m.startJanitor()

	normRel := normalizeRelPath(relPath)
	rawKey := fmt.Sprintf("%s|%d|%d|%s", fullPath, info.ModTime().UnixNano(), info.Size(), quality)
	sum := sha256.Sum256([]byte(rawKey))
	key := fmt.Sprintf("%x", sum[:12])

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, errors.New("HLS manager is closed")
	}
	if existing, ok := m.sessions[key]; ok {
		existing.mu.Lock()
		existing.lastAccess = time.Now()
		existing.mu.Unlock()
		m.mu.Unlock()
		return existing, nil
	}
	m.mu.Unlock()

	// Probe hardware devices and create cache directory OUTSIDE m.mu so other
	// HLS requests are never blocked during initial GPU probing.
	available := m.devices.Detect()
	res, chain := BuildFallbackChain(hwAccelConfig, available)
	if res.Fallback {
		m.emitWarn("Video transcoding fallback for %s: %s", normRel, res.FallbackReason)
	}

	sessionDir := filepath.Join(cacheRoot, "hls", key)
	if err := os.MkdirAll(sessionDir, 0755); err != nil {
		m.emitError(err, "Failed to create HLS cache directory for %s", normRel)
		return nil, fmt.Errorf("creating HLS cache directory: %w", err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errors.New("HLS manager is closed")
	}
	if existing, ok := m.sessions[key]; ok {
		existing.mu.Lock()
		existing.lastAccess = time.Now()
		existing.mu.Unlock()
		return existing, nil
	}

	sess := &hlsSession{
		mgr:           m,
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

func (m *HLSManager) emitWarn(format string, args ...any) {
	if m != nil && m.logWarn != nil {
		m.logWarn(format, args...)
	}
}

func (m *HLSManager) emitError(err error, format string, args ...any) {
	if m != nil && m.logError != nil {
		m.logError(err, format, args...)
	}
}

func (m *HLSManager) emitDebug(format string, args ...any) {
	if m != nil && m.logDebug != nil {
		m.logDebug(format, args...)
	}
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
		_ = s.cmd.Process.Kill() // best effort: process may already have exited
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
		_ = os.RemoveAll(dir) // best effort cache cleanup
	}
}

func (s *hlsSession) startFFmpegLocked(startSeg int, clientIP string) error {
	s.stopLocked()

	if s.room != nil && s.room() < hlsCacheHeadroom {
		s.noRoom = true
		return ErrCacheNoRoom
	}
	s.noRoom = false

	if err := os.MkdirAll(s.cacheDir, 0755); err != nil {
		s.mgr.emitError(err, "Failed to ensure HLS cache directory for %s", s.relPath)
		return fmt.Errorf("ensuring HLS cache dir: %w", err)
	}

	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		s.mgr.emitError(err, "Video transcoding failed for %s: ffmpeg executable not found in PATH", s.relPath)
		return fmt.Errorf("%w: %w", ErrFFmpegUnavailable, err)
	}

	startTime := float64(startSeg) * hlsSegmentSeconds
	batchDuration := float64(hlsBatchSegments) * hlsSegmentSeconds
	endSeg := startSeg + hlsBatchSegments - 1

	parentCtx := context.Background()
	if s.mgr != nil && s.mgr.ctx != nil {
		parentCtx = s.mgr.ctx
	}
	releaseSlot, err := AcquireTranscodeSlot(parentCtx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parentCtx)
	args := buildHLSFFmpegArgs(s.fullPath, s.cacheDir, s.quality, s.hwDevice, startSeg, startTime, batchDuration)

	cmd := exec.CommandContext(ctx, bin, args...)
	stderrBuf := NewCappedBuffer(16 << 10)
	cmd.Stderr = stderrBuf

	if s.mgr != nil {
		s.mgr.mu.Lock()
		if s.mgr.closed {
			s.mgr.mu.Unlock()
			cancel()
			releaseSlot()
			return errors.New("HLS manager is closed")
		}
		s.mgr.wg.Add(2)
		s.mgr.mu.Unlock()
	}

	if err := cmd.Start(); err != nil {
		cancel()
		releaseSlot()
		if s.mgr != nil {
			s.mgr.wg.Add(-2)
		}
		s.mgr.emitError(err, "Failed to start ffmpeg HLS process for %s (encoder: %s)", s.relPath, s.hwDevice.Name)
		return fmt.Errorf("starting ffmpeg HLS process: %w", err)
	}

	var cleanupDiag func()
	if s.mgr != nil && s.mgr.registerStream != nil {
		streamID := fmt.Sprintf("hls-%s-%d", s.key[:min(8, len(s.key))], startSeg)
		qualityLabel := fmt.Sprintf("hls:%s:%s (%s)", s.quality, s.hwDevice.Name, s.hwDevice.Encoder)
		cleanupDiag = s.mgr.registerStream(streamID, s.relPath, clientIP, qualityLabel)
	}

	doneCh := make(chan struct{})
	s.cmd = cmd
	s.cancel = cancel
	s.cleanupDiag = cleanupDiag
	s.startSeg = startSeg
	s.endSeg = endSeg
	s.running = true
	s.doneCh = doneCh
	s.lastErr = ""

	go func() {
		if s.mgr != nil {
			defer s.mgr.wg.Done()
		}
		s.watchRoom(ctx, doneCh)
	}()

	go func(c *exec.Cmd, done chan struct{}, cleanup func()) {
		defer releaseSlot()
		if s.mgr != nil {
			defer s.mgr.wg.Done()
		}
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
				s.mgr.emitDebug("HLS ffmpeg exited (%v): %s", waitErr, s.lastErr)
			}
		} else if cleanup != nil {
			cleanup()
		}
		s.mu.Unlock()
		close(done)
	}(cmd, doneCh, cleanupDiag)

	return nil
}

func buildHLSFFmpegArgs(fullPath, cacheDir, quality string, dev Device, startSeg int, startTime, batchDuration float64) []string {
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "warning", "-protocol_whitelist", "file"}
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

	scaleExpr, maxRate, bufSize, audioBitrate, crf := hlsQualityProfile(quality)
	args = append(args, hlsEncoderArgs(dev.Encoder, scaleExpr, maxRate, bufSize, crf)...)

	keyExpr := fmt.Sprintf("expr:gte(t,n_forced*%.0f)", hlsSegmentSeconds)
	return append(args,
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
}

func hlsQualityProfile(quality string) (scaleExpr, maxRate, bufSize, audioBitrate, crf string) {
	switch quality {
	case "720p":
		return "scale=-2:min(720\\,ih):force_divisible_by=2", "2500k", "5000k", "128k", "23"
	case "480p":
		return "scale=-2:min(480\\,ih):force_divisible_by=2", "1200k", "2400k", "96k", "25"
	default:
		return "scale=-2:min(1080\\,ih):force_divisible_by=2", "6000k", "12000k", "160k", "21"
	}
}

func hlsEncoderArgs(encoder, scaleExpr, maxRate, bufSize, crf string) []string {
	switch encoder {
	case "nvenc":
		return []string{
			"-vf", scaleExpr + ",format=yuv420p",
			"-c:v", "h264_nvenc", "-preset", "p2",
			"-maxrate", maxRate, "-bufsize", bufSize,
		}
	case "vaapi":
		return []string{
			"-vf", scaleExpr + ",format=nv12,hwupload",
			"-c:v", "h264_vaapi",
			"-maxrate", maxRate, "-bufsize", bufSize,
		}
	case "qsv":
		return []string{
			"-vf", scaleExpr + ",format=nv12",
			"-c:v", "h264_qsv", "-preset", "veryfast",
			"-maxrate", maxRate, "-bufsize", bufSize,
		}
	default:
		return []string{
			"-vf", scaleExpr,
			"-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast",
			"-crf", crf, "-maxrate", maxRate, "-bufsize", bufSize, "-sc_threshold", "0",
		}
	}
}

func (s *hlsSession) advanceFallbackDeviceLocked() (Device, bool) {
	for i, d := range s.fallbackChain {
		if d.ID == s.hwDevice.ID && i+1 < len(s.fallbackChain) {
			next := s.fallbackChain[i+1]
			s.hwDevice = next
			return next, true
		}
	}
	if s.hwDevice.ID != "cpu" {
		cpuDev := CPUDevice()
		s.hwDevice = cpuDev
		return cpuDev, true
	}
	return s.hwDevice, false
}

func (s *hlsSession) ensureSegment(ctx context.Context, seg int, clientIP string) (string, error) {
	segFile := s.segmentPath(seg)
	if s.hasSegmentFile(seg) {
		s.mu.Lock()
		s.lastAccess = time.Now()
		s.mu.Unlock()
		return segFile, nil
	}

	const maxAttempts = 3
	for range maxAttempts {
		if s.mgr != nil {
			s.mgr.makeRoom(s, seg)
		}
		doneCh, devUsed, ready, err := s.ensureBatchStarted(seg, clientIP)
		if err != nil {
			return "", err
		}
		if ready {
			return segFile, nil
		}

		produced, waitErr := s.waitForSegment(ctx, seg, doneCh, devUsed)
		if waitErr != nil {
			return "", waitErr
		}
		if produced {
			return segFile, nil
		}
		retry, fallbackErr := s.handleSegmentFailure(seg, devUsed)
		if fallbackErr != nil {
			return "", fallbackErr
		}
		if retry {
			continue
		}
		if seg > 0 && s.hasSegmentFile(seg-1) {
			return s.segmentPath(seg - 1), nil
		}
		break
	}
	return "", fmt.Errorf("failed to generate HLS segment %d", seg)
}

func (s *hlsSession) ensureBatchStarted(seg int, clientIP string) (chan struct{}, Device, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastAccess = time.Now()
	if s.hasSegmentFile(seg) {
		return nil, s.hwDevice, true, nil
	}
	needRestart := !s.running || seg < s.startSeg || seg > s.endSeg
	if !needRestart && seg > s.startSeg {
		hasRecent := s.hasSegmentFile(seg-1) || s.hasSegmentFile(seg-2) || (seg-s.startSeg <= 2)
		if !hasRecent {
			needRestart = true
		}
	}
	if needRestart {
		if err := s.startFFmpegLocked(seg, clientIP); err != nil {
			return nil, Device{}, false, err
		}
	}
	return s.doneCh, s.hwDevice, false, nil
}

func (s *hlsSession) waitForSegment(ctx context.Context, seg int, doneCh <-chan struct{}, devUsed Device) (bool, error) {
	waitCtx, cancel := context.WithTimeout(ctx, hlsSegmentWaitMax)
	defer cancel()
	ticker := time.NewTicker(hlsSegmentPollStep)
	defer ticker.Stop()

	for {
		select {
		case <-waitCtx.Done():
			if ctx.Err() == nil {
				s.mgr.emitError(waitCtx.Err(), "Timed out waiting for HLS segment %d on %s (encoder: %s)", seg, s.relPath, devUsed.Name)
			}
			return false, waitCtx.Err()
		case <-doneCh:
			return s.hasSegmentFile(seg), nil
		case <-ticker.C:
			if s.hasSegmentFile(seg) {
				return true, nil
			}
		}
	}
}

func (s *hlsSession) handleSegmentFailure(seg int, devUsed Device) (bool, error) {
	s.mu.Lock()
	if s.noRoom {
		s.mu.Unlock()
		return false, ErrCacheNoRoom
	}
	lastErr := s.lastErr
	if nextDev, ok := s.advanceFallbackDeviceLocked(); ok {
		s.mu.Unlock()
		if lastErr != "" {
			s.mgr.emitWarn("Hardware encoder %s (%s) failed on %s (%s); falling back to %s", devUsed.Name, devUsed.Encoder, s.relPath, lastErr, nextDev.Name)
		} else {
			s.mgr.emitWarn("Hardware encoder %s (%s) failed on %s; falling back to %s", devUsed.Name, devUsed.Encoder, s.relPath, nextDev.Name)
		}
		return true, nil
	}
	s.mu.Unlock()

	var cause error
	if lastErr != "" {
		cause = errors.New(lastErr)
	}
	s.mgr.emitError(cause, "Video transcoding failed to generate segment %d for %s (encoder: %s)", seg, s.relPath, devUsed.Name)
	return false, nil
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
	for i := range fullCount {
		segments[i] = hlsSegmentSeconds
	}
	if rem >= 0.3 {
		segments = append(segments, rem)
	} else if rem > 0 {
		segments[len(segments)-1] += rem
	}
	return segments
}

func (m *HLSManager) makeRoom(keep *hlsSession, seg int) {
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

func (s *hlsSession) trimBefore(seg int) {
	entries, err := os.ReadDir(s.cacheDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		var n int
		if _, err := fmt.Sscanf(e.Name(), "seg_%05d.ts", &n); err == nil && n < seg {
			_ = os.Remove(filepath.Join(s.cacheDir, e.Name())) // best effort trim
		}
	}
}

func (s *hlsSession) watchRoom(ctx context.Context, done chan struct{}) {
	if s.room == nil {
		return
	}
	interval := hlsRoomCheck
	if s.mgr != nil && s.mgr.roomCheckEvery > 0 {
		interval = s.mgr.roomCheckEvery
	}
	ticker := time.NewTicker(interval)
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
				s.mgr.emitWarn("Stopped preparing %s: the disk is down to its reserve", s.relPath)
			}
			s.mu.Unlock()
			return
		}
	}
}

func normalizeRelPath(p string) string {
	return strings.TrimPrefix(filepath.ToSlash(filepath.Clean("/"+p)), "/")
}
