package api_test

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFakeTool(t *testing.T, dir, name, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0755); err != nil {
		t.Fatal(err)
	}
}

func TestAPI_ThumbnailsVideoStreamHLSAndArchive(t *testing.T) {
	srv, handler, pass, root := setupTestServer(t)
	defer srv.CloseMedia()
	token := loginAndGetToken(t, handler, pass)

	req := func(method, target string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		return rec
	}

	// Create sample media files (PNG, JPG, GIF, SVG, TXT, corrupt JPG, MKV)
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	img.SetRGBA(0, 0, color.RGBA{R: 255, A: 255})
	var pngBuf, jpgBuf, gifBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)
	_ = jpeg.Encode(&jpgBuf, img, nil)
	_ = gif.Encode(&gifBuf, img, nil)

	_ = os.WriteFile(filepath.Join(root, "pic.png"), pngBuf.Bytes(), 0644)
	_ = os.WriteFile(filepath.Join(root, "pic.jpg"), jpgBuf.Bytes(), 0644)
	_ = os.WriteFile(filepath.Join(root, "pic.gif"), gifBuf.Bytes(), 0644)
	_ = os.WriteFile(filepath.Join(root, "bad.jpg"), []byte("not-a-jpeg"), 0644)
	_ = os.WriteFile(filepath.Join(root, "vec.svg"), []byte("<svg/>"), 0644)
	_ = os.WriteFile(filepath.Join(root, "note.txt"), []byte("hello"), 0644)
	_ = os.WriteFile(filepath.Join(root, "movie.mkv"), []byte("fake-mkv"), 0644)
	_ = os.WriteFile(filepath.Join(root, "empty.mp3"), []byte("no-art"), 0644)
	_ = os.MkdirAll(filepath.Join(root, "folder"), 0755)
	_ = os.WriteFile(filepath.Join(root, "folder", "inside.txt"), []byte("nested"), 0644)

	// Fake ffprobe & ffmpeg on temp PATH
	binDir := t.TempDir()
	writeFakeTool(t, binDir, "ffprobe", `cat <<'EOF'
{"format":{"duration":"8.0","format_name":"matroska","bit_rate":"500000"},"streams":[{"codec_type":"video","codec_name":"h264","pix_fmt":"yuv420p","width":1280,"height":720},{"codec_type":"audio","codec_name":"aac"},{"codec_type":"subtitle","codec_name":"srt","tags":{"language":"en"}}]}
EOF`)
	writeFakeTool(t, binDir, "ffmpeg", `
prev=""
segpat=""
for arg in "$@"; do
  if [ "$prev" = "-hls_segment_filename" ]; then segpat="$arg"; fi
  last="$arg"
  prev="$arg"
done
case "$*" in
  *empty.mp3*) exit 1 ;;
  *-encoders) echo libx264; exit ;;
esac
if [ -n "$segpat" ]; then
  dir=$(dirname "$segpat")
  printf "TSSEG" > "$dir/seg_00000.ts"
  exit 0
fi
if [ "$last" = "pipe:1" ]; then
  case "$*" in
    *webvtt*) printf "WEBVTT\n\n00:00:00.000 --> 00:00:01.000\nSub\n" ;;
    *) printf "MP4STREAM" ;;
  esac
  exit 0
fi
if [ "$last" != "-" ]; then
  printf "JPEGTHUMB" > "$last"
fi
`)
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	// Thumbnail edge & happy paths
	if rec := req(http.MethodGet, "/api/fs/thumbnail"); rec.Code != http.StatusBadRequest {
		t.Fatalf("thumb missing path = %d", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/thumbnail?path=/../escape"); rec.Code != http.StatusBadRequest {
		t.Fatalf("thumb bad path = %d", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/thumbnail?path=/missing.png"); rec.Code != http.StatusNotFound {
		t.Fatalf("thumb missing file = %d", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/thumbnail?path=/vec.svg"); rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("thumb svg = %d, want 307", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/thumbnail?path=/note.txt"); rec.Code != http.StatusNotFound {
		t.Fatalf("thumb txt = %d, want 404", rec.Code)
	}
	for _, p := range []string{"/pic.png", "/pic.jpg", "/pic.gif", "/bad.jpg", "/movie.mkv"} {
		if rec := req(http.MethodGet, "/api/fs/thumbnail?path="+p); rec.Code != http.StatusOK {
			t.Fatalf("thumb %s = %d: %s", p, rec.Code, rec.Body.String())
		}
	}
	// Second request hits cached JPEG on disk
	if rec := req(http.MethodGet, "/api/fs/thumbnail?path=/pic.png"); rec.Code != http.StatusOK {
		t.Fatalf("thumb cached png = %d", rec.Code)
	}
	// External thumb failure writes .none marker; second call hits negative cache
	if rec := req(http.MethodGet, "/api/fs/thumbnail?path=/empty.mp3"); rec.Code != http.StatusNotFound {
		t.Fatalf("thumb empty.mp3 first = %d", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/thumbnail?path=/empty.mp3"); rec.Code != http.StatusNotFound {
		t.Fatalf("thumb empty.mp3 negative-cached = %d", rec.Code)
	}

	// Video info & stream endpoints
	if rec := req(http.MethodGet, "/api/fs/video/info"); rec.Code != http.StatusBadRequest {
		t.Fatalf("video info missing path = %d", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/video/info?path=/missing.mkv"); rec.Code != http.StatusNotFound {
		t.Fatalf("video info missing file = %d", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/video/info?path=/movie.mkv"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"video_codec":"h264"`) {
		t.Fatalf("video info ok = %d %s", rec.Code, rec.Body.String())
	}
	if rec := req(http.MethodGet, "/api/fs/video/stream"); rec.Code != http.StatusBadRequest {
		t.Fatalf("video stream missing path = %d", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/video/stream?path=/missing.mkv"); rec.Code != http.StatusNotFound {
		t.Fatalf("video stream missing file = %d", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/video/stream?path=/movie.mkv&ss=2&quality=720p"); rec.Code != http.StatusOK || rec.Body.String() != "MP4STREAM" {
		t.Fatalf("video stream ok = %d %q", rec.Code, rec.Body.String())
	}

	// HLS playlist, segment, subtitles, and stop
	if rec := req(http.MethodGet, "/api/fs/video/hls/index.m3u8"); rec.Code != http.StatusBadRequest {
		t.Fatalf("hls playlist missing path = %d", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/video/hls/index.m3u8?path=/missing.mkv"); rec.Code != http.StatusNotFound {
		t.Fatalf("hls playlist missing file = %d", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/video/hls/index.m3u8?path=/movie.mkv&quality=720p"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "#EXTM3U") {
		t.Fatalf("hls playlist ok = %d %s", rec.Code, rec.Body.String())
	}
	if rec := req(http.MethodGet, "/api/fs/video/hls/segment"); rec.Code != http.StatusBadRequest {
		t.Fatalf("hls segment missing path = %d", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/video/hls/segment?path=/movie.mkv&seg=-1"); rec.Code != http.StatusBadRequest {
		t.Fatalf("hls segment negative seg = %d", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/video/hls/segment?path=/missing.mkv&seg=0"); rec.Code != http.StatusNotFound {
		t.Fatalf("hls segment missing file = %d", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/video/hls/segment?path=/movie.mkv&quality=720p&seg=0"); rec.Code != http.StatusOK || rec.Body.String() != "TSSEG" {
		t.Fatalf("hls segment ok = %d %q", rec.Code, rec.Body.String())
	}
	if rec := req(http.MethodGet, "/api/fs/video/subtitles"); rec.Code != http.StatusBadRequest {
		t.Fatalf("subtitles missing path = %d", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/video/subtitles?path=/movie.mkv&track=-1"); rec.Code != http.StatusBadRequest {
		t.Fatalf("subtitles bad track = %d", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/video/subtitles?path=/missing.mkv"); rec.Code != http.StatusNotFound {
		t.Fatalf("subtitles missing file = %d", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/video/subtitles?path=/movie.mkv&track=0"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "WEBVTT") {
		t.Fatalf("subtitles ok = %d %q", rec.Code, rec.Body.String())
	}
	if rec := req(http.MethodDelete, "/api/fs/video/hls"); rec.Code != http.StatusBadRequest {
		t.Fatalf("hls stop missing path = %d", rec.Code)
	}
	if rec := req(http.MethodDelete, "/api/fs/video/hls?path=/movie.mkv"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"stopped":1`) {
		t.Fatalf("hls stop ok = %d %s", rec.Code, rec.Body.String())
	}

	// Archive download (files + directories + error paths)
	if rec := req(http.MethodGet, "/api/fs/archive"); rec.Code != http.StatusBadRequest {
		t.Fatalf("archive missing paths = %d", rec.Code)
	}
	if rec := req(http.MethodGet, "/api/fs/archive?paths=/note.txt,/folder"); rec.Code != http.StatusOK {
		t.Fatalf("archive ok = %d: %s", rec.Code, rec.Body.String())
	} else {
		zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
		if err != nil || len(zr.File) < 2 {
			t.Fatalf("archive zip = (%v, %v)", len(zr.File), err)
		}
	}
}

// A server that cannot convert a video says so in one sentence, and never answers 200 with nothing.
func TestAPI_AVideoThatCannotBeConverted(t *testing.T) {
	for ffmpeg, paths := range map[string]map[string]string{
		`[ "$2" != -encoders ] || exit 0; echo 'Unknown encoder' >&2; exit 1`: { // no graphics card, no encoder
			"stream":         "This server cannot convert videos: its ffmpeg has no H.264 encoder",
			"hls/index.m3u8": "This server cannot convert videos: its ffmpeg has no H.264 encoder",
			"hls/segment":    "This server cannot convert videos: its ffmpeg has no H.264 encoder",
		},
		// Fedora and openSUSE leave out HEVC, which iPhones record.
		`case "$*" in *-encoders) echo libx264 ;; *film.avi*) echo '[vist#0:0/hevc @ 0x1] Decoding requested, but no decoder found for: hevc' >&2; exit 1 ;; esac`: {
			"stream":      "This server's ffmpeg cannot read this kind of video: it needs an ffmpeg with HEVC",
			"hls/segment": "This server's ffmpeg cannot read this kind of video: it needs an ffmpeg with HEVC",
		},
		`case "$*" in *-encoders) echo libx264 ;; *film.avi*) echo 'no decoder found for: none' >&2; exit 1 ;; esac`: {"stream": "Failed to run video transcoder"}, // a broken file
	} {
		srv, handler, pass, root := setupTestServer(t) // a server remembers what its ffmpeg can do
		defer srv.CloseMedia()
		token := loginAndGetToken(t, handler, pass)
		bin := t.TempDir()
		writeFakeTool(t, bin, "ffprobe", "exit 1")
		writeFakeTool(t, bin, "ffmpeg", ffmpeg)
		if err := os.WriteFile(filepath.Join(root, "film.avi"), []byte("film"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
		for path, says := range paths {
			r := httptest.NewRequest(http.MethodGet, "/api/fs/video/"+path+"?path=/film.avi&seg=0", nil)
			r.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, r)
			if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), says) || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
				t.Errorf("%s with %q: %d %s", path, ffmpeg, rec.Code, rec.Body)
			}
		}
	}
}
