package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
)

func (s *Server) handleThumbnail(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		WriteError(w, r, http.StatusBadRequest, "path parameter required")
		return
	}

	fullPath, err := s.storage.SafePath(relPath)
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}

	info, err := s.storage.StatFull(fullPath)
	if err != nil || info.IsDir() {
		WriteErrorCode(w, r, http.StatusNotFound, "File not found", "not_found")
		return
	}

	ext := strings.ToLower(filepath.Ext(fullPath))
	kind := storage.ThumbKindFor(ext)
	if kind == storage.ThumbNone {
		if ext == ".svg" {
			// Vector images are already small; the browser draws them in <img>
			http.Redirect(w, r, "/api/fs/raw?path="+url.QueryEscape(relPath), http.StatusTemporaryRedirect)
			return
		}
		WriteError(w, r, http.StatusNotFound, "No preview for this file type")
		return
	}

	cacheDir := filepath.Join(s.storage.RootDir(), ".cache", "thumbnails")
	_ = os.MkdirAll(cacheDir, 0755)

	thumbFile, noneFile := storage.ThumbnailCachePaths(cacheDir, fullPath, info)

	// Check if already cached
	if thumbInfo, err := os.Stat(thumbFile); err == nil && thumbInfo.Size() > 0 {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, thumbFile)
		return
	}
	// A previous attempt found nothing to show
	if _, err := os.Stat(noneFile); err == nil {
		WriteError(w, r, http.StatusNotFound, "No preview available")
		return
	}

	// Thumbnails are cached under .cache, which must not eat into the disk
	// reserve: without room an image is still shown (resized in memory, not
	// kept), and other kinds wait until there is room.
	cacheOK := s.storage.CacheRoom() >= thumbCacheHeadroom

	if kind != storage.ThumbImage {
		if !cacheOK {
			// No .none marker: this is not "no preview", only "not now".
			WriteError(w, r, http.StatusNotFound, "No preview available")
			return
		}
		s.serveExternalThumb(w, r, kind, fullPath, thumbFile, noneFile)
		return
	}

	s.serveImageThumbnail(w, r, fullPath, ext, thumbFile, cacheOK)
}

func (s *Server) serveImageThumbnail(w http.ResponseWriter, r *http.Request, fullPath, ext, thumbFile string, cacheOK bool) {
	file, err := s.storage.OpenFull(fullPath)
	if err != nil {
		ServerError(w, r, "Failed to open image", err)
		return
	}
	defer file.Close()

	// Guard against decompression bombs by checking image dimensions first
	if cfg, _, configErr := image.DecodeConfig(file); configErr == nil {
		if int64(cfg.Width)*int64(cfg.Height) > 25_000_000 || cfg.Width > 8000 || cfg.Height > 8000 {
			serveFallbackImageThumb(w, r, file, fullPath, thumbFile, cacheOK)
			return
		}
	}

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		ServerError(w, r, "Failed to inspect image", err)
		return
	}

	img, err := decodeImageByExt(file, ext)
	if err != nil {
		serveFallbackImageThumb(w, r, file, fullPath, thumbFile, cacheOK)
		return
	}

	thumb := storage.ResizeImage(img, 256, 256)
	writeAndServeThumbnail(w, r, thumb, thumbFile, cacheOK)
}

func decodeImageByExt(r io.Reader, ext string) (image.Image, error) {
	switch ext {
	case ".jpg", ".jpeg":
		return jpeg.Decode(r)
	case ".png":
		return png.Decode(r)
	case ".gif":
		return gif.Decode(r)
	default:
		img, _, err := image.Decode(r)
		return img, err
	}
}

// serveFallbackImageThumb answers with an externally made thumbnail or, when
// none can be made, the original image from file (opened through the
// storage root, so a link swapped in by now cannot lead outside it).
func serveFallbackImageThumb(w http.ResponseWriter, r *http.Request, file *os.File, fullPath, thumbFile string, cacheOK bool) {
	if cacheOK && storage.GenerateExternalThumb(r.Context(), storage.ThumbImage, fullPath, thumbFile) == nil {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, thumbFile)
		return
	}
	info, err := file.Stat()
	if err != nil {
		ServerError(w, r, "Failed to read image", err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeContent(w, r, filepath.Base(fullPath), info.ModTime(), file)
}

func writeAndServeThumbnail(w http.ResponseWriter, r *http.Request, thumb image.Image, thumbFile string, cacheOK bool) {
	if !cacheOK {
		w.Header().Set("Content-Type", "image/jpeg")
		_ = jpeg.Encode(w, thumb, &jpeg.Options{Quality: 85})
		return
	}

	// Save to temporary cache file then atomically rename to avoid race conditions
	tmpThumb := thumbFile + ".tmp." + strconv.Itoa(os.Getpid())
	out, err := os.Create(tmpThumb)
	if err != nil {
		w.Header().Set("Content-Type", "image/jpeg")
		_ = jpeg.Encode(w, thumb, &jpeg.Options{Quality: 85})
		return
	}
	err = jpeg.Encode(out, thumb, &jpeg.Options{Quality: 85})
	_ = out.Close()
	if err != nil {
		_ = os.Remove(tmpThumb)
		w.Header().Set("Content-Type", "image/jpeg")
		_ = jpeg.Encode(w, thumb, &jpeg.Options{Quality: 85})
		return
	}

	_ = os.Rename(tmpThumb, thumbFile)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, thumbFile)
}

