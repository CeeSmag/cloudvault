package tui

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSystemMetricsCores(t *testing.T) {
	met := getSystemMetrics(0)
	if met.Cores < 1 {
		t.Errorf("met.Cores = %d, expected >= 1", met.Cores)
	}
	if met.Cores != runtime.NumCPU() {
		t.Errorf("met.Cores = %d, want runtime.NumCPU() = %d", met.Cores, runtime.NumCPU())
	}
}

func TestStorageStatsClamped(t *testing.T) {
	tmp := t.TempDir()
	st := getStorageStats(tmp)
	if st.FreeGB > st.TotalGB {
		t.Errorf("free (%f GB) > total (%f GB)", st.FreeGB, st.TotalGB)
	}
	if st.UsedBytes < 0 || st.FreeBytes < 0 {
		t.Errorf("negative byte counts: used=%d, free=%d", st.UsedBytes, st.FreeBytes)
	}
}

func TestFormatProcessUptime(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{0, "00m 00s"},
		{45 * time.Second, "00m 45s"},
		{125 * time.Second, "02m 05s"},
		{3665 * time.Second, "01h 01m 05s"},
		{90000 * time.Second, "1d 01h 00m"},
	}
	for _, tc := range cases {
		if got := formatProcessUptime(tc.d); got != tc.want {
			t.Errorf("formatProcessUptime(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}

func TestFormatBytesRate(t *testing.T) {
	if got := formatBytesRate(500); !strings.Contains(got, "B/s") {
		t.Errorf("formatBytesRate(500) = %q, want B/s", got)
	}
	if got := formatBytesRate(1024 * 1024 * 5); !strings.Contains(got, "5.0 MB/s") {
		t.Errorf("formatBytesRate(5MB) = %q, want 5.0 MB/s", got)
	}
}
