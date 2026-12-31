package system

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/config"
	"cloudvault/internal/media"
)

func TestSettings_FullActionMatrix(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	storageDir := filepath.Join(home, "VaultStorage")
	_ = os.MkdirAll(filepath.Join(storageDir, ".trash"), 0755)
	cfg := config.DefaultConfig()
	cfg.StorageDir = storageDir
	cfg.TrashDir = filepath.Join(storageDir, ".trash")
	cfg.ListenAddr = "127.0.0.1:1"
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}

	origOnline := serviceOnline
	origDetect := detectDevices
	t.Cleanup(func() {
		serviceOnline = origOnline
		detectDevices = origDetect
	})
	serviceOnline = func(string) bool { return false }
	detectDevices = func() []media.Device {
		return []media.Device{
			{ID: "intel-igpu", Name: "Intel iGPU", Vendor: "Intel", Kind: "iGPU", Encoder: "vaapi"},
		}
	}

	s := Settings{Vault: &VaultMeter{}}
	ctx := context.Background()

	// ReadSettings, Limits, TranscodeChoices, Evaluate
	st := s.ReadSettings(*cfg)
	if !st.TranscodeAuto || st.TranscodeName == "" {
		t.Fatalf("ReadSettings = %+v", st)
	}
	if lim, err := s.Limits(); err != nil || lim.MinMB != config.MinStorageMB {
		t.Fatalf("Limits = (%+v, %v)", lim, err)
	}
	if choices := s.TranscodeChoices(); len(choices) < 2 {
		t.Fatalf("TranscodeChoices = %+v, want intel + cpu", choices)
	}
	if prof := s.Evaluate(); prof.CPUThreads < 1 {
		t.Fatalf("Evaluate = %+v", prof)
	}

	// transcodeName fallbacks across all vendor names
	for _, mode := range []string{"auto", "cpu", "nvidia-dgpu", "amd-dgpu", "amd-igpu", "intel-dgpu", "intel-igpu", "unknown"} {
		if transcodeName(mode) == "" || transcodeLabel(mode) == "" {
			t.Fatalf("empty transcodeName/Label for %q", mode)
		}
	}

	// CheckStorageLimit & CheckReserve
	if _, err := s.CheckStorageLimit("not-a-size"); err == nil {
		t.Fatal("expected parse error")
	}
	if chk, err := s.CheckStorageLimit("0"); err != nil || !chk.Unchanged {
		t.Fatalf("CheckStorageLimit(0) = (%+v, %v)", chk, err)
	}
	if chk, err := s.CheckStorageLimit("100MB"); err != nil || !chk.OutOfRange {
		t.Fatalf("CheckStorageLimit(100MB) = (%+v, %v)", chk, err)
	}
	if _, err := s.CheckReserve("bad"); err == nil {
		t.Fatal("expected reserve parse error")
	}
	if chk, err := s.CheckReserve("1024MB"); err != nil || !chk.Unchanged {
		t.Fatalf("CheckReserve(unchanged) = (%+v, %v)", chk, err)
	}
	if chk, err := s.CheckReserve("100MB"); err != nil || !chk.OutOfRange {
		t.Fatalf("CheckReserve(100MB) = (%+v, %v)", chk, err)
	}

	// SetPassword & SetStorageFolder
	if _, err := s.SetPassword(ctx, ""); err == nil {
		t.Fatal("expected empty password error")
	}
	if msg, err := s.SetPassword(ctx, "new-pw"); err != nil || !strings.Contains(msg, "saved") {
		t.Fatalf("SetPassword = (%q, %v)", msg, err)
	}
	if _, err := s.SetStorageFolder(ctx, "   "); err == nil {
		t.Fatal("expected empty folder error")
	}
	newFolder := filepath.Join(home, "NewVault")
	if msg, err := s.SetStorageFolder(ctx, newFolder); err != nil || !strings.Contains(msg, newFolder) {
		t.Fatalf("SetStorageFolder = (%q, %v)", msg, err)
	}

	// SetStorageLimit & SetDiskReserve
	if _, err := s.SetStorageLimit(ctx, "bad"); err == nil {
		t.Fatal("expected bad limit error")
	}
	if msg, err := s.SetStorageLimit(ctx, "0"); err != nil || !strings.Contains(msg, "Max Storage") {
		t.Fatalf("SetStorageLimit(0) = (%q, %v)", msg, err)
	}
	if _, err := s.SetDiskReserve(ctx, "100MB"); err == nil {
		t.Fatal("expected out-of-range reserve error")
	}
	if msg, err := s.SetDiskReserve(ctx, "500MB"); err != nil || !strings.Contains(msg, "500 MB") {
		t.Fatalf("SetDiskReserve(500MB) = (%q, %v)", msg, err)
	}

	// SetTranscode, SetJunk, SetWebapp
	if _, err := s.SetTranscode(ctx, "bogus"); err == nil {
		t.Fatal("expected invalid transcode error")
	}
	if msg, err := s.SetTranscode(ctx, "auto"); err != nil || !strings.Contains(msg, "already") {
		t.Fatalf("SetTranscode(auto) = (%q, %v)", msg, err)
	}
	if msg, err := s.SetTranscode(ctx, "cpu"); err != nil || !strings.Contains(msg, "Manual - CPU") {
		t.Fatalf("SetTranscode(cpu) = (%q, %v)", msg, err)
	}

	if _, err := s.SetJunk(ctx, "maybe"); err == nil {
		t.Fatal("expected invalid junk value error")
	}
	if msg, err := s.SetJunk(ctx, "on"); err != nil || !strings.Contains(msg, "already ON") {
		t.Fatalf("SetJunk(on) = (%q, %v)", msg, err)
	}
	if msg, err := s.SetJunk(ctx, "off"); err != nil || !strings.Contains(msg, "OFF") {
		t.Fatalf("SetJunk(off) = (%q, %v)", msg, err)
	}
	if msg, err := s.SetJunk(ctx, "on"); err != nil || !strings.Contains(msg, "ON") {
		t.Fatalf("SetJunk(on again) = (%q, %v)", msg, err)
	}

	if _, err := s.SetWebapp(ctx, "maybe"); err == nil {
		t.Fatal("expected invalid webapp error")
	}
	if msg, err := s.SetWebapp(ctx, "on"); err != nil || !strings.Contains(msg, "already ON") {
		t.Fatalf("SetWebapp(on) = (%q, %v)", msg, err)
	}
	if msg, err := s.SetWebapp(ctx, "off"); err != nil || !strings.Contains(msg, "OFF") {
		t.Fatalf("SetWebapp(off) = (%q, %v)", msg, err)
	}
	if msg, err := s.SetWebapp(ctx, "on"); err != nil || !strings.Contains(msg, "ON") {
		t.Fatalf("SetWebapp(on again) = (%q, %v)", msg, err)
	}

	// SetWorkers & CheckWorkers
	if err := s.CheckWorkers("abc"); err == nil {
		t.Fatal("expected non-number CheckWorkers error")
	}
	if err := s.CheckWorkers("0"); err == nil {
		t.Fatal("expected <1 CheckWorkers error")
	}
	if err := s.CheckWorkers("99999"); err == nil {
		t.Fatal("expected >ceiling CheckWorkers error")
	}
	if err := s.CheckWorkers("1"); err != nil {
		t.Fatalf("CheckWorkers(1): %v", err)
	}
	if _, err := s.SetWorkers(ctx, "abc"); err == nil {
		t.Fatal("expected non-number SetWorkers error")
	}
	if _, err := s.SetWorkers(ctx, "99999"); err == nil {
		t.Fatal("expected >ceiling SetWorkers error")
	}
	if msg, err := s.SetWorkers(ctx, "auto"); err != nil || !strings.Contains(msg, "Auto") {
		t.Fatalf("SetWorkers(auto) = (%q, %v)", msg, err)
	}
	if msg, err := s.SetWorkers(ctx, "1"); err != nil || !strings.Contains(msg, "1.") {
		t.Fatalf("SetWorkers(1) = (%q, %v)", msg, err)
	}

	if onOff(true) != "ON" || onOff(false) != "OFF" {
		t.Fatal("onOff mismatch")
	}
}

