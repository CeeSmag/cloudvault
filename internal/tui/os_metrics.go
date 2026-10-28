package tui

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// StorageStats holds filesystem disk usage.
type StorageStats struct {
	TotalGB float64
	UsedGB  float64
	FreeGB  float64
	Pct     float64
	Path    string

	UsedBytes int64 // whole filesystem, not just the vault
	FreeBytes int64 // what is left for a normal user of that filesystem
}

func getStorageStats(path string) StorageStats {
	absPath := resolveStorageDir(path)
	_ = os.MkdirAll(absPath, 0755)

	var stat syscall.Statfs_t
	if err := syscall.Statfs(absPath, &stat); err != nil {
		return StorageStats{Path: absPath, TotalGB: 100, UsedGB: 10, FreeGB: 90, Pct: 10}
	}

	totalBytes := stat.Blocks * uint64(stat.Bsize)
	freeBytes := stat.Bavail * uint64(stat.Bsize)
	if freeBytes > totalBytes {
		freeBytes = totalBytes
	}
	usedBytes := totalBytes - freeBytes

	totalGB := float64(totalBytes) / (1024 * 1024 * 1024)
	usedGB := float64(usedBytes) / (1024 * 1024 * 1024)
	freeGB := float64(freeBytes) / (1024 * 1024 * 1024)
	pct := 0.0
	if totalBytes > 0 {
		pct = (float64(usedBytes) / float64(totalBytes)) * 100.0
	}

	return StorageStats{
		Path:      absPath,
		TotalGB:   totalGB,
		UsedGB:    usedGB,
		FreeGB:    freeGB,
		Pct:       pct,
		UsedBytes: int64(usedBytes),
		FreeBytes: int64(freeBytes),
	}
}

// SystemMetrics holds Linux system-wide resource metrics for btop headers.
type SystemMetrics struct {
	Hostname     string
	OSName       string
	Cores        int
	UptimeStr    string
	Load1m       float64
	Load5m       float64
	Load15m      float64
	MemTotalGB   float64
	MemUsedGB    float64
	MemPct       float64
	CloudPID     int
	CloudRSSMB   float64
	CloudThreads int
	Goroutines   int
}

var (
	osPrettyNameOnce   sync.Once
	cachedOSPrettyName string
)

func getOSPrettyName() string {
	osPrettyNameOnce.Do(func() {
		data, err := os.ReadFile("/etc/os-release")
		if err == nil {
			lines := strings.Split(string(data), "\n")
			for _, l := range lines {
				if strings.HasPrefix(l, "PRETTY_NAME=") {
					v := strings.TrimPrefix(l, "PRETTY_NAME=")
					cachedOSPrettyName = strings.Trim(v, `"'`)
					return
				}
			}
		}
		cachedOSPrettyName = "Linux"
	})
	return cachedOSPrettyName
}

