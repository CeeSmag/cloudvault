package addons

// Disk I/O Activity self-contained widget add-on.
//
// Automatically registers itself into Page 1 (Monitor) via RegisterPageSection
// and samples /proc/diskstats once per second via RegisterTickHook.

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

type diskSample struct {
	reads      int64
	writes     int64
	readBytes  int64
	writeBytes int64
}

type diskMonitorState struct {
	mu           sync.RWMutex
	available    bool
	lastSampled  time.Time
	prevTotals   diskSample
	readRate     float64
	writeRate    float64
	readIOPS     int
	writeIOPS    int
	totalRead    int64
	totalWritten int64
	devNames     []string
	readHistory  []float64
	writeHistory []float64
}

var diskMon = &diskMonitorState{
	readHistory:  make([]float64, 0, 120),
	writeHistory: make([]float64, 0, 120),
}

func init() {
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterSectionBuilder("disk_io", BuildDiskIOSection)
		m.RegisterPageSection(tui.DashMonitor, "disk_io")
		m.RegisterTickHook(sampleDiskIOTick)
	})
}

// BuildDiskIOSection constructs the Disk I/O telemetry section for Page 1.
func BuildDiskIOSection(m *tui.Model) tui.Section {
	return tui.NewCustomSection(
		"disk_io",
		"Disk I/O Activity",
		diskIOBadge(),
		"storage read & write throughput",
		11, // Preferred height matching cv_system and ts_mesh
		renderDiskIO,
	)
}

func diskIOBadge() string {
	diskMon.mu.RLock()
	defer diskMon.mu.RUnlock()
	if !diskMon.available && diskMon.lastSampled.IsZero() {
		return tui.StMuted.Render("● PROBING")
	}
	if !diskMon.available {
		return tui.StMuted.Render("● UNAVAILABLE")
	}
	if diskMon.readRate > 1024 || diskMon.writeRate > 1024 {
		return tui.StGreen.Render("● ACTIVE")
	}
	return tui.StMuted.Render("● IDLE")
}

func sampleDiskIOTick(_ *tui.Model, now time.Time) tea.Cmd {
	sample, devs, err := readLinuxDiskStats()
	diskMon.mu.Lock()
	defer diskMon.mu.Unlock()

	if err != nil {
		diskMon.available = false
		return nil
	}
	diskMon.available = true
	diskMon.devNames = devs
	diskMon.totalRead = sample.readBytes
	diskMon.totalWritten = sample.writeBytes

	if !diskMon.lastSampled.IsZero() {
		elapsed := now.Sub(diskMon.lastSampled).Seconds()
		if elapsed > 0.1 && elapsed < 10.0 {
			diffRead := sample.readBytes - diskMon.prevTotals.readBytes
			diffWrite := sample.writeBytes - diskMon.prevTotals.writeBytes
			diffRIOPS := sample.reads - diskMon.prevTotals.reads
			diffWIOPS := sample.writes - diskMon.prevTotals.writes

			if diffRead >= 0 {
				diskMon.readRate = float64(diffRead) / elapsed
			}
			if diffWrite >= 0 {
				diskMon.writeRate = float64(diffWrite) / elapsed
			}
			if diffRIOPS >= 0 {
				diskMon.readIOPS = int(float64(diffRIOPS) / elapsed)
			}
			if diffWIOPS >= 0 {
				diskMon.writeIOPS = int(float64(diffWIOPS) / elapsed)
			}
		}
	}

	diskMon.lastSampled = now
	diskMon.prevTotals = sample

	// Append to rolling sparkline history (capped at 120 seconds)
	combinedRate := diskMon.readRate + diskMon.writeRate
	if len(diskMon.readHistory) >= 120 {
		copy(diskMon.readHistory, diskMon.readHistory[1:])
		diskMon.readHistory[len(diskMon.readHistory)-1] = combinedRate
	} else {
		diskMon.readHistory = append(diskMon.readHistory, combinedRate)
	}
	return nil
}

