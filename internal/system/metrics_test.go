package system

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// fakeProc writes a /proc tree with the given files and points procRoot at
// it for the test.
func fakeProc(t *testing.T, files map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	prev := procRoot
	procRoot = dir
	t.Cleanup(func() { procRoot = prev })
}

const netDev = `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 9999 0 0 0 0 0 0 0 9999 0 0 0 0 0 0 0
  eth0: %d 0 0 0 0 0 0 0 %d 0 0 0 0 0 0 0
`

const diskStats = `   8       0 sda %d 0 %d 0 %d 0 %d 0 0 0 0 0 0 0 0 0
   8       1 sda1 5 0 5 0 5 0 5 0 0 0 0 0 0 0 0 0
   7       0 loop0 9 0 9 0 9 0 9 0 0 0 0 0 0 0 0 0
`

func TestSamplerRates(t *testing.T) {
	files := map[string]string{
		"stat":      "cpu  100 0 100 800 0 0 0 0\n",
		"loadavg":   "0.50 0.40 0.30 1/100 42\n",
		"uptime":    "3725.5 100.0\n",
		"meminfo":   "MemTotal: 8388608 kB\nMemAvailable: 4194304 kB\n",
		"net/dev":   fmt.Sprintf(netDev, 1000, 500),
		"diskstats": fmt.Sprintf(diskStats, 10, 100, 20, 200),
	}
	fakeProc(t, files)
	var s Sampler
	first := s.Sample(0)
	if first.RatesReady {
		t.Fatal("the first sample cannot know a rate")
	}
	if first.Cores != runtime.NumCPU() || first.Load1 != 0.5 || first.Uptime != "01h 02m 05s" {
		t.Fatalf("first sample: %+v", first)
	}
	if first.MemPct != 50 || first.MemTotalGB != 8 || first.MemUsedGB != 4 {
		t.Fatalf("memory: %.1f%% used %.1f GB of %.1f GB", first.MemPct, first.MemUsedGB, first.MemTotalGB)
	}
	wantInitialCPU := min(first.Load1/float64(max(first.Cores, 1))*100, 100)
	if first.CPUPct != wantInitialCPU {
		t.Fatalf("initial CPU = %.4f, want %.4f", first.CPUPct, wantInitialCPU)
	}
	if !first.DiskReady || len(first.DiskDevices) != 1 || first.DiskDevices[0] != "sda" {
		t.Fatalf("disks: %v (ready %v)", first.DiskDevices, first.DiskReady)
	}

	// Pretend a second went by with more traffic and CPU work.
	s.mu.Lock()
	s.at = s.at.Add(-time.Second)
	s.diskAt = s.diskAt.Add(-time.Second)
	s.mu.Unlock()
	files["stat"] = "cpu  150 0 150 900 0 0 0 0\n"
	files["net/dev"] = fmt.Sprintf(netDev, 3000, 1500)
	files["diskstats"] = fmt.Sprintf(diskStats, 20, 300, 40, 600)
	fakeProc(t, files)

	second := s.Sample(0)
	if !second.RatesReady {
		t.Fatal("the second sample has rates")
	}
	if second.RxRate < 1800 || second.RxRate > 2100 || second.TxRate < 900 || second.TxRate > 1050 {
		t.Fatalf("network rates rx %.0f tx %.0f, want about 2000 and 1000", second.RxRate, second.TxRate)
	}
	if second.CPUPct != 50 {
		t.Fatalf("CPU = %.1f%%, want 50%% (100 busy of 200 jiffies)", second.CPUPct)
	}
	if second.DiskReadRate < 90000 || second.DiskWriteRate < 180000 || second.DiskReadIOPS < 8 || second.DiskWriteIOPS < 18 {
		t.Fatalf("disk read %.0f B/s (%d IOPS), write %.0f B/s (%d IOPS)", second.DiskReadRate, second.DiskReadIOPS, second.DiskWriteRate, second.DiskWriteIOPS)
	}

	// Zero delta in network counters yields 0 rate (not stale previous rate).
	s.mu.Lock()
	s.at = s.at.Add(-time.Second)
	s.diskAt = s.diskAt.Add(-11 * time.Second) // >= 10s window keeps previous disk rate
	s.mu.Unlock()
	third := s.Sample(0)
	if third.RxRate != 0 || third.TxRate != 0 {
		t.Fatalf("zero delta network rates: rx=%.1f tx=%.1f, want 0", third.RxRate, third.TxRate)
	}
	if third.DiskReadRate != second.DiskReadRate || third.DiskWriteRate != second.DiskWriteRate {
		t.Fatalf("stale >=10s disk window should keep prior rates: got %.1f/%.1f want %.1f/%.1f", third.DiskReadRate, third.DiskWriteRate, second.DiskReadRate, second.DiskWriteRate)
	}
}

