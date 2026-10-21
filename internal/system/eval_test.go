package system

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestEvaluateSystem(t *testing.T) {
	tempDir := t.TempDir()
	profile := EvaluateSystem(tempDir)

	if profile.CPUThreads != runtime.NumCPU() {
		t.Errorf("expected CPUThreads = %d, got %d", runtime.NumCPU(), profile.CPUThreads)
	}

	if profile.OptimalWorkers < 1 {
		t.Errorf("expected OptimalWorkers >= 1, got %d", profile.OptimalWorkers)
	}

	if profile.CeilingWorkers < profile.OptimalWorkers {
		t.Errorf("expected CeilingWorkers >= OptimalWorkers, got %d < %d", profile.CeilingWorkers, profile.OptimalWorkers)
	}

	if profile.Reason == "" {
		t.Errorf("expected non-empty Reason")
	}
}

func TestCalculateTuningHeuristics(t *testing.T) {
	tests := []struct {
		name     string
		profile  SystemProfile
		wantOpt  int
		wantCeil int
	}{
		{
			name: "HDD with 16 threads Ethernet",
			profile: SystemProfile{
				CPUThreads:  16,
				DriveType:   DriveTypeHDD,
				NetworkType: NetworkTypeEthernet,
			},
			wantOpt:  2,
			wantCeil: 3,
		},
		{
			name: "NVMe SSD with 8 threads Wi-Fi",
			profile: SystemProfile{
				CPUThreads:  8,
				DriveType:   DriveTypeNVMe,
				NetworkType: NetworkTypeWiFi,
			},
			wantOpt:  4, // Capped to 4 on Wi-Fi
			wantCeil: 8,
		},
		{
			name: "NVMe SSD with 8 threads Gigabit",
			profile: SystemProfile{
				CPUThreads:       8,
				DriveType:        DriveTypeNVMe,
				NetworkType:      NetworkTypeEthernet,
				NetworkSpeedMbps: 1000,
			},
			wantOpt:  8,
			wantCeil: 8,
		},
		{
			name: "SATA SSD with 4 threads Ethernet",
			profile: SystemProfile{
				CPUThreads:  4,
				DriveType:   DriveTypeSSD,
				NetworkType: NetworkTypeEthernet,
			},
			wantOpt:  4,
			wantCeil: 4,
		},
		{
			name: "SATA SSD with 12 threads Ethernet",
			profile: SystemProfile{
				CPUThreads:  12,
				DriveType:   DriveTypeSSD,
				NetworkType: NetworkTypeEthernet,
			},
			wantOpt:  6,
			wantCeil: 8,
		},
		{
			name: "Single core CPU fallback",
			profile: SystemProfile{
				CPUThreads:  1,
				DriveType:   DriveTypeNVMe,
				NetworkType: NetworkTypeEthernet,
			},
			wantOpt:  1,
			wantCeil: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := tt.profile
			calculateTuning(&p)
			if p.OptimalWorkers != tt.wantOpt {
				t.Errorf("OptimalWorkers = %d, want %d", p.OptimalWorkers, tt.wantOpt)
			}
			if p.CeilingWorkers != tt.wantCeil {
				t.Errorf("CeilingWorkers = %d, want %d", p.CeilingWorkers, tt.wantCeil)
			}
		})
	}
}

func TestEvaluateDriveNonExistentFallback(t *testing.T) {
	var p SystemProfile
	evaluateDrive(filepath.Join(t.TempDir(), "nonexistent-dir-12345"), &p)
	if p.DriveType != DriveTypeUnknown {
		t.Errorf("expected DriveTypeUnknown for non-existent path, got %v", p.DriveType)
	}
}
