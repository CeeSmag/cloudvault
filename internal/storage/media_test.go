package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClassifyDRMDeviceAndMultiGPUPriority(t *testing.T) {
	tmp := t.TempDir()
	drmRoot := filepath.Join(tmp, "sys", "class", "drm")
	driRoot := filepath.Join(tmp, "dev", "dri")
	pciRoot := filepath.Join(tmp, "sys", "devices", "pci0000:00")

	if err := os.MkdirAll(drmRoot, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(driRoot, 0755); err != nil {
		t.Fatal(err)
	}

	// renderD128: Intel iGPU on root bus 00 (0000:00:02.0)
	intelPCIDir := filepath.Join(pciRoot, "0000:00:02.0")
	if err := os.MkdirAll(intelPCIDir, 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(intelPCIDir, "vendor"), []byte("0x8086\n"), 0644)
	_ = os.WriteFile(filepath.Join(intelPCIDir, "class"), []byte("0x030000\n"), 0644)
	_ = os.MkdirAll(filepath.Join(drmRoot, "renderD128"), 0755)
	_ = os.Symlink(intelPCIDir, filepath.Join(drmRoot, "renderD128", "device"))
	_ = os.WriteFile(filepath.Join(driRoot, "renderD128"), []byte{}, 0644)

	// renderD129: AMD dGPU behind PCIe bridge (0000:00:01.1/0000:01:00.0) with 8 GiB VRAM
	amdDGPU := filepath.Join(pciRoot, "0000:00:01.1", "0000:01:00.0")
	if err := os.MkdirAll(amdDGPU, 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(amdDGPU, "vendor"), []byte("0x1002\n"), 0644)
	_ = os.WriteFile(filepath.Join(amdDGPU, "class"), []byte("0x038000\n"), 0644)
	_ = os.WriteFile(filepath.Join(amdDGPU, "mem_info_vram_total"), []byte("8589934592\n"), 0644)
	_ = os.MkdirAll(filepath.Join(drmRoot, "renderD129"), 0755)
	_ = os.Symlink(amdDGPU, filepath.Join(drmRoot, "renderD129", "device"))
	_ = os.WriteFile(filepath.Join(driRoot, "renderD129"), []byte{}, 0644)

	probeAllPass := func(ffmpegBin, encoder, renderNode string) bool {
		return encoder == "vaapi"
	}

	devices := detectTranscodeDevices(drmRoot, driRoot, "/usr/bin/ffmpeg", probeAllPass)
	if len(devices) != 3 {
		t.Fatalf("expected 3 devices (AMD dGPU, Intel iGPU, CPU), got %d: %+v", len(devices), devices)
	}
	// Even though renderD128 was Intel iGPU and renderD129 was AMD dGPU,
	// dGPU must be prioritized first!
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

	// Automatic mode chooses dGPU when present
	autoRes := ResolveTranscodeDeviceFromList("auto", devices)
	if autoRes.Device.ID != "amd-dgpu" || autoRes.Fallback {
		t.Errorf("auto resolution = %+v, want amd-dgpu", autoRes)
	}

	// If dGPU is not present, Automatic mode falls back to iGPU
	igpuOnly := devices[1:]
	igpuRes := ResolveTranscodeDeviceFromList("auto", igpuOnly)
	if igpuRes.Device.ID != "intel-igpu" || igpuRes.Fallback {
		t.Errorf("iGPU fallback resolution = %+v, want intel-igpu", igpuRes)
	}

	// If neither dGPU nor iGPU is present, Automatic mode falls back to CPU
	cpuOnly := devices[2:]
	cpuRes := ResolveTranscodeDeviceFromList("auto", cpuOnly)
	if cpuRes.Device.ID != "cpu" || cpuRes.Fallback {
		t.Errorf("CPU fallback resolution = %+v, want cpu", cpuRes)
	}

	// Manual mode with unavailable GPU reports Fallback = true and falls back to best available
	missingManual := ResolveTranscodeDeviceFromList("nvidia-dgpu", igpuOnly)
	if !missingManual.Fallback || missingManual.Device.ID != "intel-igpu" {
		t.Errorf("missing manual resolution = %+v, want fallback to intel-igpu", missingManual)
	}
}

func TestClassifyDualAMD_APUAndDiscrete(t *testing.T) {
	tmp := t.TempDir()
	pciRoot := filepath.Join(tmp, "sys", "devices", "pci0000:00")

	// AMD Ryzen APU internal NBIO bridge 0000:00:08.1 with 512 MB UMA carveout
	apuDir := filepath.Join(pciRoot, "0000:00:08.1", "0000:05:00.0")
	if err := os.MkdirAll(apuDir, 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(apuDir, "vendor"), []byte("0x1002\n"), 0644)
	_ = os.WriteFile(filepath.Join(apuDir, "mem_info_vram_total"), []byte("536870912\n"), 0644)

	vendor, isDiscrete := classifyDRMDevice(apuDir)
	if vendor != "AMD" || isDiscrete {
		t.Errorf("classifyDRMDevice(APU) = (%q, %v), want (AMD, false)", vendor, isDiscrete)
	}

	// Discrete AMD Radeon RX behind 0000:00:01.1 with 12 GiB VRAM
	dgpuDir := filepath.Join(pciRoot, "0000:00:01.1", "0000:01:00.0")
	if err := os.MkdirAll(dgpuDir, 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dgpuDir, "vendor"), []byte("0x1002\n"), 0644)
	_ = os.WriteFile(filepath.Join(dgpuDir, "mem_info_vram_total"), []byte("12884901888\n"), 0644)

	vendor, isDiscrete = classifyDRMDevice(dgpuDir)
	if vendor != "AMD" || !isDiscrete {
		t.Errorf("classifyDRMDevice(dGPU) = (%q, %v), want (AMD, true)", vendor, isDiscrete)
	}
}
