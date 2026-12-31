// Package media handles video/image media processing, FFmpeg/ffprobe metadata
// probing, Linux DRM GPU hardware-encoder discovery, thumbnail generation, and
// HLS transcoding session management.
package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// How long a look may take (variables for tests). The one for the processor has no other way
// out: a small computer may need long after its start.
var (
	hwProbeTimeout = 3 * time.Second
	encoderLimit   = 20 * time.Second
)

// Device describes an available video transcoding device on the host.
type Device struct {
	ID         string `json:"id"`                    // canonical config value: "nvidia-dgpu", "amd-dgpu", "amd-igpu", "intel-dgpu", "intel-igpu", "cpu"
	Name       string `json:"name"`                  // short badge name: "Nvidia dGPU", "AMD dGPU", "AMD iGPU", "Intel dGPU", "Intel iGPU", "CPU"
	Vendor     string `json:"vendor"`                // "Nvidia", "AMD", "Intel", "CPU"
	Kind       string `json:"kind"`                  // "dGPU", "iGPU", "CPU"
	Encoder    string `json:"encoder"`               // ffmpeg backend: "nvenc", "vaapi", "qsv", "cpu"
	RenderNode string `json:"render_node,omitempty"` // DRM render node e.g. "/dev/dri/renderD128"
	Detail     string `json:"detail"`                // human-readable description for the TUI modal
	IsDiscrete bool   `json:"is_discrete"`           // true for discrete GPUs (dGPU), false for iGPU/CPU
}

// Resolution describes the resolved transcoding device and whether a fallback occurred.
type Resolution struct {
	Device         Device
	Mode           string // "auto" or "manual"
	Fallback       bool
	FallbackReason string
}

// ErrNoEncoder reports that ffmpeg has no H.264 encoder for the processor.
var ErrNoEncoder = errors.New("ffmpeg has no H.264 encoder: libx264 or libopenh264 is needed")

// NoDecoder is a format that ffmpeg cannot read: that of Fedora and openSUSE leaves out HEVC.
type NoDecoder string

func (format NoDecoder) Error() string { return "ffmpeg has no decoder for " + string(format) }

// openSUSE has words of its own for it.
var noDecoder = regexp.MustCompile(`(?:no decoder found for: |does not include a ")(\w+)`)

// ffmpegFailed is err, or the format that ffmpeg said it cannot read; "none" is a broken file.
func ffmpegFailed(said string, err error) error {
	if format := noDecoder.FindStringSubmatch(said); format != nil && format[1] != "none" {
		return NoDecoder(format[1])
	}
	return err
}

const openH264 = "libopenh264"

// cpuEncoder is what the last look has found, for all requests: the encoder of the ffmpeg bin,
// "" for none, and until when that counts.
var cpuEncoder struct {
	sync.Mutex
	bin, name string
	until     time.Time
}

// CPUEncoder is the H.264 encoder that this ffmpeg has for the processor.
func CPUEncoder() (string, error) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrFFmpegUnavailable, err)
	}
	if name, _ := cpuEncoderOf(bin); name != "" {
		return name, nil
	}
	return "", ErrNoEncoder
}

func cpuEncoderOf(bin string) (name string, until time.Time) {
	e := &cpuEncoder
	e.Lock()
	defer e.Unlock()
	if e.bin != bin || time.Now().After(e.until) {
		found, counts := lookForCPUEncoder(bin)
		e.bin, e.name, e.until = bin, found, time.Now().Add(counts)
	}
	return e.name, e.until
}

// lookForCPUEncoder goes by the list of ffmpeg. Only libopenh264 has to encode a picture:
// Fedora's ffmpeg lists it also where only a stand-in for that library is installed. Without a
// list it is libx264, which nearly every ffmpeg has. That counts for good, for a minute where one
// may be installed later, and not at all where ffmpeg does not run, as while it is installed.
func lookForCPUEncoder(bin string) (name string, counts time.Duration) {
	const forGood = 100 * 365 * 24 * time.Hour
	ctx, cancel := context.WithTimeout(context.Background(), encoderLimit)
	defer cancel()
	list, err := exec.CommandContext(ctx, bin, "-hide_banner", "-encoders").Output()
	switch listed := strings.Fields(string(list)); {
	case ctx.Err() != nil:
		return "libx264", time.Minute
	case err != nil:
		return "libx264", 0
	case slices.Contains(listed, "libx264"):
		return "libx264", forGood
	case slices.Contains(listed, openH264) && probeHWEncoderOnNode(bin, openH264, ""):
		return openH264, forGood
	}
	return "", time.Minute
}