func renderDiskIO(_ *tui.Model, innerW, innerH int) []string {
	diskMon.mu.RLock()
	avail := diskMon.available
	rRate := diskMon.readRate
	wRate := diskMon.writeRate
	rIOPS := diskMon.readIOPS
	wIOPS := diskMon.writeIOPS
	totR := diskMon.totalRead
	totW := diskMon.totalWritten
	devs := append([]string(nil), diskMon.devNames...)
	history := append([]float64(nil), diskMon.readHistory...)
	diskMon.mu.RUnlock()

	if !avail {
		return []string{
			tui.Row("Status", tui.StMuted.Render("Linux /proc/diskstats required")),
			tui.Row("Read", tui.StMuted.Render("0 B/s")),
			tui.Row("Write", tui.StMuted.Render("0 B/s")),
		}
	}

	devStr := "none"
	if len(devs) > 0 {
		devStr = devs[0]
		if len(devs) > 1 {
			devStr += fmt.Sprintf(" +%d more", len(devs)-1)
		}
	}

	rows := []string{
		tui.Row("Read", fmt.Sprintf("%s %-10s %s", tui.StGreen.Render("▲"), tui.Rate(rRate), tui.StMuted.Render(fmt.Sprintf("(%d IOPS)", rIOPS)))),
		tui.Row("Write", fmt.Sprintf("%s %-10s %s", tui.StCyan.Render("▼"), tui.Rate(wRate), tui.StMuted.Render(fmt.Sprintf("(%d IOPS)", wIOPS)))),
		tui.Row("Total", fmt.Sprintf("%s %s %s %s", tui.StGreen.Render(tui.Bytes(totR)), tui.StMuted.Render("in"), tui.StBorder.Render("│"), tui.StCyan.Render(tui.Bytes(totW))+" "+tui.StMuted.Render("out"))),
		tui.Row("Disk", tui.StWhite.Render(devStr)+" "+tui.StMuted.Render(fmt.Sprintf("(%d physical)", max(len(devs), 1)))),
	}

	// Draw sparkline if vertical height allows
	if innerH >= 7 && innerW >= 10 {
		sparkH := min(max(innerH-len(rows)-1, 1), 3)
		scale := tui.GraphScale(history)
		if scale < 1024*1024 {
			scale = 1024 * 1024 // at least 1 MB/s scale ceiling
		}
		rows = append(rows, tui.Row("Traffic", tui.StMuted.Render("≤"+tui.RateShort(scale)+" · I/O activity")))
		rows = append(rows, tui.Braille(history, scale, innerW, sparkH)...)
	}

	return rows
}

func readLinuxDiskStats() (diskSample, []string, error) {
	f, err := os.Open("/proc/diskstats")
	if err != nil {
		return diskSample{}, nil, err
	}
	defer f.Close()

	var sample diskSample
	var devs []string
	scanner := bufio.NewScanner(f)

	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 14 {
			continue
		}
		name := fields[2]
		if !isPhysicalWholeDisk(name) {
			continue
		}
		devs = append(devs, name)

		reads, _ := strconv.ParseInt(fields[3], 10, 64)
		readSectors, _ := strconv.ParseInt(fields[5], 10, 64)
		writes, _ := strconv.ParseInt(fields[7], 10, 64)
		writeSectors, _ := strconv.ParseInt(fields[9], 10, 64)

		sample.reads += reads
		sample.readBytes += readSectors * 512
		sample.writes += writes
		sample.writeBytes += writeSectors * 512
	}
	return sample, devs, nil
}

func isPhysicalWholeDisk(name string) bool {
	if strings.HasPrefix(name, "loop") ||
		strings.HasPrefix(name, "ram") ||
		strings.HasPrefix(name, "zram") ||
		strings.HasPrefix(name, "dm-") ||
		strings.HasPrefix(name, "sr") {
		return false
	}
	// nvme0n1 is a whole disk; nvme0n1p1 is a partition
	if strings.HasPrefix(name, "nvme") || strings.HasPrefix(name, "mmcblk") {
		return !strings.Contains(name, "p")
	}
	// sda, vda are whole disks; sda1 is a partition
	if strings.HasPrefix(name, "sd") || strings.HasPrefix(name, "vd") || strings.HasPrefix(name, "hd") || strings.HasPrefix(name, "xvd") {
		last := name[len(name)-1]
		return last < '0' || last > '9'
	}
	return false
}
