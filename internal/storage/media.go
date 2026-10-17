package storage

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type ThumbKind int

const (
	ThumbNone ThumbKind = iota
	ThumbImage
	ThumbVideo
	ThumbAudio
	ThumbPDF
)

const ThumbSize = 256
const ThumbTimeout = 30 * time.Second

var ErrNoThumb = errors.New("no thumbnail")

var thumbExts = map[string]ThumbKind{
	".jpg": ThumbImage, ".jpeg": ThumbImage, ".png": ThumbImage, ".gif": ThumbImage,
	".webp": ThumbImage, ".bmp": ThumbImage, ".tif": ThumbImage, ".tiff": ThumbImage,
	".avif": ThumbImage, ".heic": ThumbImage, ".heif": ThumbImage,
	".mp4": ThumbVideo, ".m4v": ThumbVideo, ".mov": ThumbVideo, ".mkv": ThumbVideo,
	".webm": ThumbVideo, ".avi": ThumbVideo, ".flv": ThumbVideo, ".wmv": ThumbVideo,
	".mpg": ThumbVideo, ".mpeg": ThumbVideo, ".ts": ThumbVideo, ".3gp": ThumbVideo,
	".mp3": ThumbAudio, ".m4a": ThumbAudio, ".flac": ThumbAudio, ".ogg": ThumbAudio,
	".opus": ThumbAudio, ".aac": ThumbAudio, ".wav": ThumbAudio,
	".pdf": ThumbPDF,
}

func ThumbKindFor(ext string) ThumbKind {
	return thumbExts[strings.ToLower(ext)]
}

// Bounded concurrency slots for thumbnail generation (ffmpeg, pdftoppm)
var thumbSlots = make(chan struct{}, 2)

// ResizeImage resizes an image keeping aspect ratio using smooth box-filter area averaging.
func ResizeImage(src image.Image, maxW, maxH int) image.Image {
	bounds := src.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()
	if srcW <= maxW && srcH <= maxH {
		return src
	}

	ratioW := float64(maxW) / float64(srcW)
	ratioH := float64(maxH) / float64(srcH)
	ratio := ratioW
	if ratioH < ratioW {
		ratio = ratioH
	}
	newW := int(float64(srcW) * ratio)
	newH := int(float64(srcH) * ratio)
	if newW < 1 {
		newW = 1
	}
	if newH < 1 {
		newH = 1
	}

	dst := image.NewRGBA(image.Rect(0, 0, newW, newH))
	stepX := float64(srcW) / float64(newW)
	stepY := float64(srcH) / float64(newH)

	for y := 0; y < newH; y++ {
		sy0 := int(float64(y) * stepY)
		sy1 := int(float64(y+1) * stepY)
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		if sy1 > srcH {
			sy1 = srcH
		}

		for x := 0; x < newW; x++ {
			sx0 := int(float64(x) * stepX)
			sx1 := int(float64(x+1) * stepX)
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			if sx1 > srcW {
				sx1 = srcW
			}

			var rSum, gSum, bSum, aSum, count uint32
			for sy := sy0; sy < sy1; sy++ {
				for sx := sx0; sx < sx1; sx++ {
					r, g, b, a := src.At(bounds.Min.X+sx, bounds.Min.Y+sy).RGBA()
					rSum += r >> 8
					gSum += g >> 8
					bSum += b >> 8
					aSum += a >> 8
					count++
				}
			}
			if count > 0 {
				dst.SetRGBA(x, y, color.RGBA{
					R: uint8(rSum / count),
					G: uint8(gSum / count),
					B: uint8(bSum / count),
					A: uint8(aSum / count),
				})
			}
		}
	}
	return dst
}

