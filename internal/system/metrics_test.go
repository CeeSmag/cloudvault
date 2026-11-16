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
	if first.MemPct != 50 || first.MemTotalGB != 8 {
		t.Fatalf("memory: %.1f%% of %.1f GB", first.MemPct, first.MemTotalGB)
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
	if second.DiskReadRate < 90000 || second.DiskWriteIOPS < 18 {
		t.Fatalf("disk read %.0f B/s, write %d IOPS", second.DiskReadRate, second.DiskWriteIOPS)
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
