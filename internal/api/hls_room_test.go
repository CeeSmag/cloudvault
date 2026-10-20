package api

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// roomSession is a session with its own cache folder; room says how much
// free space the disk has above its reserve.
func roomSession(t *testing.T, root, key string, idleFor time.Duration, room func() int64) *hlsSession {
	t.Helper()
	dir := filepath.Join(root, key)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	return &hlsSession{key: key, relPath: "/" + key + ".mkv", cacheDir: dir, room: room, lastAccess: time.Now().Add(-idleFor)}
}

func writeSegments(t *testing.T, dir string, n int) {
	t.Helper()
	for i := range n {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("seg_%05d.ts", i)), []byte("ts"), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMakeRoomRemovesIdleSessionsOldestFirst(t *testing.T) {
	root := t.TempDir()
	// Every session folder that is gone gives back half the headroom.
	var removed atomic.Int64
	room := func() int64 { return removed.Load() * hlsCacheHeadroom / 2 }
	m := &hlsManager{sessions: map[string]*hlsSession{}}
	keep := roomSession(t, root, "keep", 0, room)
	oldest := roomSession(t, root, "oldest", time.Hour, room)
	older := roomSession(t, root, "older", 10*time.Minute, room)
	newer := roomSession(t, root, "newer", 2*time.Minute, room)
	watched := roomSession(t, root, "watched", time.Second, room) // in use: never taken
	for _, s := range []*hlsSession{keep, oldest, older, newer, watched} {
		m.sessions[s.key] = s
	}
	countRemoved := func() {
		n := int64(0)
		for _, k := range []string{"oldest", "older", "newer", "watched"} {
			if _, err := os.Stat(filepath.Join(root, k)); os.IsNotExist(err) {
				n++
			}
		}
		removed.Store(n)
	}
	// The room function only learns about removals through the folders.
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
	root := t.TempDir()
	m := &hlsManager{sessions: map[string]*hlsSession{}}
	keep := roomSession(t, root, "keep", 0, func() int64 { return 0 })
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
	s := roomSession(t, t.TempDir(), "v", 0, func() int64 { return hlsCacheHeadroom - 1 })
	s.mu.Lock()
	err := s.startFFmpegLocked(0, "192.0.2.1")
	s.mu.Unlock()
	if !errors.Is(err, errCacheNoRoom) || !s.noRoom || s.running {
		t.Fatalf("start without room: %v noRoom=%v running=%v", err, s.noRoom, s.running)
	}
}

func TestWatchRoomStopsABatchWhenTheDiskRunsLow(t *testing.T) {
	prev := hlsRoomCheck
	hlsRoomCheck = time.Millisecond
	t.Cleanup(func() { hlsRoomCheck = prev })

	var left atomic.Int64
	left.Store(hlsCacheHeadroom)
	s := roomSession(t, t.TempDir(), "v", 0, func() int64 { return left.Load() })
	ctx, cancel := context.WithCancel(context.Background())
	var cancelled atomic.Bool
	done := make(chan struct{})
	s.mu.Lock()
	s.running, s.doneCh = true, done
	s.cancel = func() { cancelled.Store(true); cancel() }
	s.mu.Unlock()

	finished := make(chan struct{})
	go func() { s.watchRoom(ctx, done); close(finished) }()
	time.Sleep(10 * time.Millisecond)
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

// A batch stopped for lack of room is not an encoder failure: the session
// keeps its encoder and the client is told there is no room.
func TestEnsureSegmentWithoutRoomDoesNotBlameTheEncoder(t *testing.T) {
	s := roomSession(t, t.TempDir(), "v", 0, func() int64 { return 0 })
	s.hwDevice.ID, s.hwDevice.Name = "amd-igpu", "AMD iGPU"
	_, err := s.ensureSegment(context.Background(), 3, "192.0.2.1")
	if !errors.Is(err, errCacheNoRoom) {
		t.Fatalf("ensureSegment: %v", err)
	}
	if s.hwDevice.ID != "amd-igpu" {
		t.Errorf("the encoder was switched to %s", s.hwDevice.ID)
	}
}
