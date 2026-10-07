package main

import (
	"bytes"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func thumbRequest(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/fs/thumbnail?path="+path, nil)
	w := httptest.NewRecorder()
	handleThumbnail(w, req)
	return w
}

func assertJPEGThumb(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", w.Code, w.Body.String())
	}
	img, err := jpeg.Decode(bytes.NewReader(w.Body.Bytes()))
	if err != nil {
		t.Fatalf("thumbnail is not a JPEG: %v", err)
	}
	b := img.Bounds()
	if b.Dx() > thumbSize*2 || b.Dy() > thumbSize*2 || b.Dx() == 0 {
		t.Fatalf("thumbnail size %dx%d out of range", b.Dx(), b.Dy())
	}
}

func setupThumbRoot(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old := rootDir
	rootDir = dir
	t.Cleanup(func() { rootDir = old })
	return dir
}

func TestThumbnailVideo(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := setupThumbRoot(t)
	// A 1-second clip: shorter than the preferred seek point, so this also
	// covers the fall back to the first frame.
	src := filepath.Join(dir, "clip.mp4")
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=640x360:rate=10:duration=1",
		"-pix_fmt", "yuv420p", src).CombinedOutput(); err != nil {
		t.Fatalf("make test video: %v %s", err, out)
	}
	assertJPEGThumb(t, thumbRequest(t, "/clip.mp4"))
	// Second request is served from the cache.
	assertJPEGThumb(t, thumbRequest(t, "/clip.mp4"))
}

func TestThumbnailPDF(t *testing.T) {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		t.Skip("pdftoppm not installed")
	}
	dir := setupThumbRoot(t)
	pdf := "%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj 2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj " +
		"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 280]>>endobj\ntrailer<</Root 1 0 R>>"
	if err := os.WriteFile(filepath.Join(dir, "doc.pdf"), []byte(pdf), 0644); err != nil {
		t.Fatal(err)
	}
	assertJPEGThumb(t, thumbRequest(t, "/doc.pdf"))
}

func TestThumbnailNothingToShow(t *testing.T) {
	dir := setupThumbRoot(t)
	_ = os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hi"), 0644)
	if w := thumbRequest(t, "/notes.txt"); w.Code != http.StatusNotFound {
		t.Fatalf("text file: status = %d, want 404", w.Code)
	}

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return
	}
	// Audio without cover art: 404, remembered so ffmpeg is not run again.
	src := filepath.Join(dir, "tone.mp3")
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "sine=duration=1", src).CombinedOutput(); err != nil {
		t.Fatalf("make test audio: %v %s", err, out)
	}
	if w := thumbRequest(t, "/tone.mp3"); w.Code != http.StatusNotFound {
		t.Fatalf("audio without cover: status = %d, want 404", w.Code)
	}
	marks, _ := filepath.Glob(filepath.Join(dir, ".cache", "thumbnails", "*.none"))
	if len(marks) != 1 {
		t.Fatalf("expected the missing preview to be remembered, got %v", marks)
	}
}