func getSystemMetrics(servicePID int) SystemMetrics {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "localhost"
	}

	met := SystemMetrics{
		Hostname:   hostname,
		OSName:     getOSPrettyName(),
		Cores:      runtime.NumCPU(),
		UptimeStr:  "Up",
		Goroutines: runtime.NumGoroutine(),
	}

	if upData, err := os.ReadFile("/proc/uptime"); err == nil {
		fields := strings.Fields(string(upData))
		if len(fields) > 0 {
			if sec, err := strconv.ParseFloat(fields[0], 64); err == nil {
				h := int(sec) / 3600
				m := (int(sec) % 3600) / 60
				if h >= 24 {
					met.UptimeStr = fmt.Sprintf("%dd %dh", h/24, h%24)
				} else {
					met.UptimeStr = fmt.Sprintf("%dh %dm", h, m)
				}
			}
		}
	}

	if loadData, err := os.ReadFile("/proc/loadavg"); err == nil {
		fields := strings.Fields(string(loadData))
		if len(fields) >= 3 {
			met.Load1m, _ = strconv.ParseFloat(fields[0], 64)
			met.Load5m, _ = strconv.ParseFloat(fields[1], 64)
			met.Load15m, _ = strconv.ParseFloat(fields[2], 64)
		}
	}

	if memData, err := os.ReadFile("/proc/meminfo"); err == nil {
		var totalKB, availKB float64
		lines := strings.Split(string(memData), "\n")
		for _, l := range lines {
			parts := strings.Split(l, ":")
			if len(parts) >= 2 {
				key := strings.TrimSpace(parts[0])
				valParts := strings.Fields(parts[1])
				if len(valParts) > 0 {
					val, _ := strconv.ParseFloat(valParts[0], 64)
					if key == "MemTotal" {
						totalKB = val
					} else if key == "MemAvailable" {
						availKB = val
					}
				}
			}
		}
		if totalKB > 0 {
			usedKB := totalKB - availKB
			met.MemTotalGB = totalKB / (1024 * 1024)
			met.MemUsedGB = usedKB / (1024 * 1024)
			met.MemPct = (usedKB / totalKB) * 100.0
		}
	}

	pid := servicePID
	if pid <= 0 {
		pid = os.Getpid()
	}
	met.CloudPID = pid

	if statusData, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid)); err == nil {
		lines := strings.Split(string(statusData), "\n")
		for _, l := range lines {
			if strings.HasPrefix(l, "VmRSS:") {
				fields := strings.Fields(l)
				if len(fields) >= 2 {
					if kb, err := strconv.ParseFloat(fields[1], 64); err == nil {
						met.CloudRSSMB = kb / 1024.0
					}
				}
			} else if strings.HasPrefix(l, "Threads:") {
				fields := strings.Fields(l)
				if len(fields) >= 2 {
					met.CloudThreads, _ = strconv.Atoi(fields[1])
				}
			}
		}
	}

	return met
}

var (
	historyMu    sync.Mutex
	lastRxBytes  uint64
	lastTxBytes  uint64
	lastNetCheck time.Time
	lastRxRate   float64
	lastTxRate   float64
	lastCPUIdle  uint64
	lastCPUTotal uint64
	lastCPUPct   float64
)

// getCPUUsage calculates true live CPU utilization percentage across ticks from /proc/stat.
func getCPUUsage() float64 {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0.0
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) == 0 {
		return 0.0
	}
	fields := strings.Fields(lines[0])
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0.0
	}
	var user, nice, system, idle, iowait, irq, softirq, steal uint64
	user, _ = strconv.ParseUint(fields[1], 10, 64)
	nice, _ = strconv.ParseUint(fields[2], 10, 64)
	system, _ = strconv.ParseUint(fields[3], 10, 64)
	idle, _ = strconv.ParseUint(fields[4], 10, 64)
	if len(fields) > 5 {
		iowait, _ = strconv.ParseUint(fields[5], 10, 64)
	}
	if len(fields) > 6 {
		irq, _ = strconv.ParseUint(fields[6], 10, 64)
	}
	if len(fields) > 7 {
		softirq, _ = strconv.ParseUint(fields[7], 10, 64)
	}
	if len(fields) > 8 {
		steal, _ = strconv.ParseUint(fields[8], 10, 64)
	}

	idleAll := idle + iowait
	total := user + nice + system + idleAll + irq + softirq + steal

	historyMu.Lock()
	defer historyMu.Unlock()

	pct := lastCPUPct
	if lastCPUTotal > 0 && total > lastCPUTotal {
		totalDelta := float64(total - lastCPUTotal)
		idleDelta := float64(idleAll - lastCPUIdle)
		if totalDelta > 0 {
			pct = (1.0 - (idleDelta / totalDelta)) * 100.0
			if pct < 0 {
				pct = 0
			}
			if pct > 100 {
				pct = 100
			}
		}
	} else if lastCPUTotal == 0 {
		if loadData, err := os.ReadFile("/proc/loadavg"); err == nil {
			lFields := strings.Fields(string(loadData))
			if len(lFields) > 0 {
				if l1, err := strconv.ParseFloat(lFields[0], 64); err == nil {
					pct = (l1 / float64(runtime.NumCPU())) * 100.0
					if pct > 100 {
						pct = 100
					}
				}
			}
		}
	}
	lastCPUIdle = idleAll
	lastCPUTotal = total
	lastCPUPct = pct
	return pct
}

