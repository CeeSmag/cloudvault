package media

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
)

var streamCopyBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 64*1024)
		return &b
	},
}

// StreamResult reports early exit details when FFmpeg finishes with an error
// while the caller's context was still active.
type StreamResult struct {
	WaitErr error
	Stderr  string
}

// StreamVideo transcodes or remuxes fullPath to fragmented MP4 and writes the
// stream into dst. onStarted is invoked once FFmpeg has spawned successfully
// and before any bytes are written, allowing HTTP handlers to set response
// headers only on success. A stream without a single byte is an error.
func StreamVideo(
	ctx context.Context,
	dst io.Writer,
	fullPath, ss, quality string,
	onStarted func(),
) (StreamResult, error) {
	releaseSlot, err := AcquireTranscodeSlot(ctx)
	if err != nil {
		return StreamResult{}, err
	}
	defer releaseSlot()

	encoder := ""
	if quality != "720p" && quality != "480p" {
		if meta, probeErr := ProbeVideoContext(ctx, fullPath); probeErr == nil && meta.CanDirectRemux {
			encoder = "copy"
		}
	}
	if encoder == "" {
		if encoder, err = CPUEncoder(); err != nil {
			return StreamResult{}, err
		}
	}
	args := BuildStreamArgs(fullPath, ss, quality, encoder)

	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return StreamResult{}, err
	}
	stderrBuf := NewCappedBuffer(16 << 10)
	cmd.Stderr = stderrBuf

	if err := cmd.Start(); err != nil {
		return StreamResult{}, err
	}

	if onStarted != nil {
		onStarted()
	}

	bufPtr := streamCopyBufPool.Get().(*[]byte)
	n, _ := io.CopyBuffer(dst, stdout, *bufPtr) // client disconnect terminates stream
	streamCopyBufPool.Put(bufPtr)

	waitErr := cmd.Wait()
	said := strings.TrimSpace(stderrBuf.String())
	if n == 0 && ctx.Err() == nil {
		return StreamResult{}, ffmpegFailed(said, fmt.Errorf("ffmpeg made no video (%v): %s", waitErr, said))
	}
	if waitErr != nil && ctx.Err() == nil {
		return StreamResult{WaitErr: waitErr, Stderr: said}, nil
	}
	return StreamResult{}, nil
}
