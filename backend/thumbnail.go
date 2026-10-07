package main

import (
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Resizes image keeping aspect ratio using smooth box-filter area averaging.
func resizeImage(src image.Image, maxW, maxH int) image.Image {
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

func handleThumbnail(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		writeError(w, r, http.StatusBadRequest, "path parameter required")
		return
	}

	fullPath, err := safePath(relPath)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid path")
		return
	}

	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}

	ext := strings.ToLower(filepath.Ext(fullPath))
	kind := thumbKindFor(ext)
	if kind == thumbNone {
		if ext == ".svg" {
			// Vector images are already small; the browser draws them in <img> (no scripts run there).
			http.Redirect(w, r, "/api/fs/raw?path="+url.QueryEscape(relPath), http.StatusTemporaryRedirect)
			return
		}
		writeError(w, r, http.StatusNotFound, "No preview for this file type")
		return
	}

	// Cache directory for thumbnails
	cacheDir := filepath.Join(rootDir, ".cache", "thumbnails")
	_ = os.MkdirAll(cacheDir, 0755)

	cacheKey := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s_%d_%d", fullPath, info.ModTime().Unix(), info.Size()))))
	thumbFile := filepath.Join(cacheDir, cacheKey+".jpg")
	noneFile := filepath.Join(cacheDir, cacheKey+".none")

	// Check if already cached
	if thumbInfo, err := os.Stat(thumbFile); err == nil && thumbInfo.Size() > 0 {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, thumbFile)
		return
	}
	// A previous attempt found nothing to show (e.g. audio without cover art).
	if _, err := os.Stat(noneFile); err == nil {
		writeError(w, r, http.StatusNotFound, "No preview available")
		return
	}

	if kind != thumbImage {
		serveExternalThumb(w, r, kind, fullPath, thumbFile, noneFile)
		return
	}

	// Open original image
	file, err := os.Open(fullPath)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "Failed to open image")
		return
	}
	defer file.Close()

	// Guard against decompression bombs by checking image dimensions first
	cfg, _, configErr := image.DecodeConfig(file)
	if configErr == nil {
		// Enforce maximum dimension limit of 25 megapixels (e.g. 5000x5000)
		if int64(cfg.Width)*int64(cfg.Height) > 25_000_000 || cfg.Width > 8000 || cfg.Height > 8000 {
			// Oversized image: avoid loading it into RAM here; ffmpeg scales it
			// in a separate process, else the original is served.
			if generateExternalThumb(r.Context(), thumbImage, fullPath, thumbFile) == nil {
				w.Header().Set("Cache-Control", "public, max-age=86400")
				http.ServeFile(w, r, thumbFile)
				return
			}
			w.Header().Set("Cache-Control", "public, max-age=86400")
			http.ServeFile(w, r, fullPath)
			return
		}
	}
	// Rewind file pointer after DecodeConfig
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		writeError(w, r, http.StatusInternalServerError, "Failed to inspect image")
		return
	}

	// Decode image
	var img image.Image
	switch ext {
	case ".jpg", ".jpeg":
		img, err = jpeg.Decode(file)
	case ".png":
		img, err = png.Decode(file)
	case ".gif":
		img, err = gif.Decode(file)
	default:
		img, _, err = image.Decode(file)
	}

	if err != nil {
		// Formats Go cannot decode (WebP, BMP, AVIF, HEIC, TIFF...): try ffmpeg.
		if generateExternalThumb(r.Context(), thumbImage, fullPath, thumbFile) == nil {
			w.Header().Set("Cache-Control", "public, max-age=86400")
			http.ServeFile(w, r, thumbFile)
			return
		}
		// Fallback: serve original file
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, fullPath)
		return
	}

	// Downsample to max 256x256 using smooth box filtering
	thumb := resizeImage(img, 256, 256)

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
		log.Printf("Warning: failed to encode thumbnail: %v", err)
		w.Header().Set("Content-Type", "image/jpeg")
		_ = jpeg.Encode(w, thumb, &jpeg.Options{Quality: 85})
		return
	}

	_ = os.Rename(tmpThumb, thumbFile)

	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, thumbFile)
}
