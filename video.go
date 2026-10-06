package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type VideoMetadata struct {
	Duration      float64 `json:"duration"`
	Width         int     `json:"width"`
	Height        int     `json:"height"`
	VideoCodec    string  `json:"video_codec"`
	AudioCodec    string  `json:"audio_codec"`
	FormatName    string  `json:"format_name"`
	Bitrate       int64   `json:"bitrate"`
	IsFastStart   bool    `json:"is_faststart"`
	NeedsStream   bool    `json:"needs_stream"`
	Recommended   string  `json:"recommended"` // "direct" or "stream"
}

// isMP4FastStart reads container atoms to check if 'moov' appears before 'mdat'.
func isMP4FastStart(filePath string) bool {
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
			return true // moov found before mdat!
		}
		if atom == "mdat" {
			return false // mdat found before moov!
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

// getVideoMetadata uses ffprobe to analyze video and audio streams.
func getVideoMetadata(fullPath string) (VideoMetadata, error) {
	meta := VideoMetadata{}

	ext := strings.ToLower(filepath.Ext(fullPath))
	isMP4Like := ext == ".mp4" || ext == ".m4v" || ext == ".mov"
	if isMP4Like {
		meta.IsFastStart = isMP4FastStart(fullPath)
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
		// Fallback for basic format detection if ffprobe fails
		meta.NeedsStream = ext == ".mkv" || ext == ".avi" || ext == ".wmv" || ext == ".flv"
		if meta.NeedsStream {
			meta.Recommended = "stream"
		} else {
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
			CodecType string `json:"codec_type"`
			CodecName string `json:"codec_name"`
			Width     int    `json:"width"`
			Height    int    `json:"height"`
		} `json:"streams"`
	}

	if err := json.Unmarshal(out, &probeData); err != nil {
		return meta, err
	}

	if d, err := strconv.ParseFloat(probeData.Format.Duration, 64); err == nil {
		meta.Duration = d
	}
	if br, err := strconv.ParseInt(probeData.Format.BitRate, 10, 64); err == nil {
		meta.Bitrate = br
	}
	meta.FormatName = probeData.Format.FormatName

	for _, s := range probeData.Streams {
		if s.CodecType == "video" && meta.VideoCodec == "" {
			meta.VideoCodec = s.CodecName
			meta.Width = s.Width
			meta.Height = s.Height
		} else if s.CodecType == "audio" && meta.AudioCodec == "" {
			meta.AudioCodec = s.CodecName
		}
	}

	// Determine if browser needs transcoding/remuxing:
	// 1. Container is not MP4/WebM/MOV (e.g. MKV, AVI, FLV, TS)
	// 2. Audio is not AAC/MP3/Opus (e.g. EAC3, AC3, DTS, FLAC)
	// 3. For MP4/MOV, moov atom is at the end (not faststart)
	isBrowserContainer := ext == ".mp4" || ext == ".m4v" || ext == ".webm"
	isBrowserAudio := meta.AudioCodec == "aac" || meta.AudioCodec == "mp3" || meta.AudioCodec == "opus" || meta.AudioCodec == ""
	isBrowserVideo := meta.VideoCodec == "h264" || meta.VideoCodec == "vp8" || meta.VideoCodec == "vp9" || meta.VideoCodec == "av1"

	if !isBrowserContainer || !isBrowserAudio || !isBrowserVideo || (!meta.IsFastStart && isMP4Like) {
		meta.NeedsStream = true
		meta.Recommended = "stream"
	} else {
		meta.NeedsStream = false
		meta.Recommended = "direct"
	}

	return meta, nil
}

// GET /api/fs/video/info?path=<FILE>
func handleVideoInfo(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		http.Error(w, `{"error":"Path is required"}`, http.StatusBadRequest)
		return
	}

	fullPath, err := safePath(relPath)
	if err != nil {
		http.Error(w, `{"error":"Invalid path"}`, http.StatusBadRequest)
		return
	}

	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		http.Error(w, `{"error":"File not found"}`, http.StatusNotFound)
		return
	}

	meta, err := getVideoMetadata(fullPath)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"Failed to probe video: %v"}`, err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(meta)
}

// GET /api/fs/video/stream?path=<FILE>&ss=<START_SECONDS>&quality=<auto|original|720p|480p>
func handleVideoStream(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		http.Error(w, "Path is required", http.StatusBadRequest)
		return
	}

	fullPath, err := safePath(relPath)
	if err != nil {
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return
	}

	fileInfo, err := os.Stat(fullPath)
	if err != nil || fileInfo.IsDir() {
		http.NotFound(w, r)
		return
	}

	ss := r.URL.Query().Get("ss")
	quality := r.URL.Query().Get("quality")
	if quality == "" {
		quality = "auto"
	}

	streamID := fmt.Sprintf("%d-%s", time.Now().UnixNano(), filepath.Base(relPath))
	cleanupStream := GlobalStreamTracker.RegisterStream(streamID, relPath, r.RemoteAddr, quality)
	defer cleanupStream()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Build ffmpeg command args
	args := []string{"-v", "warning"}

	// Seek to timestamp if requested (fast keyframe seek before -i)
	if ss != "" {
		if sec, err := strconv.ParseFloat(ss, 64); err == nil && sec > 0 {
			args = append(args, "-ss", fmt.Sprintf("%.2f", sec))
		}
	}

	args = append(args, "-i", fullPath)
	args = append(args, "-map", "0:v:0", "-map", "0:a:0?")

	// Quality & Transcoding logic
	switch quality {
	case "720p":
		args = append(args,
			"-vf", "scale=-2:min(720\\,ih)",
			"-c:v", "libx264",
			"-preset", "veryfast",
			"-crf", "23",
			"-maxrate", "2500k",
			"-bufsize", "5000k",
			"-c:a", "aac",
			"-b:a", "128k",
			"-ac", "2",
		)
	case "480p":
		args = append(args,
			"-vf", "scale=-2:min(480\\,ih)",
			"-c:v", "libx264",
			"-preset", "veryfast",
			"-crf", "25",
			"-maxrate", "1200k",
			"-bufsize", "2400k",
			"-c:a", "aac",
			"-b:a", "96k",
			"-ac", "2",
		)
	default:
		// "auto" or "original":
		// Probe to see if video stream can be copied directly with 0% CPU!
		meta, probeErr := getVideoMetadata(fullPath)
		if probeErr == nil && meta.VideoCodec == "h264" {
			args = append(args, "-c:v", "copy")
		} else {
			// Incompatible video codec (e.g. HEVC/VC1/MPEG2): encode to H.264 ultrafast
			args = append(args, "-c:v", "libx264", "-preset", "ultrafast", "-crf", "22")
		}

		// Convert audio to stereo AAC for 100% universal browser compatibility
		args = append(args, "-c:a", "aac", "-b:a", "192k", "-ac", "2")
	}

	// Fragmented MP4 flags for instant playback streaming with iOS Safari compatibility
	args = append(args,
		"-movflags", "frag_keyframe+empty_moov+default_base_moof+delay_moov+negative_cts_offsets",
		"-f", "mp4",
		"pipe:1",
	)

	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		http.Error(w, "Failed to start streaming pipeline", http.StatusInternalServerError)
		return
	}
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		http.Error(w, "Failed to run video transcoder", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	// Stream stdout to HTTP response writer
	buf := make([]byte, 64*1024) // 64KB buffer for smooth streaming
	_, _ = io.CopyBuffer(w, stdout, buf)

	// Ensure process terminates
	_ = cmd.Wait()
}

// POST /api/fs/video/optimize
// Converts or remuxes a video file to web-optimized FastStart MP4.
func handleVideoOptimize(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Path == "" {
		http.Error(w, `{"error":"Valid path is required"}`, http.StatusBadRequest)
		return
	}

	fullPath, err := safePath(req.Path)
	if err != nil {
		http.Error(w, `{"error":"Invalid path"}`, http.StatusBadRequest)
		return
	}

	fi, err := os.Stat(fullPath)
	if err != nil || fi.IsDir() {
		http.Error(w, `{"error":"File not found"}`, http.StatusNotFound)
		return
	}

	// Destination path: filename_optimized.mp4
	dir := filepath.Dir(fullPath)
	base := filepath.Base(fullPath)
	ext := filepath.Ext(base)
	nameWithoutExt := strings.TrimSuffix(base, ext)

	optimizedFilename := fmt.Sprintf("%s_web.mp4", nameWithoutExt)
	destPath := filepath.Join(dir, optimizedFilename)

	// Prevent overwrite of existing output
	counter := 1
	for {
		if _, err := os.Stat(destPath); os.IsNotExist(err) {
			break
		}
		optimizedFilename = fmt.Sprintf("%s_web (%d).mp4", nameWithoutExt, counter)
		destPath = filepath.Join(dir, optimizedFilename)
		counter++
	}

	go func(src, dst string) {
		log.Printf("[VideoOptimizer] Starting web optimization: %s -> %s", src, dst)
		start := time.Now()

		// Probe video codec
		meta, _ := getVideoMetadata(src)
		args := []string{"-v", "warning", "-i", src, "-map", "0:v:0", "-map", "0:a:0?"}

		if meta.VideoCodec == "h264" {
			args = append(args, "-c:v", "copy")
		} else {
			args = append(args, "-c:v", "libx264", "-preset", "veryfast", "-crf", "22")
		}

		args = append(args, "-c:a", "aac", "-b:a", "192k", "-ac", "2", "-movflags", "+faststart", dst)

		cmd := exec.Command("ffmpeg", args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			log.Printf("[VideoOptimizer] Failed to optimize video: %v\nOutput: %s", err, string(out))
			_ = os.Remove(dst)
			return
		}

		setFileCreatedAttr(dst, time.Now().UnixMilli())
		log.Printf("[VideoOptimizer] Successfully created web-optimized video %s in %v", dst, time.Since(start))
	}(fullPath, destPath)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success":  true,
		"message":  "Optimization started in background",
		"target":   optimizedFilename,
	})
}
