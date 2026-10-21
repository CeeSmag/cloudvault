package system

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// DriveType classifies the backing storage drive.
type DriveType string

const (
	DriveTypeNVMe    DriveType = "nvme"
	DriveTypeSSD     DriveType = "ssd"
	DriveTypeHDD     DriveType = "hdd"
	DriveTypeUnknown DriveType = "unknown"
)

// NetworkType classifies the active local network link.
type NetworkType string

const (
	NetworkTypeEthernet NetworkType = "ethernet"
	NetworkTypeWiFi     NetworkType = "wifi"
	NetworkTypeUnknown  NetworkType = "unknown"
)

// SystemProfile holds the hardware evaluation across CPU, drive, and network.
type SystemProfile struct {
	CPUThreads       int         `json:"cpu_threads"`
	CPUModel         string      `json:"cpu_model,omitempty"`
	HasHardwareSHA   bool        `json:"has_hardware_sha"`
	DriveType        DriveType   `json:"drive_type"`
	DriveName        string      `json:"drive_name,omitempty"`
	DriveDescription string      `json:"drive_description"`
	NetworkType      NetworkType `json:"network_type"`
	NetworkInterface string      `json:"network_interface,omitempty"`
	NetworkSpeedMbps int         `json:"network_speed_mbps,omitempty"`
	NetworkDesc      string      `json:"network_desc"`
	OptimalWorkers   int         `json:"optimal_workers"`
	CeilingWorkers   int         `json:"ceiling_workers"`
	Reason           string      `json:"reason"`
}

// EvaluateSystem analyzes the machine's CPU, storage drive, and network link
// to determine optimal upload worker concurrency and safe hardware ceilings.
// All hardware probes have resilient fallbacks and never fail or crash.
func EvaluateSystem(storageDir string) SystemProfile {
	profile := SystemProfile{
		CPUThreads:     max(runtime.NumCPU(), 1),
		DriveType:      DriveTypeUnknown,
		NetworkType:    NetworkTypeUnknown,
		OptimalWorkers: min(4, max(runtime.NumCPU(), 1)),
		CeilingWorkers: max(runtime.NumCPU(), 1),
	}

	evaluateCPU(&profile)
	evaluateDrive(storageDir, &profile)
	evaluateNetwork(&profile)
	calculateTuning(&profile)

	return profile
}

func evaluateCPU(p *SystemProfile) {
	p.CPUThreads = max(runtime.NumCPU(), 1)
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		p.HasHardwareSHA = true // Modern x86/ARM fallback
		return
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if p.CPUModel == "" && strings.HasPrefix(line, "model name") {
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 {
				p.CPUModel = strings.TrimSpace(parts[1])
			}
		}
		if strings.HasPrefix(line, "flags") || strings.HasPrefix(line, "Features") {
			lower := strings.ToLower(line)
			if strings.Contains(lower, "sha_ni") || strings.Contains(lower, "sha2") || strings.Contains(lower, "sha1") || strings.Contains(lower, "aes") {
				p.HasHardwareSHA = true
			}
		}
	}
}

func evaluateDrive(storageDir string, p *SystemProfile) {
	dir := strings.TrimSpace(storageDir)
	if dir == "" {
		dir = "."
	}

	fi, err := os.Stat(dir)
	if err != nil {
		p.DriveType = DriveTypeUnknown
		p.DriveDescription = "Standard Storage Drive"
		return
	}

	stat, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		p.DriveType = DriveTypeUnknown
		p.DriveDescription = "Standard Storage Drive"
		return
	}

	major := unix.Major(uint64(stat.Dev))
	minor := unix.Minor(uint64(stat.Dev))
	blockDevPath := filepath.Join("/sys/dev/block", fmt.Sprintf("%d:%d", major, minor))

	target, err := filepath.EvalSymlinks(blockDevPath)
	if err != nil {
		p.DriveType = DriveTypeUnknown
		p.DriveDescription = "Standard Storage Drive"
		return
	}

	// Target points to sysfs block path (e.g. .../block/nvme0n1/nvme0n1p2 or .../block/sda/sda1)
	rotationalPath := filepath.Join(target, "queue", "rotational")
	devName := filepath.Base(target)

	if _, err := os.Stat(rotationalPath); err != nil {
		// Try parent block device
		parent := filepath.Dir(target)
		parentRot := filepath.Join(parent, "queue", "rotational")
		if _, err := os.Stat(parentRot); err == nil {
			rotationalPath = parentRot
			devName = filepath.Base(parent)
		}
	}

	p.DriveName = devName

	rotBytes, err := os.ReadFile(rotationalPath)
	if err != nil {
		// Could not read rotational status; determine heuristically from device name
		if strings.HasPrefix(devName, "nvme") {
			p.DriveType = DriveTypeNVMe
			p.DriveDescription = fmt.Sprintf("NVMe Solid-State Drive (%s)", devName)
		} else {
			p.DriveType = DriveTypeUnknown
			p.DriveDescription = "Standard Storage Drive"
		}
		return
	}

	isRotational := strings.TrimSpace(string(rotBytes)) == "1"
	if isRotational {
		p.DriveType = DriveTypeHDD
		p.DriveDescription = fmt.Sprintf("Mechanical Hard Drive (HDD, %s)", devName)
	} else if strings.HasPrefix(devName, "nvme") {
		p.DriveType = DriveTypeNVMe
		p.DriveDescription = fmt.Sprintf("NVMe Solid-State Drive (%s)", devName)
	} else {
		p.DriveType = DriveTypeSSD
		p.DriveDescription = fmt.Sprintf("SATA Solid-State Drive (%s)", devName)
	}
}

