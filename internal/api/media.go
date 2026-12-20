package api

import (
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
	"strings"
	"time"

	"cloudvault/internal/diag"
	"cloudvault/internal/media"
)

const thumbCacheHeadroom = 16 << 20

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
	kind := media.ThumbKindFor(ext)
	if kind == media.ThumbNone {
		if ext == ".svg" {
			http.Redirect(w, r, "/api/fs/raw?path="+url.QueryEscape(relPath), http.StatusTemporaryRedirect)
			return
		}
		WriteError(w, r, http.StatusNotFound, "No preview for this file type")
		return
	}

	cacheDir := filepath.Join(s.storage.RootDir(), ".cache", "thumbnails")
	_ = os.MkdirAll(cacheDir, 0o755) // best effort: uncached streaming fallback handles failure

	thumbFile, noneFile := media.ThumbnailCachePaths(cacheDir, fullPath, info)
	if thumbInfo, err := os.Stat(thumbFile); err == nil && thumbInfo.Size() > 0 {
		w.Header().Set("Cache-Control", "private, max-age=86400")
		http.ServeFile(w, r, thumbFile)
		return
	}
	if _, err := os.Stat(noneFile); err == nil {
		WriteError(w, r, http.StatusNotFound, "No preview available")
		return
	}

	cacheOK := s.storage.CacheRoom() >= thumbCacheHeadroom
	if kind != media.ThumbImage {
		if !cacheOK {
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

	if cfg, _, configErr := image.DecodeConfig(file); configErr == nil {
		if int64(cfg.Width)*int64(cfg.Height) > 25_000_000 || cfg.Width > 8000 || cfg.Height > 8000 {
			s.serveFallbackImageThumb(w, r, file, fullPath, thumbFile, cacheOK)
			return
		}
	}

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		ServerError(w, r, "Failed to inspect image", err)
		return
	}

	img, err := decodeImageByExt(file, ext)
	if err != nil {
		s.serveFallbackImageThumb(w, r, file, fullPath, thumbFile, cacheOK)
		return
	}

	thumb := media.ResizeImage(img, media.ThumbSize, media.ThumbSize)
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

func (s *Server) serveFallbackImageThumb(w http.ResponseWriter, r *http.Request, file *os.File, fullPath, thumbFile string, cacheOK bool) {
	if cacheOK && s.thumbs.GenerateExternal(r.Context(), media.ThumbImage, fullPath, thumbFile) == nil {
		w.Header().Set("Cache-Control", "private, max-age=86400")
		http.ServeFile(w, r, thumbFile)
		return
	}
	info, err := file.Stat()
	if err != nil {
		ServerError(w, r, "Failed to read image", err)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, filepath.Base(fullPath), info.ModTime(), file)
}

func writeAndServeThumbnail(w http.ResponseWriter, r *http.Request, thumb image.Image, thumbFile string, cacheOK bool) {
	if !cacheOK {
		w.Header().Set("Content-Type", "image/jpeg")
		_ = jpeg.Encode(w, thumb, &jpeg.Options{Quality: 85}) // best effort response stream
		return
	}

	out, err := os.CreateTemp(filepath.Dir(thumbFile), ".thumb-*.tmp")
	if err != nil {
		w.Header().Set("Content-Type", "image/jpeg")
		_ = jpeg.Encode(w, thumb, &jpeg.Options{Quality: 85}) // best effort fallback
		return
	}
	tmpThumb := out.Name()
	err = jpeg.Encode(out, thumb, &jpeg.Options{Quality: 85})
	closeErr := out.Close()
	if err != nil || closeErr != nil {
		_ = os.Remove(tmpThumb) // best effort temp cleanup
		w.Header().Set("Content-Type", "image/jpeg")
		_ = jpeg.Encode(w, thumb, &jpeg.Options{Quality: 85}) // best effort fallback
		return
	}

	if err := os.Rename(tmpThumb, thumbFile); err != nil {
		_ = os.Remove(tmpThumb) // best effort temp cleanup
		w.Header().Set("Content-Type", "image/jpeg")
		_ = jpeg.Encode(w, thumb, &jpeg.Options{Quality: 85}) // best effort fallback
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, thumbFile)
}

func (s *Server) serveExternalThumb(w http.ResponseWriter, r *http.Request, kind media.ThumbKind, fullPath, thumbFile, noneFile string) {
	err := s.thumbs.GenerateExternal(r.Context(), kind, fullPath, thumbFile)
	if err == nil {
		w.Header().Set("Cache-Control", "private, max-age=86400")
		http.ServeFile(w, r, thumbFile)
		return
	}
	if r.Context().Err() != nil {
		return
	}
	if errors.Is(err, media.ErrNoThumb) {
		_ = os.WriteFile(noneFile, nil, 0o644) // best effort negative cache marker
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

	meta, err := media.ProbeVideoContext(r.Context(), fullPath)
	if err != nil {
		diag.LogError("VIDEO", err, "Failed to probe video metadata for %s", relPath)
		ServerError(w, r, "Could not read this video's details", err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(meta) // best effort response write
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

	releaseSlot, err := media.AcquireTranscodeSlot(ctx)
	if err != nil {
		return
	}
	defer releaseSlot()

	canDirectRemux := false
	if quality != "720p" && quality != "480p" {
		if meta, probeErr := media.ProbeVideoContext(ctx, fullPath); probeErr == nil {
			canDirectRemux = meta.CanDirectRemux
		}
	}
	args := media.BuildStreamArgs(fullPath, ss, quality, canDirectRemux)

	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		diag.LogError("VIDEO", err, "Failed to initialize video stream pipe for %s", relPath)
		ServerError(w, r, "Failed to start streaming pipeline", err)
		return
	}
	stderrBuf := media.NewCappedBuffer(16 << 10)
	cmd.Stderr = stderrBuf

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
	_, _ = io.CopyBuffer(w, stdout, buf) // client disconnect terminates stream

	if waitErr := cmd.Wait(); waitErr != nil && ctx.Err() == nil {
		errText := strings.TrimSpace(stderrBuf.String())
		if errText != "" {
			diag.LogWarn("VIDEO", "Video stream transcoder exited early on %s (%v): %s", relPath, waitErr, errText)
		} else if diag.IsVerboseDebug() {
			diag.LogDebug("VIDEO", "ffmpeg streaming error (%v)", waitErr)
		}
	}
}
