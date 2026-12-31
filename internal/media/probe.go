package media

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	subtitleExtractTimeout = 30 * time.Second
	probeVideoTimeout      = 15 * time.Second
	maxMP4Atoms            = 4096
	probeCacheMax          = 256
)

var (
	transcodeSemOnce sync.Once
	transcodeSem     chan struct{}
)

// AcquireTranscodeSlot caps concurrent live/HLS FFmpeg transcoding processes.
func AcquireTranscodeSlot(ctx context.Context) (func(), error) {
	transcodeSemOnce.Do(func() {
		n := runtime.NumCPU() / 2
		if n < 2 {
			n = 2
		}
		if n > 8 {
			n = 8
		}
		transcodeSem = make(chan struct{}, n)
	})
	select {
	case transcodeSem <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-transcodeSem }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type probeCacheKey struct {
	path    string
	size    int64
	mtimeNs int64
}

var (
	probeCacheMu sync.Mutex
	probeCache   = make(map[probeCacheKey]VideoMetadata)
)

// CappedBuffer retains at most max bytes written to it, preventing runaway
// subprocess stderr from exhausting RAM.
type CappedBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func NewCappedBuffer(maxBytes int) *CappedBuffer {
	return &CappedBuffer{max: maxBytes}
}

func (b *CappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if rem := b.max - len(b.buf); rem > 0 {
		if len(p) > rem {
			b.buf = append(b.buf, p[:rem]...)
		} else {
			b.buf = append(b.buf, p...)
		}
	}
	return len(p), nil
}

func (b *CappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

// ErrFFmpegUnavailable indicates the ffmpeg binary is missing from PATH.
var ErrFFmpegUnavailable = errors.New("ffmpeg executable not found")

// SubtitleTrack describes an embedded text subtitle stream in a video container.
type SubtitleTrack struct {
	Index    int    `json:"index"`
	Codec    string `json:"codec"`
	Language string `json:"language,omitempty"`
	Title    string `json:"title,omitempty"`
}

// VideoMetadata stores probed video metadata and streaming recommendations.
type VideoMetadata struct {
	Duration       float64         `json:"duration"`
	Width          int             `json:"width"`
	Height         int             `json:"height"`
	VideoCodec     string          `json:"video_codec"`
	VideoProfile   string          `json:"video_profile,omitempty"`
	PixFmt         string          `json:"pix_fmt,omitempty"`
	AudioCodec     string          `json:"audio_codec"`
	FormatName     string          `json:"format_name"`
	Bitrate        int64           `json:"bitrate"`
	IsFastStart    bool            `json:"is_faststart"`
	CanDirectPlay  bool            `json:"can_direct_play"`
	CanDirectRemux bool            `json:"can_direct_remux"`
	NeedsStream    bool            `json:"needs_stream"`
	Recommended    string          `json:"recommended"` // "direct" or "stream"
	Subtitles      []SubtitleTrack `json:"subtitles,omitempty"`
}

// IsTextSubtitleCodec reports whether a subtitle codec can be converted to WebVTT on the fly.
func IsTextSubtitleCodec(codec string) bool {
	switch strings.ToLower(codec) {
	case "subrip", "srt", "ass", "ssa", "webvtt", "mov_text", "text":
		return true
	default:
		return false
	}
}

// IsMP4FastStart reads container atoms to check if 'moov' appears before 'mdat'.
func IsMP4FastStart(filePath string) bool {
	f, err := os.Open(filePath)
	if err != nil {
		return false
	}
	defer f.Close()

	var buf [8]byte
	for range maxMP4Atoms {
		n, err := io.ReadFull(f, buf[:])
		if err != nil || n < 8 {
			return false
		}

		size := binary.BigEndian.Uint32(buf[0:4])
		atom := string(buf[4:8])

		if atom == "moov" {
			return true
		}
		if atom == "mdat" {
			return false
		}

		offset, ok := mp4AtomSkipOffset(f, size)
		if !ok {
			return false
		}
		if _, err := f.Seek(offset, io.SeekCurrent); err != nil {
			return false
		}
	}
	return false
}

func mp4AtomSkipOffset(r io.Reader, size uint32) (int64, bool) {
	switch size {
	case 0:
		return 0, false
	case 1:
		var size64Buf [8]byte
		if _, err := io.ReadFull(r, size64Buf[:]); err != nil {
			return 0, false
		}
		offset := int64(binary.BigEndian.Uint64(size64Buf[:])) - 16
		return offset, offset >= 0
	default:
		offset := int64(size) - 8
		return offset, offset >= 0
	}
}

// ProbeVideo uses ffprobe to analyze video, audio, and subtitle streams,
// caching results by (path, size, mtime) and restricting ffprobe to local files.
func ProbeVideo(fullPath string) (VideoMetadata, error) {
	return ProbeVideoContext(context.Background(), fullPath)
}

// ProbeVideoContext is ProbeVideo with context cancellation and a bounded timeout.
func ProbeVideoContext(ctx context.Context, fullPath string) (VideoMetadata, error) {
	var cacheKey probeCacheKey
	hasKey := false
	if fi, err := os.Stat(fullPath); err == nil {
		cacheKey = probeCacheKey{path: fullPath, size: fi.Size(), mtimeNs: fi.ModTime().UnixNano()}
		hasKey = true
		probeCacheMu.Lock()
		if cached, ok := probeCache[cacheKey]; ok {
			probeCacheMu.Unlock()
			return cached, nil
		}
		probeCacheMu.Unlock()
	}

	meta := VideoMetadata{}
	ext := strings.ToLower(filepath.Ext(fullPath))
	if ext == ".mp4" || ext == ".m4v" || ext == ".mov" {
		meta.IsFastStart = IsMP4FastStart(fullPath)
	}

	probeCtx, cancel := context.WithTimeout(ctx, probeVideoTimeout)
	defer cancel()

	cmd := exec.CommandContext(probeCtx, "ffprobe",
		"-v", "quiet",
		"-protocol_whitelist", "file",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		"file:"+fullPath,
	)

	out, err := cmd.Output()
	if err != nil {
		meta.NeedsStream = ext == ".mkv" || ext == ".avi" || ext == ".wmv" || ext == ".flv" || ext == ".ts"
		if meta.NeedsStream {
			meta.Recommended = "stream"
		} else {
			meta.CanDirectPlay = true
			meta.Recommended = "direct"
		}
		return meta, nil
	}

	parsed, err := parseFFProbeJSON(out, ext, meta.IsFastStart)
	if err == nil && hasKey {
		probeCacheMu.Lock()
		if len(probeCache) >= probeCacheMax {
			clear(probeCache)
		}
		probeCache[cacheKey] = parsed
		probeCacheMu.Unlock()
	}
	return parsed, err
}

func parseFFProbeJSON(out []byte, ext string, isFastStart bool) (VideoMetadata, error) {
	meta := VideoMetadata{IsFastStart: isFastStart}
	var probeData struct {
		Format struct {
			Duration   string `json:"duration"`
			FormatName string `json:"format_name"`
			BitRate    string `json:"bit_rate"`
		} `json:"format"`
		Streams []struct {
			CodecType string            `json:"codec_type"`
			CodecName string            `json:"codec_name"`
			Profile   string            `json:"profile"`
			PixFmt    string            `json:"pix_fmt"`
			Width     int               `json:"width"`
			Height    int               `json:"height"`
			Tags      map[string]string `json:"tags"`
		} `json:"streams"`
	}

	if err := json.Unmarshal(out, &probeData); err != nil {
		return meta, fmt.Errorf("parsing ffprobe output: %w", err)
	}

	if d, err := strconv.ParseFloat(probeData.Format.Duration, 64); err == nil {
		meta.Duration = d
	}
	if br, err := strconv.ParseInt(probeData.Format.BitRate, 10, 64); err == nil {
		meta.Bitrate = br
	}
	meta.FormatName = probeData.Format.FormatName

	subOrdinal := 0
	for _, s := range probeData.Streams {
		switch s.CodecType {
		case "video":
			if meta.VideoCodec == "" {
				meta.VideoCodec, meta.VideoProfile, meta.PixFmt = s.CodecName, s.Profile, s.PixFmt
				meta.Width, meta.Height = s.Width, s.Height
			}
		case "audio":
			if meta.AudioCodec == "" {
				meta.AudioCodec = s.CodecName
			}
		case "subtitle":
			if sub, ok := parseSubtitleStream(subOrdinal, s.CodecName, s.Tags); ok {
				meta.Subtitles = append(meta.Subtitles, sub)
			}
			subOrdinal++
		}
	}

	classifyPlaybackSupport(&meta, ext)
	return meta, nil
}

func parseSubtitleStream(idx int, codec string, tags map[string]string) (SubtitleTrack, bool) {
	if !IsTextSubtitleCodec(codec) {
		return SubtitleTrack{}, false
	}
	return SubtitleTrack{
		Index:    idx,
		Codec:    codec,
		Language: tags["language"],
		Title:    tags["title"],
	}, true
}

func classifyPlaybackSupport(meta *VideoMetadata, ext string) {
	is8BitH264 := meta.VideoCodec == "h264" &&
		(meta.PixFmt == "" || meta.PixFmt == "yuv420p" || meta.PixFmt == "yuvj420p") &&
		!strings.Contains(strings.ToLower(meta.VideoProfile), "10")
	meta.CanDirectRemux = is8BitH264

	isUniversalMP4 := ext == ".mp4" || ext == ".m4v"
	isUniversalAudio := meta.AudioCodec == "aac" || meta.AudioCodec == "mp3" || meta.AudioCodec == ""
	if isUniversalMP4 && is8BitH264 && isUniversalAudio && meta.IsFastStart {
		meta.CanDirectPlay = true
		meta.NeedsStream = false
		meta.Recommended = "direct"
		return
	}
	meta.CanDirectPlay = false
	meta.NeedsStream = true
	meta.Recommended = "stream"
}

// ExtractSubtitles extracts embedded subtitle stream trackIdx as WebVTT bytes.
func ExtractSubtitles(ctx context.Context, fullPath string, trackIdx int) ([]byte, error) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFFmpegUnavailable, err)
	}
	ctx, cancel := context.WithTimeout(ctx, subtitleExtractTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin,
		"-nostdin",
		"-hide_banner",
		"-loglevel", "error",
		"-protocol_whitelist", "file",
		"-i", "file:"+fullPath,
		"-map", fmt.Sprintf("0:s:%d", trackIdx),
		"-f", "webvtt",
		"pipe:1",
	)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("extracting subtitle track %d: %w", trackIdx, err)
	}
	return out, nil
}

