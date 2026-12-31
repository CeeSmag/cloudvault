package media

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func installFakeTool(t *testing.T, binDir, name, script string) {
	t.Helper()
	p := filepath.Join(binDir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0755); err != nil {
		t.Fatal(err)
	}
}

func TestMedia_DevicesAndSysfsClassification(t *testing.T) {
	// Zero-value DeviceDetector defaults + empty/missing ffmpeg
	dEmpty := &DeviceDetector{
		drmSysRoot: t.TempDir(),
		driDevRoot: t.TempDir(),
		lookPath:   func(string) (string, error) { return "", errors.New("not found") },
	}
	if devs := dEmpty.Detect(); len(devs) != 1 || devs[0].ID != "cpu" {
		t.Fatalf("missing ffmpeg Detect = %+v", devs)
	}
	if res := dEmpty.Resolve("auto"); res.Device.ID != "cpu" {
		t.Fatalf("Resolve(auto) = %+v", res)
	}

	// Build a fake sysfs DRM layout covering Nvidia (nvenc + vaapi fallback), AMD dGPU (class 0x0380) & iGPU (single PCI slot & 00:08.1), Intel dGPU (local_mem_size, mem_info_vram_total, multi-slot) & iGPU (vaapi + qsv fallback)
	drm := t.TempDir()
	dri := t.TempDir()
	mkNode := func(name, pciPath, vendor string, extra map[string]string) {
		devDir := filepath.Join(drm, "pci", pciPath)
		if err := os.MkdirAll(devDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(devDir, "vendor"), []byte(vendor+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		for k, v := range extra {
			if err := os.WriteFile(filepath.Join(devDir, k), []byte(v+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
		}
		nodeDir := filepath.Join(drm, name)
		if err := os.MkdirAll(nodeDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(devDir, filepath.Join(nodeDir, "device")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dri, name), nil, 0644); err != nil {
			t.Fatal(err)
		}
	}

	mkNode("card0", "0000:00:02.0", "0x8086", nil) // ignored (not renderD*)
	mkNode("renderD128", "0000:00:02.0", "0x8086", nil)
	mkNode("renderD129", "0000:00:01.0/0000:01:00.0", "0x10de", nil)
	mkNode("renderD130", "0000:00:03.0/0000:03:00.0", "0x1002", map[string]string{"class": "0x038000"})
	mkNode("renderD131", "0000:00:08.1/0000:04:00.0", "0x1002", nil)
	mkNode("renderD132", "0000:00:05.0/0000:05:00.0", "0x8086", map[string]string{"local_mem_size": "4294967296"})
	mkNode("renderD133", "0000:00:06.0", "0x9999", nil) // unknown vendor

	dFull := &DeviceDetector{
		drmSysRoot: drm,
		driDevRoot: dri,
		lookPath:   func(string) (string, error) { return "/bin/ffmpeg", nil },
		probeFn: func(_, enc, node string) bool {
			// Exercise Intel QSV fallback on renderD128 and Nvidia VAAPI fallback on renderD129
			if strings.HasSuffix(node, "renderD128") {
				return enc == "qsv"
			}
			if strings.HasSuffix(node, "renderD129") {
				return enc == "vaapi"
			}
			return true
		},
	}
	devs := dFull.Detect()
	if len(devs) < 5 {
		t.Fatalf("expected >=5 detected devices, got %+v", devs)
	}

	// Standalone NVENC fallback when no nvidia renderD node exists
	dStandalone := &DeviceDetector{
		drmSysRoot: t.TempDir(),
		driDevRoot: t.TempDir(),
		lookPath:   func(string) (string, error) { return "/bin/ffmpeg", nil },
		probeFn:    func(_, enc, _ string) bool { return enc == "nvenc" },
	}
	if sdevs := dStandalone.Detect(); len(sdevs) != 2 || sdevs[0].ID != "nvidia-dgpu" {
		t.Fatalf("standalone NVENC Detect = %+v", sdevs)
	}

	// Direct AMD/Intel discrete heuristics + invalid PCI slots
	if !isIntelDiscrete(t.TempDir(), []string{"0000:00:01.0", "0000:01:00.0"}) {
		t.Fatal("multi-slot Intel should be discrete")
	}
	vramDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(vramDir, "mem_info_vram_total"), []byte("4294967296\n"), 0644)
	if !isIntelDiscrete(vramDir, []string{"0000:00:02.0"}) {
		t.Fatal("Intel with vram > 0 should be discrete")
	}
	if !isAMDDiscrete(vramDir, []string{"0000:00:01.0", "0000:01:00.0"}) {
		t.Fatal("AMD with >2GiB VRAM should be discrete")
	}
	if isAMDDiscrete(t.TempDir(), []string{"0000:00:02.0"}) {
		t.Fatal("single-slot AMD should be iGPU")
	}
	if isPCISlot("not-a-slot") || isPCISlot("0000:zz:00.0") || !isPCISlot("0000:0a:1f.0") {
		t.Fatal("isPCISlot mismatch")
	}

	// probeHWEncoderOnNode with fake ffmpeg binary
	binDir := t.TempDir()
	installFakeTool(t, binDir, "ffmpeg", "exit 0")
	fakeFFmpeg := filepath.Join(binDir, "ffmpeg")
	renderFile := filepath.Join(t.TempDir(), "renderD128")
	_ = os.WriteFile(renderFile, nil, 0644)
	if !probeHWEncoderOnNode(fakeFFmpeg, "nvenc", "") ||
		!probeHWEncoderOnNode(fakeFFmpeg, "vaapi", renderFile) ||
		!probeHWEncoderOnNode(fakeFFmpeg, "qsv", "") ||
		probeHWEncoderOnNode(fakeFFmpeg, "unknown", "") ||
		probeHWEncoderOnNode(fakeFFmpeg, "vaapi", filepath.Join(t.TempDir(), "missing")) {
		t.Fatal("probeHWEncoderOnNode results mismatch")
	}

	// ResolveDevice & BuildFallbackChain legacy aliases & fallback
	if r := ResolveDevice("cpu", nil); r.Device.ID != "cpu" {
		t.Fatalf("ResolveDevice(cpu, nil) = %+v", r)
	}
	if r := ResolveDevice("vaapi", devs); r.Fallback {
		t.Fatalf("ResolveDevice(vaapi) unexpected fallback: %+v", r)
	}
	if r := ResolveDevice("qsv", devs); r.Fallback {
		t.Fatalf("ResolveDevice(qsv) unexpected fallback: %+v", r)
	}
	if r := ResolveDevice("amd", devs); r.Fallback {
		t.Fatalf("ResolveDevice(amd) unexpected fallback: %+v", r)
	}
	if r := ResolveDevice("nonexistent", devs); !r.Fallback {
		t.Fatalf("ResolveDevice(nonexistent) expected fallback: %+v", r)
	}
	_, chain := BuildFallbackChain("amd-dgpu", devs)
	if len(chain) != 2 || chain[1].ID != "cpu" {
		t.Fatalf("BuildFallbackChain manual = %+v", chain)
	}
}

func TestMedia_ProbeThumbAndSubtitles(t *testing.T) {
	// MP4 faststart with 64-bit extended atom size, zero size, and missing file
	tmp := t.TempDir()
	mp4Ext := filepath.Join(tmp, "ext64.mp4")
	buf := make([]byte, 0, 32)
	// Atom 1: size=1 (extended 64-bit size = 16 bytes -> offset 0), type="ftyp"
	var hdr [16]byte
	binary.BigEndian.PutUint32(hdr[0:4], 1)
	copy(hdr[4:8], "ftyp")
	binary.BigEndian.PutUint64(hdr[8:16], 16)
	buf = append(buf, hdr[:]...)
	// Atom 2: size=8, type="moov"
	var moov [8]byte
	binary.BigEndian.PutUint32(moov[0:4], 8)
	copy(moov[4:8], "moov")
	buf = append(buf, moov[:]...)
	_ = os.WriteFile(mp4Ext, buf, 0644)
	if !IsMP4FastStart(mp4Ext) {
		t.Fatal("expected faststart true for 64-bit ftyp + moov")
	}

	mp4Zero := filepath.Join(tmp, "zero.mp4")
	var zeroAtom [8]byte
	copy(zeroAtom[4:8], "free")
	_ = os.WriteFile(mp4Zero, zeroAtom[:], 0644)
	if IsMP4FastStart(mp4Zero) || IsMP4FastStart(filepath.Join(tmp, "missing.mp4")) {
		t.Fatal("expected faststart false for zero-size atom or missing file")
	}

	// ResizeImage: no-op when within bounds + downscale with avgBox
	small := image.NewRGBA(image.Rect(0, 0, 10, 10))
	if ResizeImage(small, 20, 20) != small {
		t.Fatal("small image should be returned unchanged")
	}
	big := image.NewRGBA(image.Rect(0, 0, 40, 20))
	big.SetRGBA(0, 0, color.RGBA{R: 200, G: 100, B: 50, A: 255})
	resized := ResizeImage(big, 10, 10)
	if resized.Bounds().Dx() != 10 || resized.Bounds().Dy() != 5 {
		t.Fatalf("resized bounds = %v, want 10x5", resized.Bounds())
	}
	if c := avgBox(small, 0, 0, 0, 0, 0, 0); c != (color.RGBA{}) {
		t.Fatalf("empty avgBox = %+v", c)
	}

	// Fake PATH with ffprobe, ffmpeg, pdftoppm
	binDir := t.TempDir()
	installFakeTool(t, binDir, "ffprobe", `cat <<'EOF'
{"format":{"duration":"12.5","format_name":"mov,mp4","bit_rate":"1000000"},"streams":[{"codec_type":"video","codec_name":"h264","profile":"High","pix_fmt":"yuv420p","width":1920,"height":1080},{"codec_type":"audio","codec_name":"aac"},{"codec_type":"subtitle","codec_name":"srt","tags":{"language":"en","title":"English"}}]}
EOF`)
	installFakeTool(t, binDir, "ffmpeg", `
for arg in "$@"; do last="$arg"; done
if [ "$last" = "pipe:1" ]; then
  printf "WEBVTT\n\n00:00:00.000 --> 00:00:01.000\nHi\n"
  exit 0
fi
printf "JPEGDATA" > "$last"
`)
	installFakeTool(t, binDir, "pdftoppm", `
for arg in "$@"; do last="$arg"; done
printf "PDFJPEG" > "${last}.jpg"
`)
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	meta, err := ProbeVideo(mp4Ext)
	if err != nil || !meta.CanDirectPlay || len(meta.Subtitles) != 1 {
		t.Fatalf("ProbeVideo = (%+v, %v)", meta, err)
	}
	if vtt, err := ExtractSubtitles(context.Background(), mp4Ext, 0); err != nil || !strings.Contains(string(vtt), "WEBVTT") {
		t.Fatalf("ExtractSubtitles = (%q, %v)", string(vtt), err)
	}

	// Thumbnailer: image/audio/video/pdf + canceled context
	th := NewThumbnailer(0)
	outVideo := filepath.Join(tmp, "v.jpg")
	if err := th.GenerateExternal(context.Background(), ThumbVideo, mp4Ext, outVideo); err != nil {
		t.Fatalf("GenerateExternal video: %v", err)
	}
	outPDF := filepath.Join(tmp, "p.jpg")
	if err := th.GenerateExternal(context.Background(), ThumbPDF, mp4Ext, outPDF); err != nil {
		t.Fatalf("GenerateExternal pdf: %v", err)
	}
	outAudio := filepath.Join(tmp, "a.jpg")
	if err := th.GenerateExternal(context.Background(), ThumbAudio, mp4Ext, outAudio); err != nil {
		t.Fatalf("GenerateExternal audio: %v", err)
	}

	// Canceled context when all slots are busy returns context.Canceled
	th1 := NewThumbnailer(1)
	th1.slots <- struct{}{}
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := th1.GenerateExternal(cctx, ThumbVideo, mp4Ext, filepath.Join(tmp, "c.jpg")); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled GenerateExternal err = %v", err)
	}
	<-th1.slots

	// Missing binaries in PATH -> graceful fallbacks / errors
	t.Setenv("PATH", t.TempDir())
	if _, err := ExtractSubtitles(context.Background(), mp4Ext, 0); !errors.Is(err, ErrFFmpegUnavailable) {
		t.Fatalf("missing ffmpeg ExtractSubtitles err = %v", err)
	}
	if fallbackMeta, err := ProbeVideo(filepath.Join(tmp, "clip.mkv")); err != nil || !fallbackMeta.NeedsStream {
		t.Fatalf("missing ffprobe mkv = (%+v, %v)", fallbackMeta, err)
	}
	if fallbackMP4, err := ProbeVideo(filepath.Join(tmp, "clip.mp4")); err != nil || !fallbackMP4.CanDirectPlay {
		t.Fatalf("missing ffprobe mp4 = (%+v, %v)", fallbackMP4, err)
	}
	if err := th.GenerateExternal(context.Background(), ThumbPDF, mp4Ext, filepath.Join(tmp, "nopdf.jpg")); err == nil {
		t.Fatal("expected error when pdftoppm is missing")
	}
}

func TestMedia_HLSLifecycleFallbackAndWatchRoom(t *testing.T) {
	// Fake ffmpeg that writes seg_00000.ts into the cache directory extracted from -hls_segment_filename
	binDir := t.TempDir()
	installFakeTool(t, binDir, "ffmpeg", `
[ "$2" != -encoders ] || echo libx264
prev=""
segpat=""
for arg in "$@"; do
  if [ "$prev" = "-hls_segment_filename" ]; then segpat="$arg"; fi
  prev="$arg"
done
if [ -n "$segpat" ]; then
  dir=$(dirname "$segpat")
  printf "TSDATA" > "$dir/seg_00000.ts"
fi
exit 0
`)
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	tmp := t.TempDir()
	videoPath := filepath.Join(tmp, "movie.mkv")
	if err := os.WriteFile(videoPath, []byte("fake-mkv"), 0644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(videoPath)
	if err != nil {
		t.Fatal(err)
	}

	var registered, cleaned int
	mgr := NewHLSManager(HLSOptions{
		Devices: &DeviceDetector{
			drmSysRoot: t.TempDir(),
			driDevRoot: t.TempDir(),
			lookPath:   func(string) (string, error) { return "", errors.New("cpu only") },
		},
		RegisterStream: func(id, path, clientIP, quality string) func() {
			registered++
			return func() { cleaned++ }
		},
		LogWarn:        func(string, ...any) {},
		LogError:       func(error, string, ...any) {},
		LogDebug:       func(string, ...any) {},
		RoomCheckEvery: 10 * time.Millisecond,
	})
	defer mgr.Close()

	// PreparePlaylist + EnsureSegment happy path + cache hit
	m3u8, err := mgr.PreparePlaylist(tmp, "/movie.mkv", videoPath, "720p", "auto", "127.0.0.1", info, VideoMetadata{Duration: 12}, func() int64 { return 1 << 30 })
	if err != nil || !strings.Contains(m3u8, "#EXTM3U") {
		t.Fatalf("PreparePlaylist = (%q, %v)", m3u8, err)
	}
	segPath, err := mgr.EnsureSegment(context.Background(), tmp, "/movie.mkv", videoPath, "720p", "auto", "127.0.0.1", 0, info, VideoMetadata{Duration: 12}, func() int64 { return 1 << 30 })
	if err != nil || !strings.HasSuffix(segPath, "seg_00000.ts") {
		t.Fatalf("EnsureSegment = (%q, %v)", segPath, err)
	}
	// Second call hits fast segment-on-disk path
	if segPath2, err := mgr.EnsureSegment(context.Background(), tmp, "/movie.mkv", videoPath, "720p", "auto", "127.0.0.1", 0, info, VideoMetadata{Duration: 12}, func() int64 { return 1 << 30 }); err != nil || segPath2 != segPath {
		t.Fatalf("EnsureSegment cached = (%q, %v)", segPath2, err)
	}

	// Exercise buildHLSFFmpegArgs across all encoders & qualities
	for _, enc := range []string{"nvenc", "vaapi", "qsv", "cpu"} {
		for _, q := range []string{"original", "720p", "480p"} {
			args := buildHLSFFmpegArgs(videoPath, tmp, q, Device{Encoder: enc}, 2, 8.0, 80.0)
			if len(args) == 0 {
				t.Fatalf("empty args for %s/%s", enc, q)
			}
		}
	}

	// Test advanceFallbackDeviceLocked + handleSegmentFailure + reapIdleSessions
	sess := &hlsSession{
		mgr:           mgr,
		relPath:       "movie.mkv",
		cacheDir:      t.TempDir(),
		hwDevice:      Device{ID: "nvidia-dgpu", Name: "Nvidia", Encoder: "nvenc"},
		fallbackChain: []Device{{ID: "nvidia-dgpu", Name: "Nvidia", Encoder: "nvenc"}, CPUDevice()},
		lastAccess:    time.Now().Add(-10 * time.Minute),
	}
	for _, said := range []string{
		"Decoding requested, but no decoder found for: hevc",                                 // ffmpeg, as on Fedora
		`Decoding was requested, but this build of ffmpeg does not include a "hevc" decoder`, // openSUSE's own words
	} {
		sess.lastErr = "[vist#0:0/hevc @ 0x1] " + said + "\nError opening output file"
		if _, err := sess.handleSegmentFailure(0, sess.hwDevice); !errors.Is(err, NoDecoder("hevc")) || sess.hwDevice.ID != "nvidia-dgpu" {
			t.Fatalf("no encoder can help a video that ffmpeg does not read: %v, %+v", err, sess.hwDevice)
		}
	}
	sess.lastErr = "nvenc init failed"
	if retry, err := sess.handleSegmentFailure(0, sess.hwDevice); err != nil || !retry || sess.hwDevice.ID != "cpu" {
		t.Fatalf("first fallback = (%v, %v, %+v)", retry, err, sess.hwDevice)
	}
	if retry, err := sess.handleSegmentFailure(0, sess.hwDevice); err != nil || retry {
		t.Fatalf("exhausted fallback = (%v, %v)", retry, err)
	}
	sess.noRoom = true
	if _, err := sess.handleSegmentFailure(0, sess.hwDevice); !errors.Is(err, ErrCacheNoRoom) {
		t.Fatalf("noRoom handleSegmentFailure err = %v", err)
	}

	mgr.mu.Lock()
	mgr.sessions["idle-test"] = sess
	mgr.mu.Unlock()
	mgr.reapIdleSessions()

	// Closed manager refuses new sessions; double Close is idempotent.
	mgr.Close()
	mgr.Close()
	if _, err := mgr.PreparePlaylist(tmp, "/movie.mkv", videoPath, "480p", "auto", "127.0.0.1", info, VideoMetadata{Duration: 8}, nil); err == nil {
		t.Fatal("expected error after Close")
	}
	if registered == 0 || cleaned == 0 {
		t.Fatalf("expected stream registration/cleanup, got reg=%d clean=%d", registered, cleaned)
	}
}
