package system

import (
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/config"
)

func TestSetup_ReadSetupAndShortPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// Fully ready setup
	cfg := config.Config{
		MasterPassword:   "hashed",
		StorageDir:       filepath.Join(home, "VaultStorage"),
		TailscaleEnabled: true,
		TailscaleHTTPS:   true,
	}
	svc := ServiceState{
		Online:    true,
		Port:      "8080",
		OnNetwork: true,
		Unit:      ServiceStatus{Active: true, Enabled: true},
	}
	rem := RemoteStatus{Connected: true, ServeActive: true}

	s := ReadSetup(cfg, svc, rem)
	if ok, total := s.Ready(); ok != 6 || total != 6 {
		t.Fatalf("Ready() = (%d, %d), want (6, 6)", ok, total)
	}
	if !s.Password.IsDone() || s.Password.IsTodo() || s.Password.IsWrong() || s.Password.IsOptional() {
		t.Fatalf("Password step predicates = %+v", s.Password)
	}

	// Todo & Optional & Wrong branches
	s2 := ReadSetup(
		config.Config{StorageDir: ""},
		ServiceState{StorageProblem: "not set", OnNetwork: false, Unit: ServiceStatus{Active: true}},
		RemoteStatus{},
	)
	if !s2.Password.IsTodo() || !s2.Storage.IsTodo() || !s2.Server.IsWrong() || !s2.Boot.IsTodo() || !s2.Network.IsOptional() || !s2.Remote.IsOptional() {
		t.Fatalf("s2 = %+v", s2)
	}

	// Stale password, storage permission wrong, firewall blocking, remote sub-states
	s3 := ReadSetup(
		config.Config{MasterPassword: "x", TailscaleEnabled: true, TailscaleHTTPS: true},
		ServiceState{
			StorageProblem: "not writable",
			OnNetwork:      true,
			Port:           "8080",
			LAN:            []string{"http://192.0.2.10:8080"},
			Firewall:       FirewallState{Installed: true, Enabled: true},
		},
		RemoteStatus{StalePassword: true, Err: "service down"},
	)
	if !s3.Password.IsWrong() || !s3.Storage.IsWrong() || !s3.Server.IsTodo() || !s3.Network.IsWrong() || !s3.Remote.IsTodo() {
		t.Fatalf("s3 = %+v", s3)
	}

	// Remote login pending, not connected, HTTPS inactive
	rPending := ReadSetup(config.Config{TailscaleEnabled: true}, ServiceState{Online: true}, RemoteStatus{LoginPending: true})
	if !rPending.Remote.IsTodo() || !strings.Contains(rPending.Remote.Detail, "Log in") {
		t.Fatalf("rPending = %+v", rPending.Remote)
	}
	rNeedLogin := ReadSetup(config.Config{TailscaleEnabled: true}, ServiceState{Online: true}, RemoteStatus{})
	if !rNeedLogin.Remote.IsTodo() || !strings.Contains(rNeedLogin.Remote.Detail, "Log in") {
		t.Fatalf("rNeedLogin = %+v", rNeedLogin.Remote)
	}
	rNoHTTPS := ReadSetup(config.Config{TailscaleEnabled: true, TailscaleHTTPS: true}, ServiceState{Online: true}, RemoteStatus{Connected: true, ServeActive: false})
	if !rNoHTTPS.Remote.IsWrong() {
		t.Fatalf("rNoHTTPS = %+v", rNoHTTPS.Remote)
	}

	// ShortPath & capitalize
	if ShortPath("", 10) != "not set" {
		t.Fatal("empty ShortPath")
	}
	longPath := filepath.Join(home, "very", "deep", "nested", "folder", "VaultStorage")
	if got := ShortPath(longPath, 10); got != "VaultStorage" {
		t.Fatalf("ShortPath long = %q", got)
	}
	if capitalize("") != "" || capitalize("abc") != "Abc" {
		t.Fatal("capitalize mismatch")
	}
}

func TestEval_CalculateTuningMatrix(t *testing.T) {
	cases := []struct {
		drive   DriveType
		net     NetworkType
		speed   int
		threads int
	}{
		{DriveTypeHDD, NetworkTypeEthernet, 1000, 16},
		{DriveTypeSSD, NetworkTypeWiFi, 0, 8},
		{DriveTypeNVMe, NetworkTypeEthernet, 2500, 12},
		{DriveTypeUnknown, NetworkTypeUnknown, 0, 1},
		{DriveTypeNVMe, NetworkTypeWiFi, 0, 2},
	}
	for _, tc := range cases {
		p := Profile{
			CPUThreads:       tc.threads,
			DriveType:        tc.drive,
			NetworkType:      tc.net,
			NetworkSpeedMbps: tc.speed,
		}
		calculateTuning(&p)
		if p.OptimalWorkers < 1 || p.CeilingWorkers < p.OptimalWorkers || p.Reason == "" {
			t.Errorf("calculateTuning(%+v) invalid: %+v", tc, p)
		}
	}

	// evaluateDrive with missing path falls back cleanly
	var p Profile
	evaluateDrive(filepath.Join(t.TempDir(), "does-not-exist"), &p)
	if p.DriveType != DriveTypeUnknown {
		t.Fatalf("missing drive type = %v", p.DriveType)
	}
	evaluateDrive("", &p)
}
