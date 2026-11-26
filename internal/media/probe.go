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
	"strconv"
	"strings"
	"time"
)

const subtitleExtractTimeout = 30 * time.Second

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
	for {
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

// ProbeVideo uses ffprobe to analyze video, audio, and subtitle streams.
func ProbeVideo(fullPath string) (VideoMetadata, error) {
	meta := VideoMetadata{}
	ext := strings.ToLower(filepath.Ext(fullPath))
	if ext == ".mp4" || ext == ".m4v" || ext == ".mov" {
		meta.IsFastStart = IsMP4FastStart(fullPath)
	}

	cmd := exec.Command("ffprobe",
		"-v", "quiet",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		fullPath,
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

	return parseFFProbeJSON(out, ext, meta.IsFastStart)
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
				meta.VideoCodec = s.CodecName
				meta.VideoProfile = s.Profile
				meta.PixFmt = s.PixFmt
				meta.Width = s.Width
				meta.Height = s.Height
			}
		case "audio":
			if meta.AudioCodec == "" {
				meta.AudioCodec = s.CodecName
			}
		case "subtitle":
			idx := subOrdinal
			subOrdinal++
			if IsTextSubtitleCodec(s.CodecName) {
				var lang, title string
				if s.Tags != nil {
					lang = s.Tags["language"]
					title = s.Tags["title"]
				}
				meta.Subtitles = append(meta.Subtitles, SubtitleTrack{
					Index:    idx,
					Codec:    s.CodecName,
					Language: lang,
					Title:    title,
				})
			}
		}
	}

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
	} else {
		meta.CanDirectPlay = false
		meta.NeedsStream = true
		meta.Recommended = "stream"
	}
	return meta, nil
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

// BuildStreamArgs constructs FFmpeg CLI arguments for fragmented MP4 live streaming.
func BuildStreamArgs(fullPath, ss, quality string, canDirectRemux bool) []string {
	args := []string{"-v", "warning"}
	if ss != "" {
		if sec, err := strconv.ParseFloat(ss, 64); err == nil && sec > 0 {
			args = append(args, "-ss", fmt.Sprintf("%.2f", sec))
		}
	}
	args = append(args, "-i", fullPath, "-map", "0:v:0", "-map", "0:a:0?")

	switch quality {
	case "720p":
		args = append(args,
			"-vf", "scale=-2:min(720\\,ih)",
			"-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "veryfast", "-crf", "23",
			"-maxrate", "2500k", "-bufsize", "5000k",
			"-c:a", "aac", "-b:a", "128k", "-ac", "2",
		)
	case "480p":
		args = append(args,
			"-vf", "scale=-2:min(480\\,ih)",
			"-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "veryfast", "-crf", "25",
			"-maxrate", "1200k", "-bufsize", "2400k",
			"-c:a", "aac", "-b:a", "96k", "-ac", "2",
		)
	default:
		if canDirectRemux {
			args = append(args, "-c:v", "copy")
		} else {
			args = append(args, "-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast", "-crf", "22")
		}
		args = append(args, "-c:a", "aac", "-b:a", "192k", "-ac", "2")
	}

	return append(args,
		"-movflags", "frag_keyframe+empty_moov+default_base_moof+delay_moov+negative_cts_offsets",
		"-f", "mp4",
		"pipe:1",
	)
}