func TestFirewall_ParsingRulesAllowBlockAndSummary(t *testing.T) {
	tmp := t.TempDir()
	confPath := filepath.Join(tmp, "ufw.conf")
	rulesPath := filepath.Join(tmp, "user.rules")
	_ = os.WriteFile(confPath, []byte("ENABLED=yes\n"), 0644)
	commentHex := hex.EncodeToString([]byte(FirewallRuleComment))
	_ = os.WriteFile(rulesPath, []byte(
		"### tuple ### allow tcp 8080 0.0.0.0/0 any 192.0.2.0/24 in comment="+commentHex+"\n"+
			"### tuple ### allow udp 8080 0.0.0.0/0 any 0.0.0.0/0 in\n"+
			"### tuple ### allow any 8000:8100 0.0.0.0/0 any 0.0.0.0/0 in\n"+
			"### tuple ### deny tcp 8080 0.0.0.0/0 any 0.0.0.0/0 in\n",
	), 0644)

	origConf, origRules, origBin, origRun := UFWConfPath, UFWRulesPaths, UFWBinary, runPrivilegedOutput
	t.Cleanup(func() {
		UFWConfPath, UFWRulesPaths, UFWBinary, runPrivilegedOutput = origConf, origRules, origBin, origRun
	})
	UFWConfPath = confPath
	UFWRulesPaths = []string{rulesPath, filepath.Join(tmp, "missing.rules")}
	UFWBinary = "nonexistent-ufw-binary"

	st := ReadFirewall("8080")
	if !st.Installed || !st.Enabled || len(st.Allowed) != 2 {
		t.Fatalf("ReadFirewall = %+v", st)
	}
	if !strings.Contains(FirewallSummary(st, "8080"), "anywhere") {
		t.Fatalf("FirewallSummary anywhere = %s", FirewallSummary(st, "8080"))
	}
	if !strings.Contains(FirewallSummary(FirewallState{}, "8080"), "no ufw") {
		t.Fatal("uninstalled summary mismatch")
	}
	if !strings.Contains(FirewallSummary(FirewallState{Installed: true}, "8080"), "turned off") {
		t.Fatal("disabled summary mismatch")
	}
	if !strings.Contains(FirewallSummary(FirewallState{Installed: true, Enabled: true}, "8080"), "BLOCKED") {
		t.Fatal("blocked summary mismatch")
	}

	// PortListIncludes, ListenPort, ListensOnNetwork, ParseUFWNumbered, ToForPort
	if !PortListIncludes("any", "8080") || PortListIncludes("8080", "notnum") || !PortListIncludes("80,8080:8090", "8085") || PortListIncludes("80,443", "8080") {
		t.Fatal("PortListIncludes mismatch")
	}
	if ListenPort("0.0.0.0:8080") != "8080" || ListenPort("bad") != "" {
		t.Fatal("ListenPort mismatch")
	}
	if !ListensOnNetwork("0.0.0.0:8080") || !ListensOnNetwork(":::8080") && !ListensOnNetwork("[::]:8080") || ListensOnNetwork("127.0.0.1:8080") || ListensOnNetwork("localhost:8080") || ListensOnNetwork("bad") {
		t.Fatal("ListensOnNetwork mismatch")
	}
	if !ToForPort("8080/tcp (v6)", "8080") || ToForPort("8080/udp", "8080") {
		t.Fatal("ToForPort mismatch")
	}

	// FirewallBlockPort & FirewallAllowPort with stubbed privileged runner
	var cmds [][]string
	runPrivilegedOutput = func(args ...string) (string, error) {
		cmds = append(cmds, args)
		if len(args) >= 3 && args[1] == "status" {
			return "[ 1] 8080/tcp                   ALLOW IN    192.0.2.0/24 # cloudvault\n[ 2] 22/tcp                     ALLOW IN    Anywhere\n", nil
		}
		return "", nil
	}
	removed, err := FirewallBlockPort("8080")
	if err != nil || len(removed) != 1 {
		t.Fatalf("FirewallBlockPort = (%v, %v)", removed, err)
	}
	// Error propagation from status & delete
	runPrivilegedOutput = func(args ...string) (string, error) {
		return "", errors.New("sudo denied")
	}
	if _, err := FirewallBlockPort("8080"); err == nil {
		t.Fatal("expected FirewallBlockPort error")
	}
}
