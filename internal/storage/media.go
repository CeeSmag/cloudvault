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

// TranscodeDevice describes an available video transcoding device on the host.
type TranscodeDevice struct {
	ID         string `json:"id"`                    // canonical config value: "nvidia-dgpu", "amd-dgpu", "amd-igpu", "intel-dgpu", "intel-igpu", "cpu"
	Name       string `json:"name"`                  // short badge name: "Nvidia dGPU", "AMD dGPU", "AMD iGPU", "Intel dGPU", "Intel iGPU", "CPU"
	Vendor     string `json:"vendor"`                // "Nvidia", "AMD", "Intel", "CPU"
	Kind       string `json:"kind"`                  // "dGPU", "iGPU", "CPU"
	Encoder    string `json:"encoder"`               // ffmpeg backend: "nvenc", "vaapi", "qsv", "cpu"
	RenderNode string `json:"render_node,omitempty"` // DRM render node e.g. "/dev/dri/renderD128"
	Detail     string `json:"detail"`                // human-readable description for the TUI modal
	IsDiscrete bool   `json:"is_discrete"`           // true for discrete GPUs (dGPU), false for iGPU/CPU
}

// TranscodeResolution describes the resolved transcoding device and whether a fallback occurred.
type TranscodeResolution struct {
	Device         TranscodeDevice
	Mode           string // "auto" or "manual"
	Fallback       bool
	FallbackReason string
}

func cpuTranscodeDevice() TranscodeDevice {
	return TranscodeDevice{
		ID:         "cpu",
		Name:       "CPU",
		Vendor:     "CPU",
		Kind:       "CPU",
		Encoder:    "cpu",
		Detail:     "Universal software encoding (libx264)",
		IsDiscrete: false,
	}
}

var (
	hwDetectOnce sync.Once
	hwDevices    []TranscodeDevice
)

// DetectAvailableTranscodeDevices probes available FFmpeg H.264 hardware encoders
// across all GPUs on the system once and caches the working devices ordered by:
// 1. Discrete GPUs (dGPU)
// 2. Integrated GPUs (iGPU)
// 3. CPU software fallback (always included last)
func DetectAvailableTranscodeDevices() []TranscodeDevice {
	hwDetectOnce.Do(func() {
		bin, _ := exec.LookPath("ffmpeg")
		hwDevices = detectTranscodeDevices("/sys/class/drm", "/dev/dri", bin, probeHWEncoderOnNode)
	})
	out := make([]TranscodeDevice, len(hwDevices))
	copy(out, hwDevices)
	return out
}

func detectTranscodeDevices(
	drmSysRoot, driDevRoot, ffmpegBin string,
	probeFn func(ffmpegBin, encoder, renderNode string) bool,
) []TranscodeDevice {
	cpuDev := cpuTranscodeDevice()
	if ffmpegBin == "" {
		return []TranscodeDevice{cpuDev}
	}

	var dgpus []TranscodeDevice
	var igpus []TranscodeDevice
	seenID := make(map[string]bool)

	addDevice := func(dev TranscodeDevice) {
		if seenID[dev.ID] {
			return
		}
		seenID[dev.ID] = true
		if dev.IsDiscrete {
			dgpus = append(dgpus, dev)
		} else {
			igpus = append(igpus, dev)
		}
	}

	entries, _ := os.ReadDir(drmSysRoot)
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "renderD") {
			continue
		}
		sysDevPath := filepath.Join(drmSysRoot, name, "device")
		renderNode := filepath.Join(driDevRoot, name)
		vendor, isDiscrete := classifyDRMDevice(sysDevPath)
		if vendor == "" {
			continue
		}

		kind := "iGPU"
		kindLong := "integrated GPU"
		if isDiscrete {
			kind = "dGPU"
			kindLong = "discrete GPU"
		}
		id := strings.ToLower(vendor) + "-" + strings.ToLower(kind)
		dispName := vendor + " " + kind

		switch vendor {
		case "Nvidia":
			if probeFn(ffmpegBin, "nvenc", renderNode) {
				addDevice(TranscodeDevice{
					ID:         id,
					Name:       dispName,
					Vendor:     vendor,
					Kind:       kind,
					Encoder:    "nvenc",
					RenderNode: renderNode,
					Detail:     fmt.Sprintf("NVIDIA %s hardware encoding (NVENC)", kindLong),
					IsDiscrete: isDiscrete,
				})
			} else if probeFn(ffmpegBin, "vaapi", renderNode) {
				addDevice(TranscodeDevice{
					ID:         id,
					Name:       dispName,
					Vendor:     vendor,
					Kind:       kind,
					Encoder:    "vaapi",
					RenderNode: renderNode,
					Detail:     fmt.Sprintf("NVIDIA %s hardware encoding (VAAPI)", kindLong),
					IsDiscrete: isDiscrete,
				})
			}
		case "AMD":
			if probeFn(ffmpegBin, "vaapi", renderNode) {
				addDevice(TranscodeDevice{
					ID:         id,
					Name:       dispName,
					Vendor:     vendor,
					Kind:       kind,
					Encoder:    "vaapi",
					RenderNode: renderNode,
					Detail:     fmt.Sprintf("AMD %s hardware encoding (VAAPI)", kindLong),
					IsDiscrete: isDiscrete,
				})
			}
		case "Intel":
			if probeFn(ffmpegBin, "vaapi", renderNode) {
				addDevice(TranscodeDevice{
					ID:         id,
					Name:       dispName,
					Vendor:     vendor,
					Kind:       kind,
					Encoder:    "vaapi",
					RenderNode: renderNode,
					Detail:     fmt.Sprintf("Intel %s hardware encoding (VAAPI)", kindLong),
					IsDiscrete: isDiscrete,
				})
			} else if probeFn(ffmpegBin, "qsv", renderNode) {
				addDevice(TranscodeDevice{
					ID:         id,
					Name:       dispName,
					Vendor:     vendor,
					Kind:       kind,
					Encoder:    "qsv",
					RenderNode: renderNode,
					Detail:     fmt.Sprintf("Intel %s hardware encoding (QSV)", kindLong),
					IsDiscrete: isDiscrete,
				})
			}
		}
	}

	// Also check standalone NVENC if Nvidia proprietary driver did not expose a DRM renderD node.
	if !seenID["nvidia-dgpu"] && probeFn(ffmpegBin, "nvenc", "") {
		dgpus = append([]TranscodeDevice{{
			ID:         "nvidia-dgpu",
			Name:       "Nvidia dGPU",
			Vendor:     "Nvidia",
			Kind:       "dGPU",
			Encoder:    "nvenc",
			Detail:     "NVIDIA discrete GPU hardware encoding (NVENC)",
			IsDiscrete: true,
		}}, dgpus...)
		seenID["nvidia-dgpu"] = true
	}

	result := make([]TranscodeDevice, 0, len(dgpus)+len(igpus)+1)
	result = append(result, dgpus...)
	result = append(result, igpus...)
	result = append(result, cpuDev)
	return result
}

