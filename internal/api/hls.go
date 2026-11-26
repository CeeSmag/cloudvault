package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"cloudvault/internal/auth"
	"cloudvault/internal/diag"
	"cloudvault/internal/media"
)

// CloseMedia stops active HLS transcoding sessions and releases their janitor.
func (s *Server) CloseMedia() {
	if s.hls != nil {
		s.hls.Close()
	}
}

func (s *Server) handleHLSPlaylist(w http.ResponseWriter, r *http.Request) {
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
	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		WriteErrorCode(w, r, http.StatusNotFound, "File not found", "not_found")
		return
	}

	quality := media.NormalizeHLSQuality(r.URL.Query().Get("quality"))
	meta, err := media.ProbeVideo(fullPath)
	if err != nil {
		diag.LogError("VIDEO", err, "Failed to read video metadata for HLS playlist: %s", relPath)
		ServerError(w, r, "Could not read video details for streaming", err)
		return
	}

	cacheRoot := filepath.Join(s.storage.RootDir(), ".cache")
	playlist, err := s.hls.PreparePlaylist(
		cacheRoot, relPath, fullPath, quality, s.config().HardwareAccel,
		auth.ClientIP(r), info, meta, s.storage.CacheRoom,
	)
	if err != nil {
		if errors.Is(err, media.ErrCacheNoRoom) {
			writeVideoNoRoom(w, r, relPath)
			return
		}
		ServerError(w, r, "Could not initialize video stream session", err)
		return
	}

	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte(playlist)) // best effort HTTP response write
}

func (s *Server) handleHLSSegment(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		WriteError(w, r, http.StatusBadRequest, "Path is required")
		return
	}
	seg, err := strconv.Atoi(r.URL.Query().Get("seg"))
	if err != nil || seg < 0 {
		WriteError(w, r, http.StatusBadRequest, "Valid segment index is required")
		return
	}
	fullPath, err := s.storage.SafePath(relPath)
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}
	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		WriteErrorCode(w, r, http.StatusNotFound, "File not found", "not_found")
		return
	}

	quality := media.NormalizeHLSQuality(r.URL.Query().Get("quality"))
	// Probe failure degrades to default metadata; segment generation still works.
	meta, _ := media.ProbeVideo(fullPath)
	cacheRoot := filepath.Join(s.storage.RootDir(), ".cache")

	segFile, err := s.hls.EnsureSegment(
		r.Context(), cacheRoot, relPath, fullPath, quality, s.config().HardwareAccel,
		auth.ClientIP(r), seg, info, meta, s.storage.CacheRoom,
	)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		if errors.Is(err, media.ErrCacheNoRoom) {
			writeVideoNoRoom(w, r, relPath)
			return
		}
		ServerError(w, r, "Failed to generate video segment", err)
		return
	}

	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, segFile)
}

func (s *Server) handleHLSStop(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		WriteError(w, r, http.StatusBadRequest, "Path is required")
		return
	}

	stopped := s.hls.StopPath(relPath)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{ // best effort response write
		"success": true,
		"stopped": stopped,
	})
}

func (s *Server) handleVideoSubtitles(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		WriteError(w, r, http.StatusBadRequest, "Path is required")
		return
	}
	trackIdx := 0
	if trackStr := r.URL.Query().Get("track"); trackStr != "" {
		parsed, err := strconv.Atoi(trackStr)
		if err != nil || parsed < 0 {
			WriteError(w, r, http.StatusBadRequest, "Invalid subtitle track index")
			return
		}
		trackIdx = parsed
	}
	fullPath, err := s.storage.SafePath(relPath)
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}
	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		WriteErrorCode(w, r, http.StatusNotFound, "File not found", "not_found")
		return
	}

	out, err := media.ExtractSubtitles(r.Context(), fullPath, trackIdx)
	if err != nil {
		if r.Context().Err() == nil {
			diag.LogWarn("VIDEO", "Failed to extract subtitle track %d from %s: %v", trackIdx, relPath, err)
		}
		if errors.Is(err, media.ErrFFmpegUnavailable) {
			WriteError(w, r, http.StatusNotFound, "Subtitle extractor unavailable")
			return
		}
		WriteError(w, r, http.StatusNotFound, "Subtitle track could not be extracted")
		return
	}

	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(out) // best effort response write
}

func writeVideoNoRoom(w http.ResponseWriter, r *http.Request, relPath string) {
	diag.LogWarn("VIDEO", "Not enough free disk space to prepare %s for streaming", relPath)
	WriteErrorCode(w, r, http.StatusInsufficientStorage, "Not enough free disk space on the server to prepare this video", "insufficient_storage")
}
