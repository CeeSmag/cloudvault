package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

type hlsSession struct {
	mgr           *HLSManager
	mu            sync.Mutex
	key           string
	relPath       string
	fullPath      string
	quality       string
	cacheDir      string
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

func (s *hlsSession) touchAccess() {
	s.mu.Lock()
	s.lastAccess = time.Now()
	s.mu.Unlock()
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
		s.touchAccess()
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
	if err := ffmpegFailed(lastErr, nil); err != nil { // no other encoder can help
		s.mu.Unlock()
		return false, err
	}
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
				s.mgr.emitWarn("Stopped transcoding %s: only the reserved disk space is left", s.relPath)
			}
			s.mu.Unlock()
			return
		}
	}
}
