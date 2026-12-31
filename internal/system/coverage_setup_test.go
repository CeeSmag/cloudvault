package system

import (
	"errors"
	"os"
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
		LAN:       []string{"http://192.0.2.10:8080"},
		Unit:      ServiceStatus{Active: true, Enabled: true},
	}
	rem := RemoteStatus{Connected: true, ServeActive: true}

	s := ReadSetup(cfg, svc, rem, false)
	if !s.Password.IsDone() || s.Password.IsTodo() || s.Password.IsWrong() || s.Password.IsOptional() {
		t.Fatalf("Password step predicates = %+v", s.Password)
	}

	// Todo & Optional & Wrong branches
	s2 := ReadSetup(
		config.Config{StorageDir: ""},
		ServiceState{StorageProblem: "not set", OnNetwork: false, Unit: ServiceStatus{Active: true}},
		RemoteStatus{}, false,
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
		RemoteStatus{Err: "service down"}, false,
	)
	if !s3.Password.IsDone() || !s3.Storage.IsWrong() || !s3.Server.IsTodo() || !s3.Network.IsWrong() || !s3.Remote.IsTodo() {
		t.Fatalf("s3 = %+v", s3)
	}

	// Remote login pending, not connected, HTTPS inactive
	rPending := ReadSetup(config.Config{TailscaleEnabled: true}, ServiceState{Online: true}, RemoteStatus{LoginPending: true}, false)
	if !rPending.Remote.IsTodo() || !strings.Contains(rPending.Remote.Detail, "Log in") {
		t.Fatalf("rPending = %+v", rPending.Remote)
	}
	rNeedLogin := ReadSetup(config.Config{TailscaleEnabled: true}, ServiceState{Online: true}, RemoteStatus{}, false)
	if !rNeedLogin.Remote.IsTodo() || !strings.Contains(rNeedLogin.Remote.Detail, "Log in") {
		t.Fatalf("rNeedLogin = %+v", rNeedLogin.Remote)
	}
	rNoHTTPS := ReadSetup(config.Config{TailscaleEnabled: true, TailscaleHTTPS: true}, ServiceState{Online: true}, RemoteStatus{Connected: true, ServeActive: false}, false)
	if !rNoHTTPS.Remote.IsWrong() {
		t.Fatalf("rNoHTTPS = %+v", rNoHTTPS.Remote)
	}

	// ShortPath & capitalize
	if ShortPath("", 10) != "not set" {
		t.Fatal("empty ShortPath")
	}
	for path, want := range map[string]string{ // the disk tells one folder CloudVault from another
		filepath.Join(home, "VaultStorage"): "VaultStorage",
		"/run/media/user/Photos/CloudVault": "Photos/CloudVault",
	} {
		if got := ShortPath(path, 10); got != want {
			t.Fatalf("ShortPath(%s) = %q", path, got)
		}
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
		{DriveTypeHDD, NetworkTypeEthernet, 1000, 2}, // more than its threads are never used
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
		if p.OptimalWorkers < 1 || p.CeilingWorkers < p.OptimalWorkers || p.CeilingWorkers > tc.threads || p.Reason == "" {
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

// How the steps stand on a new computer, and later: ToneWarn is for what was done once.
func TestStepsOfANewAndAnOldInstallation(t *testing.T) {
	cfg := config.Config{MasterPassword: "x", TailscaleEnabled: true}
	was := cfg
	was.TailscaleLoginMethod = "interactive"
	lan := []string{"http://192.0.2.10:8080"}
	shut := ServiceState{OnNetwork: true, Port: "8080", LAN: lan, Installed: true, Firewall: FirewallState{Installed: true, Enabled: true},
		Tools: Tools{Missing: []string{"ffmpeg"}, Manager: "dnf"}}
	read := func(cfg config.Config, svc ServiceState, fresh bool) Setup {
		return ReadSetup(cfg, svc, RemoteStatus{}, fresh)
	}
	change := func(f func(*ServiceState)) ServiceState { svc := shut; f(&svc); return svc }
	for name, tc := range map[string]struct {
		got    Step
		state  StepState
		detail string
	}{
		"the firewall, at first":     {read(cfg, shut, true).Network, StepTodo, "Not opened yet"},
		"the firewall, later":        {read(cfg, shut, false).Network, StepWrong, "Firewall closed"},
		"nftables on a new computer": {read(cfg, change(func(s *ServiceState) { s.Firewall = FirewallState{Other: "nftables"} }), true).Network, StepUnknown, "Not checked"},
		"a rented server":            {read(cfg, change(func(s *ServiceState) { s.LAN = nil }), true).Network, StepOptional, "No home network"},
		"the tools, at first":        {read(cfg, shut, true).Tools, StepTodo, "Missing"},
		"the tools, later":           {read(cfg, shut, false).Tools, StepOptional, "Missing"},
		"tools nobody can install":   {read(cfg, change(func(s *ServiceState) { s.Tools.Manager = "" }), true).Tools, StepOptional, "By hand"},
		"never installed":            {read(cfg, change(func(s *ServiceState) { s.Installed = false }), true).Server, StepTodo, "Not installed"},
		"stopped":                    {read(cfg, shut, false).Server, StepWrong, "Off"},
		"no folder yet":              {read(cfg, change(func(s *ServiceState) { s.Installed, s.StorageProblem = false, "folder missing" }), true).Storage, StepTodo, "Not chosen"},
		"the folder has gone":        {read(cfg, change(func(s *ServiceState) { s.StorageProblem = "folder missing" }), false).Storage, StepTodo, "Folder missing"},
		"settings that wait":         {read(cfg, change(func(s *ServiceState) { s.Online, s.Unit.Active, s.Pending.Password = true, true, true }), false).Server, StepWrong, "Restart"},
		"never logged in":            {read(cfg, shut, true).Remote, StepTodo, "Log in"},
		"logged out":                 {read(was, shut, false).Remote, StepWrong, "Log in again"},
		"it sleeps":                  {read(cfg, shut, true).Awake, StepOptional, "Sleeps"},
		"it never sleeps":            {read(cfg, change(func(s *ServiceState) { s.Awake = true }), false).Awake, StepDone, "Never sleeps"},
	} {
		if tc.got != (Step{tc.state, tc.detail}) {
			t.Errorf("%s: %+v, want %v %q", name, tc.got, tc.state, tc.detail)
		}
	}
}

func TestNotSetUp(t *testing.T) {
	cfg := savedConfig(t)
	prevID := geteuid
	t.Cleanup(func() { geteuid = prevID })
	for user, root := range map[string]bool{"": true, "user": false} { // who has used sudo installs it for themselves
		t.Setenv("SUDO_USER", user)
		if geteuid = func() int { return 0 }; ReadServiceState(t.Context(), cfg).AsRoot != root {
			t.Errorf("SUDO_USER=%q: as root, or not: want %v", user, root)
		}
	}
	geteuid = prevID
	if ReadServiceState(t.Context(), cfg).AsRoot {
		t.Error("this is not root")
	}
	t.Setenv("SUDO_USER", "")
	noUnit(t)
	_ = os.Remove(UserServiceUnitPath()) // of another test
	if !NotSetUp(cfg) {
		t.Error("a password alone is no installation")
	}
	prev := serverPIDs
	t.Cleanup(func() { serverPIDs = prev })
	serverPIDs = func() []int { return []int{4242} }
	if NotSetUp(cfg) {
		t.Error("a server was started by hand")
	}
	serverPIDs = prev
	if err := errors.Join(os.MkdirAll(filepath.Dir(serviceUnitPath), 0o755), os.WriteFile(serviceUnitPath, []byte("[Service]\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	if NotSetUp(cfg) || !ReadServiceState(t.Context(), cfg).Installed {
		t.Error("there is a service")
	}
	if err := os.Remove(serviceUnitPath); err != nil {
		t.Fatal(err)
	}
	prevUnit := packagedUnitPath
	t.Cleanup(func() { packagedUnitPath = prevUnit })
	if packagedUnitPath = filepath.Join(t.TempDir(), "cloudvault.service"); !NotSetUp(cfg) {
		t.Error("no service is left")
	}
	if err := os.WriteFile(packagedUnitPath, nil, 0o600); err != nil || NotSetUp(cfg) {
		t.Errorf("there is the service of the package: %v", err)
	}
	packagedUnitPath = prevUnit
	userUnit(t)
	if NotSetUp(cfg) || !ReadServiceState(t.Context(), cfg).Installed {
		t.Error("there is a service of the user's own account")
	}
	cfg.MasterPassword = ""
	if !NotSetUp(cfg) {
		t.Error("without a password nothing can start")
	}
}