func TestRateAndProcessAndCPUCounters(t *testing.T) {
	if got := rateUint64(5, 10, 2, 42); got != 42 {
		t.Errorf("backwards counter: rateUint64 = %v, want 42", got)
	}
	if got := rateUint64(10, 10, 2, 42); got != 0 {
		t.Errorf("zero diff: rateUint64 = %v, want 0", got)
	}
	if got := rateUint64(20, 10, 2, 42); got != 5 {
		t.Errorf("positive diff: rateUint64 = %v, want 5", got)
	}

	fakeProc(t, map[string]string{
		"stat":        "cpu 10 2 3 40 5 6 7 8\n",
		"loadavg":     "1.25 0.75 0.50\n",
		"meminfo":     "MemTotal: 0 kB\nMemAvailable: 0 kB\n",
		"4242/status": "Name:\tcloudvault\nVmRSS:\t2048 kB\nThreads:\t7\n",
	})

	idle, total, ok := readCPUCounters()
	if !ok || idle != 45 || total != 81 {
		t.Fatalf("readCPUCounters() = (%d, %d, %v), want (45, 81, true)", idle, total, ok)
	}
	h := readHost(4242)
	if h.CloudPID != 4242 || h.CloudRSSMB != 2 || h.CloudThreads != 7 {
		t.Fatalf("readHost(4242) process = pid:%d rss:%.1f threads:%d", h.CloudPID, h.CloudRSSMB, h.CloudThreads)
	}
	if h.Load1 != 1.25 || h.Load5 != 0.75 || h.Load15 != 0.50 {
		t.Fatalf("loadavg = (%.2f, %.2f, %.2f), want (1.25, 0.75, 0.50)", h.Load1, h.Load5, h.Load15)
	}
	if h.MemTotalGB != 0 || h.MemPct != 0 {
		t.Fatalf("zero meminfo = %.1f GB / %.1f%%, want 0", h.MemTotalGB, h.MemPct)
	}

	// Minimum valid 5-field /proc/stat line.
	fakeProc(t, map[string]string{"stat": "cpu 1 2 3 4\n"})
	if idle, total, ok := readCPUCounters(); !ok || idle != 4 || total != 10 {
		t.Fatalf("5-field stat = (%d, %d, %v), want (4, 10, true)", idle, total, ok)
	}
}

func TestSamplerWithoutProc(t *testing.T) {
	fakeProc(t, map[string]string{})
	var s Sampler
	h := s.Sample(0)
	if h.DiskReady || h.RatesReady || h.Cores < 1 || h.Uptime != "00m 00s" {
		t.Fatalf("empty /proc: %+v", h)
	}
}

func TestReadDisk(t *testing.T) {
	t.Parallel()
	d := ReadDisk(t.TempDir())
	if !d.Readable || d.FreeGB > d.TotalGB || d.UsedBytes < 0 || d.FreeBytes < 0 {
		t.Fatalf("ReadDisk: %+v", d)
	}
	if missing := ReadDisk(filepath.Join(t.TempDir(), "nope")); missing.Readable {
		t.Fatalf("a missing folder is not readable: %+v", missing)
	}
}

func TestFormatUptime(t *testing.T) {
	t.Parallel()
	tests := []struct {
		d    time.Duration
		want string
	}{
		{0, "00m 00s"},
		{45 * time.Second, "00m 45s"},
		{125 * time.Second, "02m 05s"},
		{3665 * time.Second, "01h 01m 05s"},
		{90000 * time.Second, "1d 01h 00m"},
		{-time.Second, "00m 00s"},
	}
	for _, tt := range tests {
		if got := FormatUptime(tt.d); got != tt.want {
			t.Errorf("FormatUptime(%v) = %q, want %q", tt.d, got, tt.want)
		}
	}
}

func TestIsPhysicalWholeDisk(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"sda": true, "sda1": false, "nvme0n1": true, "nvme0n1p2": false,
		"loop0": false, "zram0": false, "dm-0": false, "vdb": true, "mmcblk0": true, "mmcblk0p1": false,
	} {
		if got := isPhysicalWholeDisk(name); got != want {
			t.Errorf("isPhysicalWholeDisk(%q) = %v, want %v", name, got, want)
		}
	}
}