// getSystemUptimeFormatted returns uptime formatted as Xd:Yh:Zm:Ss or Xd:Ym:Zs.
func getSystemUptimeFormatted() string {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return "00m:00s"
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return "00m:00s"
	}
	sec, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return "00m:00s"
	}
	totalSec := int(sec)
	days := totalSec / 86400
	hours := (totalSec % 86400) / 3600
	mins := (totalSec % 3600) / 60
	secs := totalSec % 60
	if days > 0 {
		return fmt.Sprintf("%dd %02dh %02dm", days, hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%02dh %02dm %02ds", hours, mins, secs)
	}
	return fmt.Sprintf("%02dm %02ds", mins, secs)
}

// formatProcessUptime formats a process duration cleanly without awkward leading zeros.
func formatProcessUptime(dur time.Duration) string {
	totalSec := int(dur.Seconds())
	if totalSec < 0 {
		totalSec = 0
	}
	days := totalSec / 86400
	hours := (totalSec % 86400) / 3600
	mins := (totalSec % 3600) / 60
	secs := totalSec % 60

	if days > 0 {
		return fmt.Sprintf("%dd %02dh %02dm", days, hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%02dh %02dm %02ds", hours, mins, secs)
	}
	return fmt.Sprintf("%02dm %02ds", mins, secs)
}

// getCloudVaultProcessUptime calculates the exact runtime of the CloudVault server without spawning child processes.
func getCloudVaultProcessUptime(pid int, active bool, activeEnter time.Time) string {
	if !active && pid <= 0 {
		return "Offline"
	}

	if !activeEnter.IsZero() {
		return formatProcessUptime(time.Since(activeEnter))
	}

	if pid > 0 {
		if fi, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err == nil {
			return formatProcessUptime(time.Since(fi.ModTime()))
		}
	}

	if active {
		return "1s"
	}
	return "Offline"
}

func formatBytesRate(b float64) string {
	if b >= 1024*1024*1024 {
		return fmt.Sprintf("%.1f GB/s", b/(1024*1024*1024))
	}
	if b >= 1024*1024 {
		return fmt.Sprintf("%.1f MB/s", b/(1024*1024))
	}
	if b >= 1024 {
		return fmt.Sprintf("%.1f KB/s", b/1024)
	}
	return fmt.Sprintf("%.1f B/s", b)
}

func getNetTrafficRates() (rxRateStr, txRateStr string, totalRateMB float64) {
	data, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return "0.0 B/s", "0.0 B/s", 0.15
	}
	var totalRx, totalTx uint64
	lines := strings.Split(string(data), "\n")
	for _, l := range lines {
		if strings.Contains(l, ":") {
			parts := strings.Split(l, ":")
			if len(parts) >= 2 {
				iface := strings.TrimSpace(parts[0])
				if iface == "lo" {
					continue
				}
				fields := strings.Fields(parts[1])
				if len(fields) >= 9 {
					rx, _ := strconv.ParseUint(fields[0], 10, 64)
					tx, _ := strconv.ParseUint(fields[8], 10, 64)
					totalRx += rx
					totalTx += tx
				}
			}
		}
	}

	now := time.Now()
	historyMu.Lock()
	defer historyMu.Unlock()

	rxRate := lastRxRate
	txRate := lastTxRate

	if !lastNetCheck.IsZero() && now.After(lastNetCheck) {
		dur := now.Sub(lastNetCheck).Seconds()
		if dur > 0 {
			if totalRx >= lastRxBytes {
				rxRate = float64(totalRx-lastRxBytes) / dur
			}
			if totalTx >= lastTxBytes {
				txRate = float64(totalTx-lastTxBytes) / dur
			}
		}
	}
	lastRxBytes = totalRx
	lastTxBytes = totalTx
	lastNetCheck = now
	lastRxRate = rxRate
	lastTxRate = txRate

	totalBytesPerSec := rxRate + txRate
	rateMB := totalBytesPerSec / (1024 * 1024)
	if rateMB > 1.0 {
		rateMB = 1.0
	}
	if rateMB < 0.05 {
		rateMB = 0.05
	}

	return formatBytesRate(rxRate), formatBytesRate(txRate), rateMB
}
