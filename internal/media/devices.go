// Package media handles video/image media processing, FFmpeg/ffprobe metadata
// probing, Linux DRM GPU hardware-encoder discovery, thumbnail generation, and
// HLS transcoding session management.
package media

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const hwProbeTimeout = 3 * time.Second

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

// CPUDevice returns the universal software H.264 fallback device.
func CPUDevice() Device {
	return Device{
		ID:         "cpu",
		Name:       "CPU",
		Vendor:     "CPU",
		Kind:       "CPU",
		Encoder:    "cpu",
		Detail:     "Universal software encoding (libx264)",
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

	once    sync.Once
	devices []Device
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

// Detect probes available FFmpeg H.264 encoders once per detector and returns a
// defensive copy ordered dGPU -> iGPU -> CPU.
func (d *DeviceDetector) Detect() []Device {
	d.once.Do(func() {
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
		d.devices = detectDevices(drmRoot, driRoot, bin, probe)
	})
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
			Detail:     "NVIDIA discrete GPU hardware encoding (NVENC)",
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

	kind, kindLong := "iGPU", "integrated GPU"
	if isDiscrete {
		kind, kindLong = "dGPU", "discrete GPU"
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
			Detail:     fmt.Sprintf("%s %s hardware encoding (%s)", label, kindLong, strings.ToUpper(enc)),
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
	ctx, cancel := context.WithTimeout(context.Background(), hwProbeTimeout)
	defer cancel()

	var args []string
	switch mode {
	case "nvenc":
		args = []string{
			"-nostdin", "-hide_banner", "-loglevel", "error",
			"-f", "lavfi", "-i", "color=c=black:s=128x128:d=0.1",
			"-frames:v", "1", "-pix_fmt", "yuv420p", "-c:v", "h264_nvenc", "-f", "null", "-",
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