// cpuEncoderArgs are the options of an encoder for the processor: those given are for libx264.
// libopenh264 knows neither a preset nor crf. qmin saves what the eye does not see, as crf does,
// and it makes a key frame only every keyEvery pictures: until the second one, a stream sends nothing.
func cpuEncoderArgs(encoder, maxRate, crf, keyEvery string, x264 ...string) []string {
	args := []string{"-c:v", encoder, "-pix_fmt", "yuv420p"}
	if encoder == openH264 {
		return append(args, "-b:v", maxRate, "-maxrate", maxRate, "-qmin", crf, "-qmax", "51", "-g", keyEvery)
	}
	return append(args, x264...)
}

// CPUDevice returns the universal software H.264 fallback device.
func CPUDevice() Device {
	detail := "The processor: cannot convert, no ffmpeg here writes H.264"
	if encoder, err := CPUEncoder(); err == nil {
		detail = "The processor: works everywhere, but slower (" + encoder + ")"
	}
	return Device{
		ID:         "cpu",
		Name:       "CPU",
		Vendor:     "CPU",
		Kind:       "CPU",
		Encoder:    "cpu",
		Detail:     detail,
		IsDiscrete: false,
	}
}

// DeviceDetector discovers and caches available FFmpeg H.264 encoders ordered
// dGPU -> iGPU -> CPU. Each detector owns its own cache so tests and instances
// never share mutable package globals.
type DeviceDetector struct {
	drmSysRoot string
	driDevRoot string
	lookPath   func(string) (string, error)
	probeFn    func(ffmpegBin, encoder, renderNode string) bool

	mu      sync.Mutex
	devices []Device
	until   time.Time // when to look again
}

// NewDeviceDetector constructs a detector configured for the Linux host.
func NewDeviceDetector() *DeviceDetector {
	return &DeviceDetector{
		drmSysRoot: "/sys/class/drm",
		driDevRoot: "/dev/dri",
		lookPath:   exec.LookPath,
		probeFn:    probeHWEncoderOnNode,
	}
}

// Detect probes available FFmpeg H.264 encoders once per detector, or as long as the look for the
// one of the processor counts, and returns a defensive copy ordered dGPU -> iGPU -> CPU.
func (d *DeviceDetector) Detect() []Device {
	d.mu.Lock()
	defer d.mu.Unlock()
	if time.Now().After(d.until) {
		drmRoot := d.drmSysRoot
		if drmRoot == "" {
			drmRoot = "/sys/class/drm"
		}
		driRoot := d.driDevRoot
		if driRoot == "" {
			driRoot = "/dev/dri"
		}
		look := d.lookPath
		if look == nil {
			look = exec.LookPath
		}
		probe := d.probeFn
		if probe == nil {
			probe = probeHWEncoderOnNode
		}
		// Missing ffmpeg is handled cleanly by detectDevices returning CPU only.
		bin, _ := look("ffmpeg")
		_, d.until = cpuEncoderOf(bin)
		d.devices = detectDevices(drmRoot, driRoot, bin, probe)
	}
	out := make([]Device, len(d.devices))
	copy(out, d.devices)
	return out
}

// Resolve resolves configured against the devices discovered by d.
func (d *DeviceDetector) Resolve(configured string) Resolution {
	return ResolveDevice(configured, d.Detect())
}

var defaultDeviceDetector = NewDeviceDetector()

// DetectAvailableDevices returns cached host hardware encoders, probing once per process.
func DetectAvailableDevices() []Device {
	return defaultDeviceDetector.Detect()
}

func detectDevices(
	drmSysRoot, driDevRoot, ffmpegBin string,
	probeFn func(ffmpegBin, encoder, renderNode string) bool,
) []Device {
	cpuDev := CPUDevice()
	if ffmpegBin == "" {
		return []Device{cpuDev}
	}

	var dgpus []Device
	var igpus []Device
	seenID := make(map[string]bool)

	addDevice := func(dev Device) {
		if seenID[dev.ID] {
			return
		}
		seenID[dev.ID] = true
		if dev.IsDiscrete {
			dgpus = append(dgpus, dev)
		} else {
			igpus = append(igpus, dev)
		}
	}

	entries, err := os.ReadDir(drmSysRoot)
	if err == nil {
		for _, entry := range entries {
			if dev, ok := probeDRMRenderNode(drmSysRoot, driDevRoot, entry.Name(), ffmpegBin, probeFn); ok {
				addDevice(dev)
			}
		}
	}

	// Standalone NVENC check when the proprietary driver does not expose a renderD node.
	if !seenID["nvidia-dgpu"] && probeFn(ffmpegBin, "nvenc", "") {
		dgpus = append([]Device{{
			ID:         "nvidia-dgpu",
			Name:       "Nvidia dGPU",
			Vendor:     "Nvidia",
			Kind:       "dGPU",
			Encoder:    "nvenc",
			Detail:     "The graphics card of NVIDIA (NVENC)",
			IsDiscrete: true,
		}}, dgpus...)
	}

	result := make([]Device, 0, len(dgpus)+len(igpus)+1)
	result = append(result, dgpus...)
	result = append(result, igpus...)
	result = append(result, cpuDev)
	return result
}

