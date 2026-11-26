package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func roomSession(t *testing.T, mgr *HLSManager, root, key string, idleFor time.Duration, room func() int64) *hlsSession {
	t.Helper()
	dir := filepath.Join(root, key)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return &hlsSession{
		mgr:        mgr,
		key:        key,
		relPath:    normalizeRelPath("/" + key + ".mkv"),
		cacheDir:   dir,
		room:       room,
		lastAccess: time.Now().Add(-idleFor),
	}
}

func writeSegments(t *testing.T, dir string, n int) {
	t.Helper()
	for i := range n {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("seg_%05d.ts", i)), []byte("ts"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMakeRoomRemovesIdleSessionsOldestFirst(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	var removed atomic.Int64
	room := func() int64 { return removed.Load() * hlsCacheHeadroom / 2 }

	m := NewHLSManager(HLSOptions{})
	t.Cleanup(m.Close)

	keep := roomSession(t, m, root, "keep", 0, room)
	oldest := roomSession(t, m, root, "oldest", time.Hour, room)
	older := roomSession(t, m, root, "older", 10*time.Minute, room)
	newer := roomSession(t, m, root, "newer", 2*time.Minute, room)
	watched := roomSession(t, m, root, "watched", time.Second, room)
	for _, s := range []*hlsSession{keep, oldest, older, newer, watched} {
		m.sessions[s.key] = s
	}

	countRemoved := func() {
		var n int64
		for _, k := range []string{"oldest", "older", "newer", "watched"} {
			if _, err := os.Stat(filepath.Join(root, k)); os.IsNotExist(err) {
				n++
			}
		}
		removed.Store(n)
	}
	keep.room = func() int64 { countRemoved(); return room() }

	m.makeRoom(keep, 0)
	for _, k := range []string{"oldest", "older"} {
		if _, ok := m.sessions[k]; ok {
			t.Errorf("idle session %s was kept", k)
		}
	}
	for _, k := range []string{"keep", "newer", "watched"} {
		if _, ok := m.sessions[k]; !ok {
			t.Errorf("session %s was removed although the room was already enough", k)
		}
	}
}

func TestMakeRoomTrimsOwnOldSegmentsLast(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	m := NewHLSManager(HLSOptions{})
	t.Cleanup(m.Close)

	keep := roomSession(t, m, root, "keep", 0, func() int64 { return 0 })
	writeSegments(t, keep.cacheDir, 30)
	m.makeRoom(keep, 25)
	for i := range 30 {
		_, err := os.Stat(keep.segmentPath(i))
		if gone := os.IsNotExist(err); gone != (i < 25-hlsKeepBehind) {
			t.Errorf("segment %d: removed = %v", i, gone)
		}
	}
}

func TestNoBatchStartsWithoutRoom(t *testing.T) {
	t.Parallel()
	m := NewHLSManager(HLSOptions{})
	t.Cleanup(m.Close)
	s := roomSession(t, m, t.TempDir(), "v", 0, func() int64 { return hlsCacheHeadroom - 1 })
	s.mu.Lock()
	err := s.startFFmpegLocked(0, "192.0.2.1")
	s.mu.Unlock()
	if !errors.Is(err, ErrCacheNoRoom) || !s.noRoom || s.running {
		t.Fatalf("start without room: %v noRoom=%v running=%v", err, s.noRoom, s.running)
	}
}

func TestWatchRoomStopsABatchWhenTheDiskRunsLow(t *testing.T) {
	t.Parallel()
	m := NewHLSManager(HLSOptions{RoomCheckEvery: time.Millisecond})
	t.Cleanup(m.Close)

	var left atomic.Int64
	left.Store(hlsCacheHeadroom)
	polled := make(chan struct{}, 1)
	s := roomSession(t, m, t.TempDir(), "v", 0, func() int64 {
		v := left.Load()
		if v > 0 {
			select {
			case polled <- struct{}{}:
			default:
			}
		}
		return v
	})
	ctx, cancel := context.WithCancel(context.Background())
	var cancelled atomic.Bool
	done := make(chan struct{})
	s.mu.Lock()
	s.running, s.doneCh = true, done
	s.cancel = func() { cancelled.Store(true); cancel() }
	s.mu.Unlock()

	finished := make(chan struct{})
	go func() { s.watchRoom(ctx, done); close(finished) }()

	// Synchronize on an actual room poll rather than sleeping.
	select {
	case <-polled:
	case <-time.After(2 * time.Second):
		t.Fatal("watcher never polled room")
	}
	if cancelled.Load() {
		t.Fatal("stopped while there was room")
	}

	left.Store(0)
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("the watcher did not stop the batch")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !cancelled.Load() || !s.noRoom || s.running {
		t.Fatalf("after the disk ran low: cancelled=%v noRoom=%v running=%v", cancelled.Load(), s.noRoom, s.running)
	}
}

func TestEnsureSegmentWithoutRoomDoesNotBlameTheEncoder(t *testing.T) {
	t.Parallel()
	m := NewHLSManager(HLSOptions{})
	t.Cleanup(m.Close)
	s := roomSession(t, m, t.TempDir(), "v", 0, func() int64 { return 0 })
	s.hwDevice.ID, s.hwDevice.Name = "amd-igpu", "AMD iGPU"
	_, err := s.ensureSegment(context.Background(), 3, "192.0.2.1")
	if !errors.Is(err, ErrCacheNoRoom) {
		t.Fatalf("ensureSegment: %v", err)
	}
	if s.hwDevice.ID != "amd-igpu" {
		t.Errorf("the encoder was switched to %s", s.hwDevice.ID)
	}
}

func TestRenderHLSPlaylistAndManagerClose(t *testing.T) {
	t.Parallel()
	pl := RenderHLSPlaylist("/movies/clip.mkv", NormalizeHLSQuality("720P"), 10.0)
	if !strings.Contains(pl, "#EXTM3U") || !strings.Contains(pl, "quality=720p&seg=0") || !strings.Contains(pl, "#EXT-X-ENDLIST") {
		t.Fatalf("unexpected playlist:\n%s", pl)
	}
	if NormalizeHLSQuality("bogus") != "original" {
		t.Fatal("unknown quality must normalize to original")
	}

	m := NewHLSManager(HLSOptions{})
	m.startJanitor()
	dir := t.TempDir()
	s := roomSession(t, m, dir, "active", 0, nil)
	m.sessions[s.key] = s
	if stopped := m.StopPath("/active.mkv"); stopped != 1 {
		t.Fatalf("StopPath = %d, want 1", stopped)
	}
	m.Close()
	m.Close() // idempotent
}

func TestBuildHLSFFmpegArgsAndDurations(t *testing.T) {
	t.Parallel()
	for _, enc := range []string{"nvenc", "vaapi", "qsv", "cpu"} {
		for _, qual := range []string{"original", "720p", "480p"} {
			args := buildHLSFFmpegArgs("/v.mkv", "/tmp/c", qual, Device{Encoder: enc}, 2, 8.0, 80.0)
			joined := strings.Join(args, " ")
			if !strings.Contains(joined, "-start_number 2") || !strings.Contains(joined, "-f hls") {
				t.Fatalf("unexpected args (%s/%s): %s", enc, qual, joined)
			}
		}
	}
	if durs := computeHLSSegmentDurations(0); len(durs) != 1 || durs[0] != hlsSegmentSeconds {
		t.Fatalf("zero duration = %v", durs)
	}
	if durs := computeHLSSegmentDurations(2.0); len(durs) != 1 || durs[0] != 2.0 {
		t.Fatalf("short duration = %v", durs)
	}
	if durs := computeHLSSegmentDurations(8.1); len(durs) != 2 || durs[1] < 4.05 {
		t.Fatalf("folded tiny tail = %v", durs)
	}
	if durs := computeHLSSegmentDurations(9.0); len(durs) != 3 || durs[2] != 1.0 {
		t.Fatalf("normal tail = %v", durs)
	}
}