// BuildStreamArgs constructs FFmpeg CLI arguments for fragmented MP4 live streaming. The encoder
// "copy" keeps the picture of the original quality as it is.
func BuildStreamArgs(fullPath, ss, quality, encoder string) []string {
	args := []string{"-v", "warning", "-protocol_whitelist", "file"}
	if ss != "" {
		if sec, err := strconv.ParseFloat(ss, 64); err == nil && sec > 0 {
			args = append(args, "-ss", fmt.Sprintf("%.2f", sec))
		}
	}
	args = append(args, "-i", "file:"+fullPath, "-map", "0:v:0", "-map", "0:a:0?")

	switch quality {
	case "720p":
		args = append(args, "-vf", "scale=-2:min(720\\,ih)")
		args = append(args, cpuEncoderArgs(encoder, "2500k", "23", "60",
			"-g", "60", "-preset", "veryfast", "-crf", "23", "-maxrate", "2500k", "-bufsize", "5000k")...)
		args = append(args, "-c:a", "aac", "-b:a", "128k", "-ac", "2")
	case "480p":
		args = append(args, "-vf", "scale=-2:min(480\\,ih)")
		args = append(args, cpuEncoderArgs(encoder, "1200k", "25", "60",
			"-g", "60", "-preset", "veryfast", "-crf", "25", "-maxrate", "1200k", "-bufsize", "2400k")...)
		args = append(args, "-c:a", "aac", "-b:a", "96k", "-ac", "2")
	default:
		if encoder == "copy" {
			args = append(args, "-c:v", "copy")
		} else {
			args = append(args, cpuEncoderArgs(encoder, "6000k", "22", "60", "-g", "60", "-preset", "ultrafast", "-crf", "22")...)
		}
		args = append(args, "-c:a", "aac", "-b:a", "192k", "-ac", "2")
	}

	return append(args,
		"-movflags", "frag_keyframe+empty_moov+default_base_moof+delay_moov+negative_cts_offsets",
		"-f", "mp4",
		"pipe:1",
	)
}
