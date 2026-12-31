package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

func (s *hlsSession) startFFmpegLocked(startSeg int, clientIP string) error {
	s.stopLocked()

	if s.room != nil && s.room() < hlsCacheHeadroom {
		s.noRoom = true
		return ErrCacheNoRoom
	}
	s.noRoom = false

	if err := os.MkdirAll(s.cacheDir, 0o755); err != nil {
		s.mgr.emitError(err, "Failed to ensure HLS cache directory for %s", s.relPath)
		return fmt.Errorf("ensuring HLS cache dir: %w", err)
	}

	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		s.mgr.emitError(err, "Video transcoding failed for %s: ffmpeg executable not found in PATH", s.relPath)
		return fmt.Errorf("%w: %w", ErrFFmpegUnavailable, err)
	}

	parentCtx := context.Background()
	if s.mgr != nil && s.mgr.ctx != nil {
		parentCtx = s.mgr.ctx
	}
	dev := s.hwDevice
	if dev.Encoder == "cpu" {
		if dev.Encoder, err = CPUEncoder(); err != nil {
			return err
		}
	}
	releaseSlot, err := AcquireTranscodeSlot(parentCtx)
	if err != nil {
		return err
	}

	startTime := float64(startSeg) * hlsSegmentSeconds
	batchDuration := float64(hlsBatchSegments) * hlsSegmentSeconds
	ctx, cancel := context.WithCancel(parentCtx)
	args := buildHLSFFmpegArgs(s.fullPath, s.cacheDir, s.quality, dev, startSeg, startTime, batchDuration)

	cmd := exec.CommandContext(ctx, bin, args...)
	stderrBuf := NewCappedBuffer(16 << 10)
	cmd.Stderr = stderrBuf

	if err := s.reserveManagerWorkers(); err != nil {
		cancel()
		releaseSlot()
		return err
	}

	if err := cmd.Start(); err != nil {
		cancel()
		releaseSlot()
		s.releaseManagerWorkers(2)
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
	s.endSeg = startSeg + hlsBatchSegments - 1
	s.running = true
	s.doneCh = doneCh
	s.lastErr = ""

	go s.runRoomWatcher(ctx, doneCh)
	go s.waitFFmpegProcess(ctx, cmd, stderrBuf, doneCh, cleanupDiag, releaseSlot)
	return nil
}

func (s *hlsSession) reserveManagerWorkers() error {
	if s.mgr == nil {
		return nil
	}
	s.mgr.mu.Lock()
	defer s.mgr.mu.Unlock()
	if s.mgr.closed {
		return errors.New("HLS manager is closed")
	}
	s.mgr.wg.Add(2)
	return nil
}

func (s *hlsSession) releaseManagerWorkers(n int) {
	if s.mgr != nil {
		s.mgr.wg.Add(-n)
	}
}

func (s *hlsSession) runRoomWatcher(ctx context.Context, doneCh chan struct{}) {
	if s.mgr != nil {
		defer s.mgr.wg.Done()
	}
	s.watchRoom(ctx, doneCh)
}

func (s *hlsSession) waitFFmpegProcess(
	ctx context.Context,
	cmd *exec.Cmd,
	stderrBuf *CappedBuffer,
	done chan struct{},
	cleanup func(),
	releaseSlot func(),
) {
	defer releaseSlot()
	if s.mgr != nil {
		defer s.mgr.wg.Done()
	}
	waitErr := cmd.Wait()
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
		return append([]string{"-vf", scaleExpr}, cpuEncoderArgs(encoder, maxRate, crf, "250",
			"-preset", "ultrafast", "-crf", crf, "-maxrate", maxRate, "-bufsize", bufSize, "-sc_threshold", "0")...)
	}
}
