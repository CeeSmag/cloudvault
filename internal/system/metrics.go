package system

// Host metrics read from /proc: CPU, memory, load, uptime, network and disk
// throughput, and the CloudVault process. Rates need two readings, so a
// Sampler keeps the previous counters; its first sample reports no rate yet.

import (
	"bufio"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Host is one reading of the machine and the CloudVault process.
type Host struct {
	Hostname string
	OSName   string
	Cores    int

	Load1, Load5, Load15 float64
	CPUPct               float64 // busy share of all CPUs since the previous sample
	MemTotalGB           float64
	MemUsedGB            float64
	MemPct               float64

	// RatesReady is false on the first sample, when no rate can be known yet.
	RatesReady bool
	RxRate     float64 // network bytes per second received, all interfaces but lo
	TxRate     float64 // network bytes per second sent

	DiskReady     bool     // /proc/diskstats was readable
	DiskReadRate  float64  // bytes per second read from the physical disks
	DiskWriteRate float64  // bytes per second written
	DiskReadIOPS  int      // read operations per second
	DiskWriteIOPS int      // write operations per second
	DiskDevices   []string // the physical whole disks counted, such as nvme0n1

	Uptime string // the machine's uptime, such as "02h 05m 10s"

	CloudPID     int     // the service's process, or this program's when the service has none
	CloudRSSMB   float64 // its resident memory
	CloudThreads int
	Goroutines   int // this program's goroutines
}

// Sampler reads Host, remembering the counters it needs for the next rate.
// Its zero value is ready to use, and it is safe for concurrent use.
type Sampler struct {
	mu sync.Mutex

	at                  time.Time
	cpuIdle, cpuTotal   uint64
	cpuPct              float64
	rxBytes, txBytes    uint64
	rxRate, txRate      float64
	disk                diskCounters
	diskAt              time.Time
	readRate, writeRate float64
	readIOPS, writeIOPS int
}

// procRoot is where /proc is read from (a variable so tests can use files).
var procRoot = "/proc"

// Sample reads the machine now. servicePID is the CloudVault service's main
// process (0 when it is not running); its memory and threads are reported.
func (s *Sampler) Sample(servicePID int) Host {
	h := readHost(servicePID)
	now := time.Now()

	s.mu.Lock()
	defer s.mu.Unlock()

	h.CPUPct = s.sampleCPU(h)
	rx, tx, netOK := readNetCounters()
	if netOK && !s.at.IsZero() {
		if dur := now.Sub(s.at).Seconds(); dur > 0 {
			if rx >= s.rxBytes {
				s.rxRate = float64(rx-s.rxBytes) / dur
			}
			if tx >= s.txBytes {
				s.txRate = float64(tx-s.txBytes) / dur
			}
		}
		h.RatesReady = true
	}
	if netOK {
		s.rxBytes, s.txBytes = rx, tx
	}
	h.RxRate, h.TxRate = s.rxRate, s.txRate

	disk, devs, diskErr := readDiskCounters()
	if diskErr == nil {
		h.DiskReady, h.DiskDevices = true, devs
		if !s.diskAt.IsZero() {
			if el := now.Sub(s.diskAt).Seconds(); el > 0.1 && el < 10 {
				s.readRate = rateUint64(disk.readBytes, s.disk.readBytes, el, s.readRate)
				s.writeRate = rateUint64(disk.writeBytes, s.disk.writeBytes, el, s.writeRate)
				s.readIOPS = int(rateUint64(disk.reads, s.disk.reads, el, float64(s.readIOPS)))
				s.writeIOPS = int(rateUint64(disk.writes, s.disk.writes, el, float64(s.writeIOPS)))
			}
		}
		s.disk, s.diskAt = disk, now
	}
	h.DiskReadRate, h.DiskWriteRate = s.readRate, s.writeRate
	h.DiskReadIOPS, h.DiskWriteIOPS = s.readIOPS, s.writeIOPS

	s.at = now
	return h
}

// rateUint64 is (cur - prev) per second, or fallback when the counter went backwards.
func rateUint64(cur, prev uint64, seconds, fallback float64) float64 {
	if cur < prev {
		return fallback
	}
	return float64(cur-prev) / seconds
}

// sampleCPU is the busy share since the previous call; the first call
// estimates it from the load average. s.mu is held.
func (s *Sampler) sampleCPU(h Host) float64 {
	idle, total, ok := readCPUCounters()
	if !ok {
		return s.cpuPct
	}
	pct := s.cpuPct
	switch {
	case s.cpuTotal > 0 && total > s.cpuTotal:
		totalDelta := float64(total - s.cpuTotal)
		idleDelta := float64(idle - s.cpuIdle)
		pct = min(max((1-idleDelta/totalDelta)*100, 0), 100)
	case s.cpuTotal == 0:
		pct = min(h.Load1/float64(max(h.Cores, 1))*100, 100)
	}
	s.cpuIdle, s.cpuTotal, s.cpuPct = idle, total, pct
	return pct
}

var (
	hostnameOnce   sync.Once
	cachedHostname string
)

func hostName() string {
	hostnameOnce.Do(func() {
		h, err := os.Hostname()
		if err != nil || h == "" {
			h = "localhost"
		}
		cachedHostname = h
	})
	return cachedHostname
}

// readHost reads everything that needs no previous sample.
func readHost(servicePID int) Host {
	h := Host{
		Hostname:   hostName(),
		OSName:     osPrettyName(),
		Cores:      runtime.NumCPU(),
		Uptime:     "00m 00s",
		Goroutines: runtime.NumGoroutine(),
	}
	if sec, ok := readUptimeSeconds(); ok {
		h.Uptime = FormatUptime(time.Duration(sec * float64(time.Second)))
	}
	if data, err := os.ReadFile(procRoot + "/loadavg"); err == nil {
		if f := strings.Fields(string(data)); len(f) >= 3 {
			h.Load1, _ = strconv.ParseFloat(f[0], 64) // a garbled field reads as 0
			h.Load5, _ = strconv.ParseFloat(f[1], 64)
			h.Load15, _ = strconv.ParseFloat(f[2], 64)
		}
	}
	readMemory(&h)

	pid := servicePID
	if pid <= 0 {
		pid = os.Getpid()
	}
	h.CloudPID = pid
	readProcess(&h, pid)
	return h
}

func readUptimeSeconds() (float64, bool) {
	data, err := os.ReadFile(procRoot + "/uptime")
	if err != nil {
		return 0, false
	}
	f := strings.Fields(string(data))
	if len(f) == 0 {
		return 0, false
	}
	sec, err := strconv.ParseFloat(f[0], 64)
	return sec, err == nil
}

func readMemory(h *Host) {
	f, err := os.Open(procRoot + "/meminfo")
	if err != nil {
		return
	}
	defer f.Close()
	var totalKB, availKB float64
	var gotTotal, gotAvail bool
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		l := sc.Text()
		if !gotTotal && strings.HasPrefix(l, "MemTotal:") {
			if flds := strings.Fields(l[len("MemTotal:"):]); len(flds) > 0 {
				if v, err := strconv.ParseFloat(flds[0], 64); err == nil {
					totalKB = v
					gotTotal = true
				}
			}
		} else if !gotAvail && strings.HasPrefix(l, "MemAvailable:") {
			if flds := strings.Fields(l[len("MemAvailable:"):]); len(flds) > 0 {
				if v, err := strconv.ParseFloat(flds[0], 64); err == nil {
					availKB = v
					gotAvail = true
				}
			}
		}
		if gotTotal && gotAvail {
			break
		}
	}
	if totalKB > 0 {
		used := totalKB - availKB
		h.MemTotalGB = totalKB / (1024 * 1024)
		h.MemUsedGB = used / (1024 * 1024)
		h.MemPct = used / totalKB * 100
	}
}

