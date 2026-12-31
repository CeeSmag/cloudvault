package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cloudvault/internal/diag"
	"cloudvault/internal/media"
	"cloudvault/internal/storage"
)

const thumbCacheHeadroom = 16 << 20

// resolveMediaFile resolves a non-directory media target addressed by either
// ?path= or ?id= (`ops-by-id`), writing the appropriate HTTP error on failure.
func (s *Server) resolveMediaFile(w http.ResponseWriter, r *http.Request, missingMsg string) (relPath, fullPath string, info os.FileInfo, ok bool) {
	relPath = r.URL.Query().Get("path")
	if id := queryID(r); id != "" {
		if pathAndID(w, r, relPath != "", id) || !s.checkIDs(w, r, id) {
			return "", "", nil, false
		}
		err := s.storage.WithItem(id, func(rel, full string) error {
			fi, serr := s.storage.StatFull(full)
			if serr != nil {
				return serr
			}
			relPath, fullPath, info = rel, full, fi
			return nil
		})
		if err != nil {
			if isNotFound(err) && !errors.Is(err, storage.ErrNotFound) {
				err = storage.ErrIDStale
			}
			WriteFSError(w, r, err, "File not found")
			return "", "", nil, false
		}
		if info.IsDir() {
			WriteErrorCode(w, r, http.StatusNotFound, "File not found", "not_found")
			return "", "", nil, false
		}
		return relPath, fullPath, info, true
	}

	if relPath == "" {
		WriteError(w, r, http.StatusBadRequest, missingMsg)
		return "", "", nil, false
	}
	var err error
	fullPath, err = s.storage.SafePath(relPath)
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid path")
		return "", "", nil, false
	}
	info, err = s.storage.StatFull(fullPath)
	if err != nil || info.IsDir() {
		WriteErrorCode(w, r, http.StatusNotFound, "File not found", "not_found")
		return "", "", nil, false
	}
	return relPath, fullPath, info, true
}

func (s *Server) handleThumbnail(w http.ResponseWriter, r *http.Request) {
	relPath, fullPath, info, ok := s.resolveMediaFile(w, r, "path parameter required")
	if !ok {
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

	thumb, err := media.DecodeAndResizeImage(file, ext)
	if err != nil {
		s.serveFallbackImageThumb(w, r, file, fullPath, thumbFile, cacheOK)
		return
	}
	if cacheOK && media.WriteThumbnailCache(thumb, thumbFile) == nil {
		w.Header().Set("Cache-Control", "private, max-age=86400")
		http.ServeFile(w, r, thumbFile)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	_ = media.EncodeThumbnailJPEG(w, thumb) // best effort fallback response stream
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
	relPath, fullPath, _, ok := s.resolveMediaFile(w, r, "Path is required")
	if !ok {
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
	relPath, fullPath, _, ok := s.resolveMediaFile(w, r, "Path is required")
	if !ok {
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

	res, err := media.StreamVideo(ctx, w, fullPath, ss, quality, func() {
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Cache-Control", "no-cache, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
	})
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		diag.LogError("VIDEO", err, "Failed to start video stream transcoder for %s", relPath)
		ServerError(w, r, videoTrouble("Failed to run video transcoder", err), err)
		return
	}
	if res.WaitErr != nil {
		if res.Stderr != "" {
			diag.LogWarn("VIDEO", "Video stream transcoder exited early on %s (%v): %s", relPath, res.WaitErr, res.Stderr)
		} else if diag.IsVerboseDebug() {
			diag.LogDebug("VIDEO", "ffmpeg streaming error (%v)", res.WaitErr)
		}
	}
}