// thumbCacheHeadroom is the free room above the disk reserve needed before
// a thumbnail is written to the cache.
const thumbCacheHeadroom = 16 << 20

func (s *Server) serveExternalThumb(w http.ResponseWriter, r *http.Request, kind storage.ThumbKind, fullPath, thumbFile, noneFile string) {
	err := storage.GenerateExternalThumb(r.Context(), kind, fullPath, thumbFile)
	if err == nil {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, thumbFile)
		return
	}
	if r.Context().Err() != nil {
		return
	}
	if errors.Is(err, storage.ErrNoThumb) {
		_ = os.WriteFile(noneFile, nil, 0644)
	}
	WriteError(w, r, http.StatusNotFound, "No preview available")
}

func (s *Server) handleVideoInfo(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		WriteError(w, r, http.StatusBadRequest, "Path is required")
		return
	}

	fullPath, err := s.storage.SafePath(relPath)
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}

	info, err := s.storage.StatFull(fullPath)
	if err != nil || info.IsDir() {
		WriteErrorCode(w, r, http.StatusNotFound, "File not found", "not_found")
		return
	}

	meta, err := storage.GetVideoMetadata(fullPath)
	if err != nil {
		diag.LogError("VIDEO", err, "Failed to probe video metadata for %s", relPath)
		ServerError(w, r, "Could not read this video's details", err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(meta)
}

func (s *Server) handleVideoStream(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		WriteError(w, r, http.StatusBadRequest, "Path is required")
		return
	}

	fullPath, err := s.storage.SafePath(relPath)
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}

	fileInfo, err := s.storage.StatFull(fullPath)
	if err != nil || fileInfo.IsDir() {
		WriteErrorCode(w, r, http.StatusNotFound, "File not found", "not_found")
		return
	}

	ss := r.URL.Query().Get("ss")
	quality := r.URL.Query().Get("quality")
	if quality == "" {
		quality = "auto"
	}

	streamID := fmt.Sprintf("%d-%s", time.Now().UnixNano(), filepath.Base(relPath))
	cleanupStream := diag.GlobalStreamTracker.RegisterStream(streamID, relPath, r.RemoteAddr, quality)
	defer cleanupStream()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	args := []string{"-v", "warning"}

	if ss != "" {
		if sec, err := strconv.ParseFloat(ss, 64); err == nil && sec > 0 {
			args = append(args, "-ss", fmt.Sprintf("%.2f", sec))
		}
	}

	args = append(args, "-i", fullPath)
	args = append(args, "-map", "0:v:0", "-map", "0:a:0?")

	switch quality {
	case "720p":
		args = append(args,
			"-vf", "scale=-2:min(720\\,ih)",
			"-c:v", "libx264",
			"-pix_fmt", "yuv420p",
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
			"-pix_fmt", "yuv420p",
			"-preset", "veryfast",
			"-crf", "25",
			"-maxrate", "1200k",
			"-bufsize", "2400k",
			"-c:a", "aac",
			"-b:a", "96k",
			"-ac", "2",
		)
	default:
		meta, probeErr := storage.GetVideoMetadata(fullPath)
		if probeErr == nil && meta.CanDirectRemux {
			args = append(args, "-c:v", "copy")
		} else {
			args = append(args, "-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast", "-crf", "22")
		}
		args = append(args, "-c:a", "aac", "-b:a", "192k", "-ac", "2")
	}

	args = append(args,
		"-movflags", "frag_keyframe+empty_moov+default_base_moof+delay_moov+negative_cts_offsets",
		"-f", "mp4",
		"pipe:1",
	)

	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		diag.LogError("VIDEO", err, "Failed to initialize video stream pipe for %s", relPath)
		ServerError(w, r, "Failed to start streaming pipeline", err)
		return
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		if r.Context().Err() != nil {
			return
		}
		diag.LogError("VIDEO", err, "Failed to start video stream transcoder for %s", relPath)
		ServerError(w, r, "Failed to run video transcoder", err)
		return
	}

	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	buf := make([]byte, 64*1024)
	_, _ = io.CopyBuffer(w, stdout, buf)

	if waitErr := cmd.Wait(); waitErr != nil && ctx.Err() == nil {
		errText := strings.TrimSpace(stderrBuf.String())
		if errText != "" {
			diag.LogWarn("VIDEO", "Video stream transcoder exited early on %s (%v): %s", relPath, waitErr, errText)
		} else if diag.IsVerboseDebug() {
			diag.LogDebug("VIDEO", "ffmpeg streaming error (%v)", waitErr)
		}
	}
}

func normalizeRelPath(p string) string {
	return strings.TrimPrefix(filepath.ToSlash(filepath.Clean("/"+p)), "/")
}