func probeDRMRenderNode(
	drmSysRoot, driDevRoot, name, ffmpegBin string,
	probeFn func(ffmpegBin, encoder, renderNode string) bool,
) (Device, bool) {
	if !strings.HasPrefix(name, "renderD") {
		return Device{}, false
	}
	sysDevPath := filepath.Join(drmSysRoot, name, "device")
	renderNode := filepath.Join(driDevRoot, name)
	vendor, isDiscrete := classifyDRMDevice(sysDevPath)
	if vendor == "" {
		return Device{}, false
	}

	kind, kindLong := "iGPU", "built-in graphics"
	if isDiscrete {
		kind, kindLong = "dGPU", "graphics card"
	}
	id := strings.ToLower(vendor) + "-" + strings.ToLower(kind)
	dispName := vendor + " " + kind

	makeDev := func(enc, label string) Device {
		return Device{
			ID:         id,
			Name:       dispName,
			Vendor:     vendor,
			Kind:       kind,
			Encoder:    enc,
			RenderNode: renderNode,
			Detail:     fmt.Sprintf("The %s of %s (%s)", kindLong, label, strings.ToUpper(enc)),
			IsDiscrete: isDiscrete,
		}
	}

	switch vendor {
	case "Nvidia":
		if probeFn(ffmpegBin, "nvenc", renderNode) {
			return makeDev("nvenc", "NVIDIA"), true
		}
		if probeFn(ffmpegBin, "vaapi", renderNode) {
			return makeDev("vaapi", "NVIDIA"), true
		}
	case "AMD":
		if probeFn(ffmpegBin, "vaapi", renderNode) {
			return makeDev("vaapi", "AMD"), true
		}
	case "Intel":
		if probeFn(ffmpegBin, "vaapi", renderNode) {
			return makeDev("vaapi", "Intel"), true
		}
		if probeFn(ffmpegBin, "qsv", renderNode) {
			return makeDev("qsv", "Intel"), true
		}
	}
	return Device{}, false
}

// classifyDRMDevice inspects sysfs attributes for a DRM render node's device
// directory and returns ("Nvidia"|"AMD"|"Intel"|"", isDiscrete).
func classifyDRMDevice(sysDevicePath string) (vendor string, isDiscrete bool) {
	vendorRaw, err := os.ReadFile(filepath.Join(sysDevicePath, "vendor"))
	if err != nil {
		return "", false
	}
	switch strings.ToLower(strings.TrimSpace(string(vendorRaw))) {
	case "0x10de":
		return "Nvidia", true
	case "0x1002":
		vendor = "AMD"
	case "0x8086":
		vendor = "Intel"
	default:
		return "", false
	}

	realPath := sysDevicePath
	if resolved, err := filepath.EvalSymlinks(sysDevicePath); err == nil && resolved != "" {
		realPath = resolved
	}
	pciSlots := extractPCISlots(realPath)

	if vendor == "Intel" {
		return "Intel", isIntelDiscrete(sysDevicePath, pciSlots)
	}
	return "AMD", isAMDDiscrete(sysDevicePath, pciSlots)
}

func isIntelDiscrete(sysDevicePath string, pciSlots []string) bool {
	if lmem, ok := readSysfsUint64(filepath.Join(sysDevicePath, "local_mem_size")); ok && lmem > 0 {
		return true
	}
	if vram, ok := readSysfsUint64(filepath.Join(sysDevicePath, "mem_info_vram_total")); ok && vram > 0 {
		return true
	}
	// Integrated GPUs sit directly on root bus 00 (1 PCI hop); Arc dGPUs sit behind a bridge.
	return len(pciSlots) > 1
}

func isAMDDiscrete(sysDevicePath string, pciSlots []string) bool {
	if classRaw, err := os.ReadFile(filepath.Join(sysDevicePath, "class")); err == nil {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(string(classRaw))), "0x0380") {
			return true
		}
	}
	if len(pciSlots) == 1 {
		return false
	}
	if len(pciSlots) >= 2 && strings.HasSuffix(pciSlots[0], ":00:08.1") {
		return false
	}
	if vram, ok := readSysfsUint64(filepath.Join(sysDevicePath, "mem_info_vram_total")); ok {
		const twoGiB = 2 * 1024 * 1024 * 1024
		return vram > twoGiB
	}
	return len(pciSlots) >= 2
}

