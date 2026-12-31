package media

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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

// PreparePlaylist initializes or reuses an HLS session, pre-warms segment 0,
// and returns the VOD M3U8 playlist text.
func (m *HLSManager) PreparePlaylist(
	cacheRoot, relPath, fullPath, quality, hwAccelConfig, clientIP string,
	info os.FileInfo,
	meta VideoMetadata,
	room func() int64,
) (string, error) {
	sess, err := m.getOrCreateSession(cacheRoot, relPath, fullPath, quality, hwAccelConfig, info, room)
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
	if errors.Is(startErr, ErrCacheNoRoom) || errors.Is(startErr, ErrNoEncoder) {
		return "", startErr
	}

	return RenderHLSPlaylist(relPath, quality, meta.Duration), nil
}

// EnsureSegment ensures segment seg is ready on disk and returns its file path.
func (m *HLSManager) EnsureSegment(
	ctx context.Context,
	cacheRoot, relPath, fullPath, quality, hwAccelConfig, clientIP string,
	seg int,
	info os.FileInfo,
	_ VideoMetadata,
	room func() int64,
) (string, error) {
	sess, err := m.getOrCreateSession(cacheRoot, relPath, fullPath, quality, hwAccelConfig, info, room)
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

func (m *HLSManager) getOrCreateSession(
	cacheRoot, relPath, fullPath, quality, hwAccelConfig string,
	info os.FileInfo,
	room func() int64,
) (*hlsSession, error) {
	m.startJanitor()

	normRel := normalizeRelPath(relPath)
	rawKey := fmt.Sprintf("%s|%d|%d|%s", fullPath, info.ModTime().UnixNano(), info.Size(), quality)
	sum := sha256.Sum256([]byte(rawKey))
	key := fmt.Sprintf("%x", sum[:12])

	if existing, err := m.lookupSession(key); err != nil || existing != nil {
		return existing, err
	}

	// Probe hardware devices and create cache directory OUTSIDE m.mu so other
	// HLS requests are never blocked during initial GPU probing.
	available := m.devices.Detect()
	res, chain := BuildFallbackChain(hwAccelConfig, available)
	if res.Fallback {
		m.emitWarn("Video transcoding fallback for %s: %s", normRel, res.FallbackReason)
	}

	sessionDir := filepath.Join(cacheRoot, "hls", key)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		m.emitError(err, "Failed to create HLS cache directory for %s", normRel)
		return nil, fmt.Errorf("creating HLS cache directory: %w", err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errors.New("HLS manager is closed")
	}
	if existing, ok := m.sessions[key]; ok {
		existing.touchAccess()
		return existing, nil
	}

	sess := &hlsSession{
		mgr:           m,
		key:           key,
		relPath:       normRel,
		fullPath:      fullPath,
		quality:       quality,
		cacheDir:      sessionDir,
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

func (m *HLSManager) lookupSession(key string) (*hlsSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errors.New("HLS manager is closed")
	}
	if existing, ok := m.sessions[key]; ok {
		existing.touchAccess()
		return existing, nil
	}
	return nil, nil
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

func normalizeRelPath(p string) string {
	return strings.TrimPrefix(filepath.ToSlash(filepath.Clean("/"+p)), "/")
}