func readProcess(h *Host, pid int) {
	f, err := os.Open(fmt.Sprintf("%s/%d/status", procRoot, pid))
	if err != nil {
		return
	}
	defer f.Close()
	var gotRSS, gotThreads bool
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		l := sc.Text()
		if !gotRSS && strings.HasPrefix(l, "VmRSS:") {
			if flds := strings.Fields(l[len("VmRSS:"):]); len(flds) > 0 {
				if kb, err := strconv.ParseFloat(flds[0], 64); err == nil {
					h.CloudRSSMB = kb / 1024
					gotRSS = true
				}
			}
		} else if !gotThreads && strings.HasPrefix(l, "Threads:") {
			if flds := strings.Fields(l[len("Threads:"):]); len(flds) > 0 {
				if n, err := strconv.Atoi(flds[0]); err == nil {
					h.CloudThreads = n
					gotThreads = true
				}
			}
		}
		if gotRSS && gotThreads {
			break
		}
	}
}

var (
	osPrettyNameOnce   sync.Once
	cachedOSPrettyName string
)

// osPrettyName is PRETTY_NAME from /etc/os-release, read once.
func osPrettyName() string {
	osPrettyNameOnce.Do(func() {
		cachedOSPrettyName = "Linux"
		data, err := os.ReadFile("/etc/os-release")
		if err != nil {
			return
		}
		for _, l := range strings.Split(string(data), "\n") {
			if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
				cachedOSPrettyName = strings.Trim(v, `"'`)
				return
			}
		}
	})
	return cachedOSPrettyName
}

// readCPUCounters reads the idle and total jiffies of all CPUs from the first line of /proc/stat.
func readCPUCounters() (idle, total uint64, ok bool) {
	f, err := os.Open(procRoot + "/stat")
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	var buf [256]byte
	n, _ := f.Read(buf[:])
	if n == 0 {
		return 0, 0, false
	}
	line, _, _ := strings.Cut(string(buf[:n]), "\n")
	flds := strings.Fields(line)
	if len(flds) < 5 || flds[0] != "cpu" {
		return 0, 0, false
	}
	var v [8]uint64
	for i := 0; i < len(v) && i+1 < len(flds); i++ {
		v[i], _ = strconv.ParseUint(flds[i+1], 10, 64) // a garbled field counts as 0
	}
	user, nice, system, idleT, iowait, irq, softirq, steal := v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7]
	idle = idleT + iowait
	return idle, user + nice + system + idle + irq + softirq + steal, true
}

