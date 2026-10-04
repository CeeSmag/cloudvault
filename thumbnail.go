package main

import (
	"crypto/sha256"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Supported image extensions
func isImageFile(ext string) bool {
	ext = strings.ToLower(ext)
	return ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".gif" || ext == ".webp"
}

// Resizes image keeping aspect ratio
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
	for y := 0; y < newH; y++ {
		srcY := int(float64(y) / ratio)
		if srcY >= srcH {
			srcY = srcH - 1
		}
		for x := 0; x < newW; x++ {
			srcX := int(float64(x) / ratio)
			if srcX >= srcW {
				srcX = srcW - 1
			}
			dst.Set(x, y, src.At(bounds.Min.X+srcX, bounds.Min.Y+srcY))
		}
	}
	return dst
}

func handleThumbnail(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		http.Error(w, "path parameter required", http.StatusBadRequest)
		return
	}

	fullPath, err := safePath(relPath)
	if err != nil {
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return
	}

	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}

	ext := strings.ToLower(filepath.Ext(fullPath))
	if !isImageFile(ext) {
		// Non-image files: return SVG icon representation or 404
		http.Redirect(w, r, "/api/fs/raw?path="+r.URL.Query().Get("path"), http.StatusTemporaryRedirect)
		return
	}

	// Cache directory for thumbnails
	cacheDir := filepath.Join(rootDir, ".cache", "thumbnails")
	os.MkdirAll(cacheDir, 0755)

	cacheKey := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s_%d_%d", fullPath, info.ModTime().Unix(), info.Size()))))
	thumbFile := filepath.Join(cacheDir, cacheKey+".jpg")

	// Check if already cached
	if thumbInfo, err := os.Stat(thumbFile); err == nil && thumbInfo.Size() > 0 {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, thumbFile)
		return
	}

	// Open original image
	file, err := os.Open(fullPath)
	if err != nil {
		http.Error(w, "Failed to open image", http.StatusInternalServerError)
		return
	}
	defer file.Close()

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
		// Fallback: serve original file
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, fullPath)
		return
	}

	// Downsample to max 256x256
	thumb := resizeImage(img, 256, 256)

	// Save to cache file
	out, err := os.Create(thumbFile)
	if err != nil {
		w.Header().Set("Content-Type", "image/jpeg")
		jpeg.Encode(w, thumb, &jpeg.Options{Quality: 85})
		return
	}
	err = jpeg.Encode(out, thumb, &jpeg.Options{Quality: 85})
	out.Close()
	if err != nil {
		log.Printf("Warning: failed to encode thumbnail: %v", err)
		w.Header().Set("Content-Type", "image/jpeg")
		jpeg.Encode(w, thumb, &jpeg.Options{Quality: 85})
		return
	}

	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, thumbFile)
}