// GenerateExternalThumb writes a JPEG thumbnail of fullPath to thumbFile using ffmpeg or pdftoppm.
func GenerateExternalThumb(ctx context.Context, kind ThumbKind, fullPath, thumbFile string) error {
	select {
	case thumbSlots <- struct{}{}:
		defer func() { <-thumbSlots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, ThumbTimeout)
	defer cancel()

	tmp := thumbFile + ".tmp." + strconv.Itoa(os.Getpid()) + "." + strconv.FormatInt(time.Now().UnixNano(), 36)
	defer os.Remove(tmp)

	var err error
	switch kind {
	case ThumbPDF:
		err = pdfThumb(ctx, fullPath, tmp)
	case ThumbVideo:
		if err = ffmpegThumb(ctx, fullPath, tmp, "3"); err != nil && ctx.Err() == nil {
			err = ffmpegThumb(ctx, fullPath, tmp, "")
		}
	default:
		err = ffmpegThumb(ctx, fullPath, tmp, "")
	}
	if err != nil {
		return err
	}
	if st, statErr := os.Stat(tmp); statErr != nil || st.Size() == 0 {
		return ErrNoThumb
	}
	return os.Rename(tmp, thumbFile)
}

func ffmpegThumb(ctx context.Context, src, dst, seek string) error {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return err
	}
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-protocol_whitelist", "file"}
	if seek != "" {
		args = append(args, "-ss", seek)
	}
	args = append(args,
		"-i", "file:"+src,
		"-map", "0:v:0", "-frames:v", "1", "-an",
		"-vf", "scale="+strconv.Itoa(ThumbSize)+":"+strconv.Itoa(ThumbSize)+":force_original_aspect_ratio=decrease:force_divisible_by=2",
		"-q:v", "4", "-f", "image2", "-c:v", "mjpeg", "-y", dst)
	if err := exec.CommandContext(ctx, bin, args...).Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrNoThumb
	}
	return nil
}

func pdfThumb(ctx context.Context, src, dst string) error {
	bin, err := exec.LookPath("pdftoppm")
	if err != nil {
		return err
	}
	prefix := strings.TrimSuffix(dst, filepath.Ext(dst)) + ".pdfthumb"
	out := prefix + ".jpg"
	defer os.Remove(out)
	cmd := exec.CommandContext(ctx, bin, "-f", "1", "-l", "1", "-singlefile",
		"-jpeg", "-jpegopt", "quality=85", "-scale-to", strconv.Itoa(ThumbSize*2), src, prefix)
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrNoThumb
	}
	if st, err := os.Stat(out); err != nil || st.Size() == 0 {
		return ErrNoThumb
	}
	return os.Rename(out, dst)
}

// ThumbnailCachePaths returns the paths to the cached thumbnail JPEG and negative cache marker.
func ThumbnailCachePaths(cacheDir, fullPath string, info os.FileInfo) (thumbFile, noneFile string) {
	cacheKey := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s_%d_%d", fullPath, info.ModTime().Unix(), info.Size()))))
	thumbFile = filepath.Join(cacheDir, cacheKey+".jpg")
	noneFile = filepath.Join(cacheDir, cacheKey+".none")
	return thumbFile, noneFile
}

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

		var offset int64
		if size == 1 {
			var size64Buf [8]byte
			if _, err := io.ReadFull(f, size64Buf[:]); err != nil {
				return false
			}
			size64 := binary.BigEndian.Uint64(size64Buf[:])
			offset = int64(size64) - 16
		} else if size == 0 {
			return false
		} else {
			offset = int64(size) - 8
		}

		if offset < 0 {
			return false
		}
		if _, err := f.Seek(offset, io.SeekCurrent); err != nil {
			return false
		}
	}
}