// readNetCounters sums received and sent bytes over every interface but lo.
func readNetCounters() (rx, tx uint64, ok bool) {
	data, err := os.ReadFile(procRoot + "/net/dev")
	if err != nil {
		return 0, 0, false
	}
	for _, l := range strings.Split(string(data), "\n") {
		iface, rest, found := strings.Cut(l, ":")
		if !found || strings.TrimSpace(iface) == "lo" {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		r, _ := strconv.ParseUint(f[0], 10, 64) // a garbled field counts as 0
		t, _ := strconv.ParseUint(f[8], 10, 64)
		rx += r
		tx += t
	}
	return rx, tx, true
}

type diskCounters struct {
	reads, writes         uint64
	readBytes, writeBytes uint64
}

// readDiskCounters sums the counters of the physical whole disks.
func readDiskCounters() (diskCounters, []string, error) {
	f, err := os.Open(procRoot + "/diskstats")
	if err != nil {
		return diskCounters{}, nil, fmt.Errorf("reading disk statistics: %w", err)
	}
	defer f.Close()
	var c diskCounters
	var devs []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 14 || !isPhysicalWholeDisk(fields[2]) {
			continue
		}
		devs = append(devs, fields[2])
		reads, _ := strconv.ParseUint(fields[3], 10, 64) // a garbled field counts as 0
		readSectors, _ := strconv.ParseUint(fields[5], 10, 64)
		writes, _ := strconv.ParseUint(fields[7], 10, 64)
		writeSectors, _ := strconv.ParseUint(fields[9], 10, 64)
		c.reads += reads
		c.readBytes += readSectors * 512
		c.writes += writes
		c.writeBytes += writeSectors * 512
	}
	if err := sc.Err(); err != nil {
		return diskCounters{}, nil, fmt.Errorf("reading disk statistics: %w", err)
	}
	return c, devs, nil
}

// isPhysicalWholeDisk tells a whole physical disk (sda, nvme0n1) from a
// partition, a loop or RAM device, or a device-mapper volume.
func isPhysicalWholeDisk(name string) bool {
	for _, p := range []string{"loop", "ram", "zram", "dm-", "sr"} {
		if strings.HasPrefix(name, p) {
			return false
		}
	}
	if strings.HasPrefix(name, "nvme") || strings.HasPrefix(name, "mmcblk") {
		return !strings.Contains(name, "p") // nvme0n1p1 is a partition
	}
	for _, p := range []string{"sd", "vd", "hd", "xvd"} {
		if strings.HasPrefix(name, p) {
			last := name[len(name)-1]
			return last < '0' || last > '9' // sda1 is a partition
		}
	}
	return false
}

// Disk is the filesystem the storage folder is on.
type Disk struct {
	Path      string // the resolved storage folder
	Readable  bool   // statfs worked; the figures below are zero when it did not
	TotalGB   float64
	UsedGB    float64
	FreeGB    float64
	Pct       float64
	UsedBytes int64 // the whole filesystem, not just the vault
	FreeBytes int64 // what is left for an ordinary user of that filesystem
}

// ReadDisk measures the filesystem that holds path (already resolved).
func ReadDisk(path string) Disk {
	d := Disk{Path: path}
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return d
	}
	total := st.Blocks * uint64(st.Bsize)
	free := min(st.Bavail*uint64(st.Bsize), total)
	used := total - free
	const gb = 1024 * 1024 * 1024
	d.Readable = true
	d.TotalGB, d.UsedGB, d.FreeGB = float64(total)/gb, float64(used)/gb, float64(free)/gb
	if total > 0 {
		d.Pct = float64(used) / float64(total) * 100
	}
	d.UsedBytes, d.FreeBytes = int64(used), int64(free)
	return d
}

// FormatUptime writes a duration the way the dashboard shows uptimes:
// "05m 03s", "02h 05m 10s" or "3d 04h 10m".
func FormatUptime(d time.Duration) string {
	total := max(int(d.Seconds()), 0)
	days, hours := total/86400, total%86400/3600
	mins, secs := total%3600/60, total%60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %02dh %02dm", days, hours, mins)
	case hours > 0:
		return fmt.Sprintf("%02dh %02dm %02ds", hours, mins, secs)
	}
	return fmt.Sprintf("%02dm %02ds", mins, secs)
}

// processUptime is how long the service has run: since systemd started it,
// or since its /proc entry appeared, or "Offline".
func processUptime(pid int, active bool, activeEnter time.Time) string {
	switch {
	case !active && pid <= 0:
		return "Offline"
	case !activeEnter.IsZero():
		return FormatUptime(time.Since(activeEnter))
	}
	if pid > 0 {
		if fi, err := os.Stat(fmt.Sprintf("%s/%d", procRoot, pid)); err == nil {
			return FormatUptime(time.Since(fi.ModTime()))
		}
	}
	if active {
		return "00m 01s"
	}
	return "Offline"
}
