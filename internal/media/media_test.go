package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClassifyDRMDeviceAndMultiGPUPriority(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	drmRoot := filepath.Join(tmp, "sys", "class", "drm")
	driRoot := filepath.Join(tmp, "dev", "dri")
	pciRoot := filepath.Join(tmp, "sys", "devices", "pci0000:00")

	for _, dir := range []string{drmRoot, driRoot} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// renderD128: Intel iGPU on root bus 00 (0000:00:02.0)
	intelPCIDir := filepath.Join(pciRoot, "0000:00:02.0")
	if err := os.MkdirAll(intelPCIDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(intelPCIDir, "vendor"), []byte("0x8086\n"), 0o644)
	_ = os.WriteFile(filepath.Join(intelPCIDir, "class"), []byte("0x030000\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(drmRoot, "renderD128"), 0o755)
	_ = os.Symlink(intelPCIDir, filepath.Join(drmRoot, "renderD128", "device"))
	_ = os.WriteFile(filepath.Join(driRoot, "renderD128"), []byte{}, 0o644)

	// renderD129: AMD dGPU behind PCIe bridge with 8 GiB VRAM
	amdDGPU := filepath.Join(pciRoot, "0000:00:01.1", "0000:01:00.0")
	if err := os.MkdirAll(amdDGPU, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(amdDGPU, "vendor"), []byte("0x1002\n"), 0o644)
	_ = os.WriteFile(filepath.Join(amdDGPU, "class"), []byte("0x038000\n"), 0o644)
	_ = os.WriteFile(filepath.Join(amdDGPU, "mem_info_vram_total"), []byte("8589934592\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(drmRoot, "renderD129"), 0o755)
	_ = os.Symlink(amdDGPU, filepath.Join(drmRoot, "renderD129", "device"))
	_ = os.WriteFile(filepath.Join(driRoot, "renderD129"), []byte{}, 0o644)

	probeAllPass := func(_, encoder, _ string) bool { return encoder == "vaapi" }

	devices := detectDevices(drmRoot, driRoot, "/usr/bin/ffmpeg", probeAllPass)
	if len(devices) != 3 {
		t.Fatalf("expected 3 devices (AMD dGPU, Intel iGPU, CPU), got %d: %+v", len(devices), devices)
	}
	if devices[0].ID != "amd-dgpu" || devices[0].Name != "AMD dGPU" || !devices[0].IsDiscrete {
		t.Errorf("devices[0] = %+v, want AMD dGPU", devices[0])
	}
	if devices[0].RenderNode != filepath.Join(driRoot, "renderD129") {
		t.Errorf("devices[0].RenderNode = %q, want renderD129", devices[0].RenderNode)
	}
	if devices[1].ID != "intel-igpu" || devices[1].Name != "Intel iGPU" || devices[1].IsDiscrete {
		t.Errorf("devices[1] = %+v, want Intel iGPU", devices[1])
	}
	if devices[2].ID != "cpu" || devices[2].Name != "CPU" {
		t.Errorf("devices[2] = %+v, want CPU", devices[2])
	}

	autoRes := ResolveDevice("auto", devices)
	if autoRes.Device.ID != "amd-dgpu" || autoRes.Fallback {
		t.Errorf("auto resolution = %+v, want amd-dgpu", autoRes)
	}

	igpuOnly := devices[1:]
	if res := ResolveDevice("auto", igpuOnly); res.Device.ID != "intel-igpu" || res.Fallback {
		t.Errorf("iGPU fallback resolution = %+v, want intel-igpu", res)
	}
	if res := ResolveDevice("auto", devices[2:]); res.Device.ID != "cpu" || res.Fallback {
		t.Errorf("CPU fallback resolution = %+v, want cpu", res)
	}
	if res := ResolveDevice("nvidia-dgpu", igpuOnly); !res.Fallback || res.Device.ID != "intel-igpu" {
		t.Errorf("missing manual resolution = %+v, want fallback to intel-igpu", res)
	}
	if res := ResolveDevice("intel", devices); res.Fallback || res.Device.ID != "intel-igpu" {
		t.Errorf("legacy intel resolution = %+v, want intel-igpu", res)
	}
	if res := ResolveDevice("cpu", devices); res.Fallback || res.Device.ID != "cpu" {
		t.Errorf("manual cpu resolution = %+v, want cpu", res)
	}

	_, autoChain := BuildFallbackChain("auto", devices)
	if len(autoChain) != 3 || autoChain[0].ID != "amd-dgpu" || autoChain[2].ID != "cpu" {
		t.Fatalf("auto fallback chain = %+v", autoChain)
	}
	_, manualChain := BuildFallbackChain("amd-dgpu", devices)
	if len(manualChain) != 2 || manualChain[0].ID != "amd-dgpu" || manualChain[1].ID != "cpu" {
		t.Fatalf("manual fallback chain = %+v", manualChain)
	}
}

func TestClassifyDualAMD_APUAndDiscrete(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	pciRoot := filepath.Join(tmp, "sys", "devices", "pci0000:00")

	apuDir := filepath.Join(pciRoot, "0000:00:08.1", "0000:05:00.0")
	if err := os.MkdirAll(apuDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(apuDir, "vendor"), []byte("0x1002\n"), 0o644)
	_ = os.WriteFile(filepath.Join(apuDir, "mem_info_vram_total"), []byte("536870912\n"), 0o644)

	if vendor, isDiscrete := classifyDRMDevice(apuDir); vendor != "AMD" || isDiscrete {
		t.Errorf("classifyDRMDevice(APU) = (%q, %v), want (AMD, false)", vendor, isDiscrete)
	}

	dgpuDir := filepath.Join(pciRoot, "0000:00:01.1", "0000:01:00.0")
	if err := os.MkdirAll(dgpuDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dgpuDir, "vendor"), []byte("0x1002\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dgpuDir, "mem_info_vram_total"), []byte("12884901888\n"), 0o644)

	if vendor, isDiscrete := classifyDRMDevice(dgpuDir); vendor != "AMD" || !isDiscrete {
		t.Errorf("classifyDRMDevice(dGPU) = (%q, %v), want (AMD, true)", vendor, isDiscrete)
	}
}

func TestDeviceDetectorCachesResult(t *testing.T) {
	t.Parallel()
	probes, bin := 0, t.TempDir()
	installFakeTool(t, bin, "ffmpeg", "echo libx264")
	d := &DeviceDetector{
		drmSysRoot: t.TempDir(),
		driDevRoot: t.TempDir(),
		lookPath:   func(string) (string, error) { return filepath.Join(bin, "ffmpeg"), nil },
		probeFn: func(_, encoder, _ string) bool {
			probes++
			return encoder == "nvenc"
		},
	}
	first := d.Detect()
	second := d.Detect()
	if probes != 1 {
		t.Fatalf("probe count = %d, want 1 (cached)", probes)
	}
	if len(first) != 2 || first[0].ID != "nvidia-dgpu" || first[1].ID != "cpu" {
		t.Fatalf("devices = %+v", first)
	}
	first[0].ID = "mutated"
	if second[0].ID != "nvidia-dgpu" {
		t.Fatal("Detect must return a defensive copy")
	}
}

func TestResizeImageAndThumbHelpers(t *testing.T) {
	t.Parallel()
	img := image.NewRGBA(image.Rect(0, 0, 200, 100))
	for y := range 100 {
		for x := range 200 {
			img.Set(x, y, color.RGBA{R: 120, G: 60, B: 200, A: 255})
		}
	}
	resized := ResizeImage(img, 50, 50)
	if resized.Bounds().Dx() != 50 || resized.Bounds().Dy() != 25 {
		t.Fatalf("resized bounds = %v, want 50x25", resized.Bounds())
	}
	if same := ResizeImage(resized, 100, 100); same != resized {
		t.Fatal("small image should not be re-allocated")
	}

	if ThumbKindFor(".JPG") != ThumbImage || ThumbKindFor(".mkv") != ThumbVideo || ThumbKindFor(".mp3") != ThumbAudio || ThumbKindFor(".pdf") != ThumbPDF || ThumbKindFor(".txt") != ThumbNone {
		t.Fatal("ThumbKindFor classification mismatch")
	}

	tmp := filepath.Join(t.TempDir(), "sample.jpg")
	if err := os.WriteFile(tmp, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(tmp)
	if err != nil {
		t.Fatal(err)
	}
	thumb, none := ThumbnailCachePaths("/cache", tmp, info)
	if !strings.HasSuffix(thumb, ".jpg") || !strings.HasSuffix(none, ".none") {
		t.Fatalf("cache paths = %q, %q", thumb, none)
	}
}

func TestMP4FastStartAndFFProbeParsing(t *testing.T) {
	t.Parallel()
	writeAtom := func(buf *bytes.Buffer, atom string, payloadLen int) {
		var hdr [8]byte
		binary.BigEndian.PutUint32(hdr[0:4], uint32(8+payloadLen))
		copy(hdr[4:8], atom)
		buf.Write(hdr[:])
		buf.Write(make([]byte, payloadLen))
	}

	dir := t.TempDir()
	var fastBuf bytes.Buffer
	writeAtom(&fastBuf, "ftyp", 4)
	writeAtom(&fastBuf, "moov", 4)
	writeAtom(&fastBuf, "mdat", 4)
	fastPath := filepath.Join(dir, "fast.mp4")
	_ = os.WriteFile(fastPath, fastBuf.Bytes(), 0o644)
	if !IsMP4FastStart(fastPath) {
		t.Fatal("expected moov-before-mdat MP4 to be faststart")
	}

	var slowBuf bytes.Buffer
	writeAtom(&slowBuf, "ftyp", 4)
	writeAtom(&slowBuf, "mdat", 4)
	writeAtom(&slowBuf, "moov", 4)
	slowPath := filepath.Join(dir, "slow.mp4")
	_ = os.WriteFile(slowPath, slowBuf.Bytes(), 0o644)
	if IsMP4FastStart(slowPath) {
		t.Fatal("expected mdat-before-moov MP4 not to be faststart")
	}

	raw := []byte(`{
		"format":{"duration":"12.5","format_name":"mov,mp4","bit_rate":"1500000"},
		"streams":[
			{"codec_type":"video","codec_name":"h264","profile":"High","pix_fmt":"yuv420p","width":1920,"height":1080},
			{"codec_type":"audio","codec_name":"aac"},
			{"codec_type":"subtitle","codec_name":"subrip","tags":{"language":"eng","title":"English"}},
			{"codec_type":"subtitle","codec_name":"hdmv_pgs_subtitle"}
		]
	}`)
	meta, err := parseFFProbeJSON(raw, ".mp4", true)
	if err != nil {
		t.Fatal(err)
	}
	if !meta.CanDirectPlay || !meta.CanDirectRemux || meta.Recommended != "direct" || len(meta.Subtitles) != 1 || meta.Subtitles[0].Language != "eng" {
		t.Fatalf("parsed meta = %+v", meta)
	}

	args := BuildStreamArgs("/tmp/v.mkv", "12.5", "720p", "libx264")
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-ss 12.50") || !strings.Contains(joined, "scale=-2:min(720\\,ih)") {
		t.Fatalf("unexpected stream args: %s", joined)
	}
}
