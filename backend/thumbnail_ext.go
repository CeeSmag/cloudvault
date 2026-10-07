package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Thumbnails for files Go cannot decode itself: a frame from a video, the
// first page of a PDF, the cover art of an audio file, and image formats
// such as WebP/HEIC/AVIF. They are made by ffmpeg / pdftoppm in a separate
// process (bounded in time and concurrency) and cached like image thumbnails.

type thumbKind int

const (
	thumbNone thumbKind = iota
	thumbImage
	thumbVideo
	thumbAudio
	thumbPDF
)

const thumbSize = 256

var thumbExts = map[string]thumbKind{
	".jpg": thumbImage, ".jpeg": thumbImage, ".png": thumbImage, ".gif": thumbImage,
	".webp": thumbImage, ".bmp": thumbImage, ".tif": thumbImage, ".tiff": thumbImage,
	".avif": thumbImage, ".heic": thumbImage, ".heif": thumbImage,
	".mp4": thumbVideo, ".m4v": thumbVideo, ".mov": thumbVideo, ".mkv": thumbVideo,
	".webm": thumbVideo, ".avi": thumbVideo, ".flv": thumbVideo, ".wmv": thumbVideo,
	".mpg": thumbVideo, ".mpeg": thumbVideo, ".ts": thumbVideo, ".3gp": thumbVideo,
	".mp3": thumbAudio, ".m4a": thumbAudio, ".flac": thumbAudio, ".ogg": thumbAudio,
	".opus": thumbAudio, ".aac": thumbAudio, ".wav": thumbAudio,
	".pdf": thumbPDF,
}

func thumbKindFor(ext string) thumbKind {
	return thumbExts[strings.ToLower(ext)]
}

// At most two thumbnail processes at a time, so scrolling a folder of
// videos cannot swamp the CPU; the rest wait their turn (or give up when
// the browser cancels the request).
var thumbSlots = make(chan struct{}, 2)

const thumbTimeout = 30 * time.Second

var errNoThumb = errors.New("no thumbnail")

// serveExternalThumb generates (or reports the absence of) a thumbnail for a
// video, audio or PDF file. A file with nothing to show is remembered via
// noneFile so it is not retried on every listing.
func serveExternalThumb(w http.ResponseWriter, r *http.Request, kind thumbKind, fullPath, thumbFile, noneFile string) {
	err := generateExternalThumb(r.Context(), kind, fullPath, thumbFile)
	if err == nil {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, thumbFile)
		return
	}
	if r.Context().Err() != nil {
		return // the browser stopped waiting (scrolled away / navigated)
	}
	if errors.Is(err, errNoThumb) {
		_ = os.WriteFile(noneFile, nil, 0644)
	}
	writeError(w, r, http.StatusNotFound, "No preview available")
}

// generateExternalThumb writes a JPEG thumbnail of fullPath to thumbFile.
// It returns errNoThumb when the tool ran but produced nothing (no frames,
// no cover art, unreadable PDF) and another error when the tool is missing,
// timed out or the request was cancelled (worth retrying later).
func generateExternalThumb(ctx context.Context, kind thumbKind, fullPath, thumbFile string) error {
	select {
	case thumbSlots <- struct{}{}:
		defer func() { <-thumbSlots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, thumbTimeout)
	defer cancel()

	tmp := thumbFile + ".tmp." + strconv.Itoa(os.Getpid()) + "." + strconv.FormatInt(time.Now().UnixNano(), 36)
	defer os.Remove(tmp)

	var err error
	switch kind {
	case thumbPDF:
		err = pdfThumb(ctx, fullPath, tmp)
	case thumbVideo:
		// A frame a few seconds in is more telling than a black first frame;
		// very short clips have no frame there, so fall back to the start.
		if err = ffmpegThumb(ctx, fullPath, tmp, "3"); err != nil && ctx.Err() == nil {
			err = ffmpegThumb(ctx, fullPath, tmp, "")
		}
	default: // images and audio cover art
		err = ffmpegThumb(ctx, fullPath, tmp, "")
	}
	if err != nil {
		return err
	}
	if st, statErr := os.Stat(tmp); statErr != nil || st.Size() == 0 {
		return errNoThumb
	}
	return os.Rename(tmp, thumbFile)
}

func ffmpegThumb(ctx context.Context, src, dst, seek string) error {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return err
	}
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error",
		// Only read the local file: a crafted playlist must not make ffmpeg fetch URLs.
		"-protocol_whitelist", "file"}
	if seek != "" {
		args = append(args, "-ss", seek)
	}
	args = append(args,
		"-i", "file:"+src,
		"-map", "0:v:0", "-frames:v", "1", "-an",
		"-vf", "scale="+strconv.Itoa(thumbSize)+":"+strconv.Itoa(thumbSize)+":force_original_aspect_ratio=decrease:force_divisible_by=2",
		"-q:v", "4", "-f", "image2", "-c:v", "mjpeg", "-y", dst)
	if err := exec.CommandContext(ctx, bin, args...).Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errNoThumb
	}
	return nil
}

func pdfThumb(ctx context.Context, src, dst string) error {
	bin, err := exec.LookPath("pdftoppm")
	if err != nil {
		return err
	}
	// pdftoppm appends ".jpg" to the output prefix.
	prefix := strings.TrimSuffix(dst, filepath.Ext(dst)) + ".pdfthumb"
	out := prefix + ".jpg"
	defer os.Remove(out)
	cmd := exec.CommandContext(ctx, bin, "-f", "1", "-l", "1", "-singlefile",
		"-jpeg", "-jpegopt", "quality=85", "-scale-to", strconv.Itoa(thumbSize*2), src, prefix)
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errNoThumb
	}
	return os.Rename(out, dst)
}