// classifyDRMDevice inspects sysfs attributes for a DRM render node's device directory
// and returns the vendor ("Nvidia", "AMD", "Intel", or "") and whether it is a discrete GPU (dGPU).
func classifyDRMDevice(sysDevicePath string) (vendor string, isDiscrete bool) {
	vendorRaw, err := os.ReadFile(filepath.Join(sysDevicePath, "vendor"))
	if err != nil {
		return "", false
	}
	switch strings.ToLower(strings.TrimSpace(string(vendorRaw))) {
	case "0x10de":
		return "Nvidia", true
	case "0x1002":
		vendor = "AMD"
	case "0x8086":
		vendor = "Intel"
	default:
		return "", false
	}

	realPath := sysDevicePath
	if resolved, err := filepath.EvalSymlinks(sysDevicePath); err == nil && resolved != "" {
		realPath = resolved
	}
	pciSlots := extractPCISlots(realPath)

	if vendor == "Intel" {
		if lmem, ok := readSysfsUint64(filepath.Join(sysDevicePath, "local_mem_size")); ok && lmem > 0 {
			return "Intel", true
		}
		if vram, ok := readSysfsUint64(filepath.Join(sysDevicePath, "mem_info_vram_total")); ok && vram > 0 {
			return "Intel", true
		}
		// Intel integrated GPUs sit directly on root bus 00 (e.g. 0000:00:02.0, 1 PCI hop).
		// Discrete Intel Arc GPUs sit behind a PCIe root port bridge (>1 PCI hops).
		if len(pciSlots) > 1 {
			return "Intel", true
		}
		return "Intel", false
	}

	// AMD GPU classification (dGPU vs APU iGPU):
	// 1. Hybrid laptop discrete display controllers use PCI class 0x0380xx.
	if classRaw, err := os.ReadFile(filepath.Join(sysDevicePath, "class")); err == nil {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(string(classRaw))), "0x0380") {
			return "AMD", true
		}
	}
	// 2. AMD APUs sit directly on bus 00 or behind the internal SoC NBIO bridge 0000:00:08.1.
	if len(pciSlots) == 1 {
		return "AMD", false
	}
	if len(pciSlots) >= 2 && strings.HasSuffix(pciSlots[0], ":00:08.1") {
		return "AMD", false
	}
	// 3. Dedicated VRAM size: discrete Radeon GPUs have > 2 GiB VRAM, whereas APU UMA carveouts are small.
	if vram, ok := readSysfsUint64(filepath.Join(sysDevicePath, "mem_info_vram_total")); ok {
		const twoGiB = 2 * 1024 * 1024 * 1024
		return "AMD", vram > twoGiB
	}
	if len(pciSlots) >= 2 {
		return "AMD", true
	}
	return "AMD", false
}

