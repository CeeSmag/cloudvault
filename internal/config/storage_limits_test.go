package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSizeMB(t *testing.T) {
	ok := map[string]int64{
		"750":      750,
		"500MB":    500,
		"500 mb":   500,
		" 20GB ":   20 * 1024,
		"20 gib":   20 * 1024,
		"1.5G":     1536,
		".5gb":     512,
		"2T":       2 * 1024 * 1024,
		"0":        0,
		"1.9":      1, // fractions of a megabyte are dropped
		"8388607T": 8388607 * 1024 * 1024,
	}
	for in, want := range ok {
		got, err := ParseSizeMB(in)
		if err != nil || got != want {
			t.Errorf("ParseSizeMB(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "  ", "-5", "-5GB", "GB", "lots", "20 PB", "1e5", "1.2.3", "NaN", "Inf", "99999999999999999999", "8388608TB"} {
		if got, err := ParseSizeMB(in); err == nil {
			t.Errorf("ParseSizeMB(%q) = %d, want an error", in, got)
		}
	}
}

func TestFormatMB(t *testing.T) {
	cases := map[int64]string{
		500:             "500 MB",
		1024:            "1 GB",
		1536:            "1.5 GB",
		20 * 1024:       "20 GB",
		1024 * 1024:     "1 TB",
		3 * 1024 * 1024: "3 TB",
	}
	for mb, want := range cases {
		if got := FormatMB(mb); got != want {
			t.Errorf("FormatMB(%d) = %q, want %q", mb, got, want)
		}
	}
}

func TestNormalizeStorage(t *testing.T) {
	cases := []struct {
		limit, reserve         int64
		wantLimit, wantReserve int64
		warns                  int
	}{
		{0, 1024, 0, 1024, 0},
		{20 * 1024, 500, 20 * 1024, 500, 0},
		{-1, 1024, 0, 1024, 1},
		{100, 1024, MinStorageMB, 1024, 1},
		{0, 0, 0, MinStorageMB, 1},
		{0, -50, 0, MinStorageMB, 1},
		{MaxSizeMB + 1, MaxSizeMB + 1, MaxSizeMB, MaxSizeMB, 0},
	}
	for _, c := range cases {
		cfg := &Config{StorageLimitMB: c.limit, DiskReserveMB: c.reserve}
		warns := cfg.NormalizeStorage()
		if cfg.StorageLimitMB != c.wantLimit || cfg.DiskReserveMB != c.wantReserve || len(warns) != c.warns {
			t.Errorf("Normalize(%d, %d) = (%d, %d) %v; want (%d, %d) with %d warnings",
				c.limit, c.reserve, cfg.StorageLimitMB, cfg.DiskReserveMB, warns, c.wantLimit, c.wantReserve, c.warns)
		}
	}
	if d := DefaultConfig(); d.StorageLimitMB != 0 || d.DiskReserveMB != 1024 {
		t.Errorf("defaults: limit %d reserve %d, want Max Storage and 1 GB", d.StorageLimitMB, d.DiskReserveMB)
	}
}

// A hand-edited file is read as well as it can be and never stops a start.
func TestLoadConfigStorageSizes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".config", "couldvault-config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if got := ConfigFilePath(); !strings.HasPrefix(got, home) {
		t.Fatalf("the configuration path %q is outside the temporary home %q", got, home)
	}
	cases := []struct {
		json                   string
		wantLimit, wantReserve int64
	}{
		{`{}`, 0, DefaultDiskReserveMB},
		{`{"storage_limit_mb":20480,"disk_reserve_mb":10240}`, 20480, 10240},
		{`{"storage_limit_mb":"20GB","disk_reserve_mb":"600 MB"}`, 20480, 600},
		{`{"storage_limit_mb":"lots","disk_reserve_mb":true}`, 0, DefaultDiskReserveMB},
		{`{"storage_limit_mb":-7,"disk_reserve_mb":0}`, 0, MinStorageMB},
		{`{"storage_limit_mb":12,"disk_reserve_mb":1e300}`, MinStorageMB, MaxSizeMB},
		{`{"storage_limit_mb":-1e300}`, 0, DefaultDiskReserveMB},
		{`{"max_upload_mb":5000,"listen_addr":"127.0.0.1:1"}`, 0, DefaultDiskReserveMB},
	}
	for _, c := range cases {
		if err := os.WriteFile(path, []byte(c.json), 0600); err != nil {
			t.Fatal(err)
		}
		cfg := LoadConfig()
		if cfg.StorageLimitMB != c.wantLimit || cfg.DiskReserveMB != c.wantReserve {
			t.Errorf("%s: limit %d reserve %d, want %d and %d", c.json, cfg.StorageLimitMB, cfg.DiskReserveMB, c.wantLimit, c.wantReserve)
		}
	}

	// Saving never writes a value out of range, and drops retired keys.
	cfg := LoadConfig()
	cfg.StorageLimitMB, cfg.DiskReserveMB = 3, 3
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), `"storage_limit_mb": 500`) || !strings.Contains(string(data), `"disk_reserve_mb": 500`) {
		t.Errorf("saved out-of-range values: %s", data)
	}
	if strings.Contains(string(data), "max_upload") {
		t.Errorf("a retired key was saved again: %s", data)
	}
}