func readSysfsUint64(path string) (uint64, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	v, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func extractPCISlots(path string) []string {
	parts := strings.Split(filepath.ToSlash(path), "/")
	var slots []string
	for _, p := range parts {
		if isPCISlot(p) {
			slots = append(slots, strings.ToLower(p))
		}
	}
	return slots
}

// isPCISlot reports whether s matches a Linux PCI address like "0000:00:02.0".
func isPCISlot(s string) bool {
	if len(s) != 12 || s[4] != ':' || s[7] != ':' || s[10] != '.' {
		return false
	}
	for i, c := range s {
		if i == 4 || i == 7 || i == 10 {
			continue
		}
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}

func probeHWEncoderOnNode(ffmpegBin, mode, renderNode string) bool {
	limit := hwProbeTimeout
	if mode == openH264 {
		limit = encoderLimit
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()

	var args []string
	switch mode {
	case "nvenc", openH264:
		if mode == "nvenc" {
			mode = "h264_nvenc"
		}
		args = []string{
			"-nostdin", "-hide_banner", "-loglevel", "error",
			"-f", "lavfi", "-i", "color=c=black:s=128x128:d=0.1",
			"-frames:v", "1", "-pix_fmt", "yuv420p", "-c:v", mode, "-f", "null", "-",
		}
	case "vaapi":
		if renderNode == "" {
			renderNode = "/dev/dri/renderD128"
		}
		if _, err := os.Stat(renderNode); err != nil {
			return false
		}
		args = []string{
			"-nostdin", "-hide_banner", "-loglevel", "error",
			"-vaapi_device", renderNode,
			"-f", "lavfi", "-i", "color=c=black:s=128x128:d=0.1",
			"-vf", "format=nv12,hwupload",
			"-frames:v", "1", "-c:v", "h264_vaapi", "-f", "null", "-",
		}
	case "qsv":
		args = []string{
			"-nostdin", "-hide_banner", "-loglevel", "error",
			"-f", "lavfi", "-i", "color=c=black:s=128x128:d=0.1",
			"-frames:v", "1", "-pix_fmt", "nv12", "-c:v", "h264_qsv", "-f", "null", "-",
		}
	default:
		return false
	}

	return exec.CommandContext(ctx, ffmpegBin, args...).Run() == nil
}

// ResolveDevice resolves a configured hardware_accel value against an explicit
// list of available devices (ordered dGPU -> iGPU -> CPU).
func ResolveDevice(configured string, available []Device) Resolution {
	if len(available) == 0 {
		available = []Device{CPUDevice()}
	}
	norm := strings.ToLower(strings.TrimSpace(configured))
	if norm == "" || norm == "auto" {
		return Resolution{Device: available[0], Mode: "auto"}
	}
	if norm == "cpu" {
		for _, d := range available {
			if d.ID == "cpu" {
				return Resolution{Device: d, Mode: "manual"}
			}
		}
		return Resolution{Device: CPUDevice(), Mode: "manual"}
	}

	if d, ok := matchDeviceExactOrLegacy(norm, available); ok {
		return Resolution{Device: d, Mode: "manual"}
	}

	best := available[0]
	return Resolution{
		Device:         best,
		Mode:           "manual",
		Fallback:       true,
		FallbackReason: fmt.Sprintf("configured encoder %q is unavailable on this host; fell back to %s", norm, best.Name),
	}
}

func matchDeviceExactOrLegacy(norm string, available []Device) (Device, bool) {
	for _, d := range available {
		if strings.EqualFold(d.ID, norm) {
			return d, true
		}
	}
	for _, d := range available {
		if d.ID == "cpu" {
			continue
		}
		switch norm {
		case "nvidia", "nvenc":
			if strings.EqualFold(d.Vendor, "Nvidia") || d.Encoder == "nvenc" {
				return d, true
			}
		case "amd":
			if strings.EqualFold(d.Vendor, "AMD") {
				return d, true
			}
		case "intel", "qsv":
			if strings.EqualFold(d.Vendor, "Intel") || d.Encoder == "qsv" {
				return d, true
			}
		case "vaapi":
			if d.Encoder == "vaapi" {
				return d, true
			}
		}
	}
	return Device{}, false
}

// BuildFallbackChain resolves the preferred device and builds an ordered
// fallback chain ending in CPU.
func BuildFallbackChain(configured string, available []Device) (Resolution, []Device) {
	res := ResolveDevice(configured, available)
	if res.Mode == "auto" {
		chain := make([]Device, 0, len(available))
		for i, d := range available {
			if i == 0 || d.ID != chain[len(chain)-1].ID {
				chain = append(chain, d)
			}
		}
		if len(chain) == 0 {
			chain = []Device{res.Device}
		}
		return res, chain
	}

	chain := []Device{res.Device}
	if res.Device.ID != "cpu" {
		for _, d := range available {
			if d.ID == "cpu" {
				chain = append(chain, d)
				break
			}
		}
	}
	return res, chain
}