func readSysfsUint64(path string) (uint64, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	v, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func extractPCISlots(path string) []string {
	parts := strings.Split(filepath.ToSlash(path), "/")
	var slots []string
	for _, p := range parts {
		if isPCISlot(p) {
			slots = append(slots, strings.ToLower(p))
		}
	}
	return slots
}

// isPCISlot reports whether s matches a Linux PCI address like "0000:00:02.0".
func isPCISlot(s string) bool {
	if len(s) != 12 || s[4] != ':' || s[7] != ':' || s[10] != '.' {
		return false
	}
	for i, c := range s {
		if i == 4 || i == 7 || i == 10 {
			continue
		}
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}

func probeHWEncoderOnNode(ffmpegBin, mode, renderNode string) bool {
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
		if renderNode == "" {
			renderNode = "/dev/dri/renderD128"
		}
		if _, err := os.Stat(renderNode); err != nil {
			return false
		}
		args = []string{
			"-nostdin", "-hide_banner", "-loglevel", "error",
			"-vaapi_device", renderNode,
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

// ResolveTranscodeDevice resolves a configured hardware_accel value against the
// detected available transcoding devices on the host.
func ResolveTranscodeDevice(configured string) TranscodeResolution {
	return ResolveTranscodeDeviceFromList(configured, DetectAvailableTranscodeDevices())
}

// ResolveTranscodeDeviceFromList resolves a configured hardware_accel value against
// an explicit list of available devices (ordered dGPU -> iGPU -> CPU).
func ResolveTranscodeDeviceFromList(configured string, available []TranscodeDevice) TranscodeResolution {
	if len(available) == 0 {
		available = []TranscodeDevice{cpuTranscodeDevice()}
	}
	norm := strings.ToLower(strings.TrimSpace(configured))
	if norm == "" || norm == "auto" {
		return TranscodeResolution{
			Device: available[0],
			Mode:   "auto",
		}
	}
	if norm == "cpu" {
		for _, d := range available {
			if d.ID == "cpu" {
				return TranscodeResolution{Device: d, Mode: "manual"}
			}
		}
		return TranscodeResolution{Device: cpuTranscodeDevice(), Mode: "manual"}
	}

	// 1. Exact ID match ("nvidia-dgpu", "amd-dgpu", "amd-igpu", "intel-dgpu", "intel-igpu").
	for _, d := range available {
		if strings.EqualFold(d.ID, norm) {
			return TranscodeResolution{Device: d, Mode: "manual"}
		}
	}

	// 2. Legacy vendor/encoder match ("nvidia", "amd", "intel", "nvenc", "vaapi", "qsv").
	// Because available is ordered dGPU -> iGPU -> CPU, matching by vendor naturally prefers dGPU over iGPU.
	for _, d := range available {
		if d.ID == "cpu" {
			continue
		}
		switch norm {
		case "nvidia", "nvenc":
			if strings.EqualFold(d.Vendor, "Nvidia") || d.Encoder == "nvenc" {
				return TranscodeResolution{Device: d, Mode: "manual"}
			}
		case "amd":
			if strings.EqualFold(d.Vendor, "AMD") {
				return TranscodeResolution{Device: d, Mode: "manual"}
			}
		case "intel", "qsv":
			if strings.EqualFold(d.Vendor, "Intel") || d.Encoder == "qsv" {
				return TranscodeResolution{Device: d, Mode: "manual"}
			}
		case "vaapi":
			if d.Encoder == "vaapi" {
				return TranscodeResolution{Device: d, Mode: "manual"}
			}
		}
	}

	// 3. Configured manual device is not available on this host; fall back to best available (dGPU -> iGPU -> CPU).
	best := available[0]
	return TranscodeResolution{
		Device:         best,
		Mode:           "manual",
		Fallback:       true,
		FallbackReason: fmt.Sprintf("configured encoder %q is unavailable on this host; fell back to %s", norm, best.Name),
	}
}

// DetectBestHardwareEncoder returns the FFmpeg encoder backend ("nvenc", "vaapi", "qsv", or "cpu")
// for the highest-priority device (dGPU -> iGPU -> CPU).
func DetectBestHardwareEncoder() string {
	return ResolveTranscodeDevice("auto").Device.Encoder
}

// AutoHardwareShortName returns the short display name with dGPU/iGPU indicator
// (e.g. "Nvidia dGPU", "AMD dGPU", "AMD iGPU", "Intel iGPU", or "CPU") for Automatic mode.
func AutoHardwareShortName() string {
	return ResolveTranscodeDevice("auto").Device.Name
}

// ResolveHardwareEncoder resolves a configured hardware acceleration setting into an FFmpeg encoder name.
func ResolveHardwareEncoder(configured string) string {
	return ResolveTranscodeDevice(configured).Device.Encoder
}