const gb = int64(1) << 30

func TestCheckStorageLimit(t *testing.T) {
	disk := SpaceFacts{FreeBytes: 100 * gb, UsedBytes: 50 * gb}
	// The folder could grow to what it holds plus the free space, minus the reserve.
	if hi := StorageLimitMax(1024, disk); hi != 149*1024 {
		t.Fatalf("max = %d MB, want 149 GB", hi)
	}
	for _, mb := range []int64{500, 20 * 1024, 149 * 1024} {
		if err := CheckStorageLimit(mb, 1024, disk); err != nil {
			t.Errorf("%d MB refused: %v", mb, err)
		}
	}
	var re *RangeError
	if err := CheckStorageLimit(499, 1024, disk); !errors.As(err, &re) || re.Nearest() != 500 || !strings.Contains(err.Error(), "lower than 500 MB") {
		t.Errorf("499 MB: %v", err)
	}
	if err := CheckStorageLimit(150*1024, 1024, disk); !errors.As(err, &re) || re.Nearest() != 149*1024 || !strings.Contains(err.Error(), "more than 149 GB") {
		t.Errorf("150 GB: %v", err)
	}

	// While the folder is being measured only the free space counts.
	if hi := StorageLimitMax(1024, SpaceFacts{FreeBytes: 100 * gb, UsedBytes: -1}); hi != 99*1024 {
		t.Errorf("unknown use: max = %d MB, want 99 GB", hi)
	}

	// A nearly full disk has room for no limit at all.
	tiny := SpaceFacts{FreeBytes: 1 * gb, UsedBytes: 0}
	err := CheckStorageLimit(500, 1024, tiny)
	if !errors.As(err, &re) || re.Fits() || !strings.Contains(err.Error(), "no storage limit fits") {
		t.Errorf("tiny disk: %v", err)
	}

	if !LimitBelowUsed(20*1024, disk) || LimitBelowUsed(60*1024, disk) || LimitBelowUsed(0, disk) {
		t.Error("LimitBelowUsed is wrong")
	}
	if LimitBelowUsed(500, SpaceFacts{FreeBytes: gb, UsedBytes: -1}) {
		t.Error("an unknown use cannot be over a limit")
	}
}

func TestCheckReserve(t *testing.T) {
	disk := SpaceFacts{FreeBytes: 10 * gb, UsedBytes: 0}
	for _, mb := range []int64{500, 1024, 10 * 1024} {
		if err := CheckReserve(mb, disk); err != nil {
			t.Errorf("%d MB refused: %v", mb, err)
		}
	}
	var re *RangeError
	if err := CheckReserve(100, disk); !errors.As(err, &re) || re.Nearest() != 500 {
		t.Errorf("100 MB: %v", err)
	}
	if err := CheckReserve(11*1024, disk); !errors.As(err, &re) || re.Nearest() != 10*1024 || !strings.Contains(err.Error(), "more than 10 GB") {
		t.Errorf("11 GB: %v", err)
	}
	if err := CheckReserve(500, SpaceFacts{FreeBytes: 300 << 20}); !errors.As(err, &re) || re.Fits() {
		t.Errorf("300 MB free: %v", err)
	}
}

// Update keeps what it does not change: a program holding an older copy of
// the settings (the running server) must not undo a newer save.
func TestUpdateKeepsOtherSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := ConfigFilePath(); !strings.HasPrefix(got, home) {
		t.Fatalf("the configuration path %q is outside the temporary home %q", got, home)
	}
	old := LoadConfig() // what the server started with

	saved := LoadConfig() // the dashboard saves a limit afterwards
	saved.StorageLimitMB, saved.MasterPassword = 20480, "new-password"
	if err := SaveConfig(saved); err != nil {
		t.Fatal(err)
	}

	old.TailscaleHostname = "cloudvault-office"
	if err := Update(func(c *Config) { c.TailscaleHostname = old.TailscaleHostname }); err != nil {
		t.Fatal(err)
	}
	got := LoadConfig()
	if got.TailscaleHostname != "cloudvault-office" {
		t.Errorf("the change was not saved: %q", got.TailscaleHostname)
	}
	if got.StorageLimitMB != 20480 || !VerifyPassword("new-password", got.MasterPassword) {
		t.Errorf("Update undid a newer save: limit %d, password %q", got.StorageLimitMB, got.MasterPassword)
	}
}