// GetVideoMetadata uses ffprobe to analyze video, audio, and subtitle streams.
func GetVideoMetadata(fullPath string) (VideoMetadata, error) {
	meta := VideoMetadata{}
	ext := strings.ToLower(filepath.Ext(fullPath))
	isMP4Like := ext == ".mp4" || ext == ".m4v" || ext == ".mov"
	if isMP4Like {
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
		return meta, fmt.Errorf("failed to parse ffprobe output: %w", err)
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
				lang := ""
				title := ""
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

	// Standard 8-bit 4:2:0 H.264 is universally decodable by mobile (iOS/Android) and desktop hardware.
	is8BitH264 := meta.VideoCodec == "h264" &&
		(meta.PixFmt == "" || meta.PixFmt == "yuv420p" || meta.PixFmt == "yuvj420p") &&
		!strings.Contains(strings.ToLower(meta.VideoProfile), "10")

	meta.CanDirectRemux = is8BitH264

	isUniversalMP4Container := ext == ".mp4" || ext == ".m4v"
	isUniversalMobileAudio := meta.AudioCodec == "aac" || meta.AudioCodec == "mp3" || meta.AudioCodec == ""

	if isUniversalMP4Container && is8BitH264 && isUniversalMobileAudio && meta.IsFastStart {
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

var (
	hwDetectOnce sync.Once
	hwDetected   string
)

// DetectBestHardwareEncoder probes available FFmpeg H.264 hardware encoders once
// and caches the fastest working backend ("nvenc", "vaapi", "qsv", or "cpu").
func DetectBestHardwareEncoder() string {
	hwDetectOnce.Do(func() {
		hwDetected = "cpu"
		bin, err := exec.LookPath("ffmpeg")
		if err != nil {
			return
		}
		if probeHWEncoder(bin, "nvenc") {
			hwDetected = "nvenc"
			return
		}
		if probeHWEncoder(bin, "vaapi") {
			hwDetected = "vaapi"
			return
		}
		if probeHWEncoder(bin, "qsv") {
			hwDetected = "qsv"
			return
		}
	})
	return hwDetected
}

func probeHWEncoder(ffmpegBin, mode string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var args []string
	switch mode {
	case "nvenc":
		args = []string{
			"-nostdin", "-hide_banner", "-loglevel", "error",
			"-f", "lavfi", "-i", "color=c=black:s=128x128:d=0.1",
			"-frames:v", "1", "-pix_fmt", "yuv420p", "-c:v", "h264_nvenc", "-f", "null", "-",
		}
	case "vaapi":
		if _, err := os.Stat("/dev/dri/renderD128"); err != nil {
			return false
		}
		args = []string{
			"-nostdin", "-hide_banner", "-loglevel", "error",
			"-vaapi_device", "/dev/dri/renderD128",
			"-f", "lavfi", "-i", "color=c=black:s=128x128:d=0.1",
			"-vf", "format=nv12,hwupload",
			"-frames:v", "1", "-c:v", "h264_vaapi", "-f", "null", "-",
		}
	case "qsv":
		args = []string{
			"-nostdin", "-hide_banner", "-loglevel", "error",
			"-f", "lavfi", "-i", "color=c=black:s=128x128:d=0.1",
			"-frames:v", "1", "-pix_fmt", "nv12", "-c:v", "h264_qsv", "-f", "null", "-",
		}
	default:
		return false
	}

	return exec.CommandContext(ctx, ffmpegBin, args...).Run() == nil
}

// DetectDRMDeviceVendor reads the PCI vendor ID of /dev/dri/renderD128 from sysfs
// and returns "AMD", "Intel", "Nvidia", or "".
func DetectDRMDeviceVendor() string {
	data, err := os.ReadFile("/sys/class/drm/renderD128/device/vendor")
	if err != nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(string(data))) {
	case "0x1002":
		return "AMD"
	case "0x8086":
		return "Intel"
	case "0x10de":
		return "Nvidia"
	default:
		return ""
	}
}

// AutoHardwareShortName returns the short display name ("Nvidia", "AMD", "Intel", or "CPU")
// for the encoder automatically selected by DetectBestHardwareEncoder.
func AutoHardwareShortName() string {
	switch DetectBestHardwareEncoder() {
	case "nvenc":
		return "Nvidia"
	case "qsv":
		return "Intel"
	case "vaapi":
		if v := DetectDRMDeviceVendor(); v != "" {
			return v
		}
		return "Intel"
	default:
		return "CPU"
	}
}

// ResolveHardwareEncoder resolves a configured hardware acceleration setting
// ("auto", "cpu", "nvidia", "amd", "intel", "nvenc", "vaapi", "qsv") into a concrete FFmpeg encoder backend.
func ResolveHardwareEncoder(configured string) string {
	switch strings.ToLower(strings.TrimSpace(configured)) {
	case "cpu":
		return "cpu"
	case "nvidia", "nvenc":
		return "nvenc"
	case "amd", "vaapi":
		return "vaapi"
	case "intel":
		if DetectBestHardwareEncoder() == "qsv" {
			return "qsv"
		}
		return "vaapi"
	case "qsv":
		return "qsv"
	default:
		return DetectBestHardwareEncoder()
	}
}