func evaluateNetwork(p *SystemProfile) {
	ifaces, err := net.Interfaces()
	if err != nil {
		p.NetworkType = NetworkTypeUnknown
		p.NetworkDesc = "Standard Network"
		return
	}

	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := ifc.Name
		if strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "veth") ||
			strings.HasPrefix(name, "virbr") || strings.HasPrefix(name, "tailscale") || strings.HasPrefix(name, "lxc") {
			continue
		}

		addrs, _ := ifc.Addrs()
		hasIP := false
		for _, a := range addrs {
			if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP.To4() != nil && !ipNet.IP.IsLoopback() && !ipNet.IP.IsLinkLocalUnicast() {
				hasIP = true
				break
			}
		}
		if !hasIP {
			continue
		}

		p.NetworkInterface = name
		wirelessPath := filepath.Join("/sys/class/net", name, "wireless")
		if _, err := os.Stat(wirelessPath); err == nil {
			p.NetworkType = NetworkTypeWiFi
			p.NetworkDesc = fmt.Sprintf("Wi-Fi Wireless (%s)", name)
			return
		}

		speedPath := filepath.Join("/sys/class/net", name, "speed")
		if speedBytes, err := os.ReadFile(speedPath); err == nil {
			if sp, err := strconv.Atoi(strings.TrimSpace(string(speedBytes))); err == nil && sp > 0 {
				p.NetworkSpeedMbps = sp
				p.NetworkType = NetworkTypeEthernet
				if sp >= 1000 {
					p.NetworkDesc = fmt.Sprintf("Gigabit+ Ethernet (%d Mbps, %s)", sp, name)
				} else {
					p.NetworkDesc = fmt.Sprintf("Ethernet (%d Mbps, %s)", sp, name)
				}
				return
			}
		}

		p.NetworkType = NetworkTypeEthernet
		p.NetworkDesc = fmt.Sprintf("Ethernet (%s)", name)
		return
	}

	p.NetworkType = NetworkTypeUnknown
	p.NetworkDesc = "Standard Network"
}

func calculateTuning(p *SystemProfile) {
	threads := p.CPUThreads
	driveOpt := 4
	driveCeiling := threads

	switch p.DriveType {
	case DriveTypeHDD:
		driveOpt = 2
		driveCeiling = 3
	case DriveTypeSSD:
		driveOpt = min(6, threads)
		driveCeiling = min(8, threads)
	case DriveTypeNVMe:
		driveOpt = min(8, threads)
		driveCeiling = threads
	default:
		driveOpt = min(4, threads)
		driveCeiling = threads
	}

	optimal := driveOpt
	if p.NetworkType == NetworkTypeWiFi {
		// Wi-Fi is half-duplex; reduce max parallel streams to avoid packet jitter
		optimal = min(optimal, 4)
	}

	p.OptimalWorkers = max(optimal, 1)
	p.CeilingWorkers = max(driveCeiling, 1)
	if p.OptimalWorkers > p.CeilingWorkers {
		p.OptimalWorkers = p.CeilingWorkers
	}

	// Build reason summary
	var parts []string
	if p.DriveType == DriveTypeHDD {
		parts = append(parts, "HDD detected: capped to prevent head thrashing")
	} else if p.DriveType == DriveTypeNVMe {
		parts = append(parts, "NVMe SSD: high random IOPS")
	} else if p.DriveType == DriveTypeSSD {
		parts = append(parts, "SATA SSD: balanced I/O")
	} else {
		parts = append(parts, "Standard storage")
	}

	if p.NetworkType == NetworkTypeWiFi {
		parts = append(parts, "Wi-Fi: tuned for half-duplex stability")
	} else if p.NetworkSpeedMbps >= 1000 {
		parts = append(parts, "Gigabit LAN: high throughput")
	}

	parts = append(parts, fmt.Sprintf("%d CPU threads", threads))
	p.Reason = strings.Join(parts, ", ")
}
