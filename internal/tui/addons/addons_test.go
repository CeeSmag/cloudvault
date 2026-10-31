package addons

import (
	"strings"
	"testing"

	"cloudvault/internal/tui"
)

func TestSetupStepsAndProgress(t *testing.T) {
	steps := []Step{
		{Label: "Set Master Password", Detail: "Set", State: StepDone},
		{Label: "Choose Storage Folder", Detail: "~/VaultStorage", State: StepDone},
		{Label: "Start the Server", Detail: "Stopped", State: StepTodo},
		{Label: "Start Automatically at Boot", Detail: "On", State: StepDone},
		{Label: "Local Network Access", Detail: "This machine only", State: StepOptional},
		{Label: "Remote Access (Tailscale)", Detail: "Off", State: StepOptional},
	}
	ok, total := SetupProgress(steps)
	if total != 6 || ok != 5 {
		t.Fatalf("SetupProgress = %d/%d, want 5/6", ok, total)
	}
	for i, s := range steps {
		if b := s.Badge(); b == "" {
			t.Errorf("step %d returned empty badge", i+1)
		}
	}
}

func TestNoticeModal(t *testing.T) {
	notice := &NoticeModal{
		Title: "Storage File Inspection",
		Badge: "[Ready]",
		Lines: []string{
			"File 1: report.pdf",
			"File 2: presentation.mp4",
			"File 3: backup.tar.gz",
		},
	}

	if notice.Kind() != 20 { // ModalNotice = 20
		t.Errorf("notice.Kind() = %v, want 20", notice.Kind())
	}
}

func TestDiskIOMonitor(t *testing.T) {
	// Test physical disk filtering
	cases := map[string]bool{
		"nvme0n1":   true,
		"nvme0n1p1": false,
		"sda":       true,
		"sda1":      false,
		"vda":       true,
		"vda2":      false,
		"loop0":     false,
		"zram0":     false,
		"sr0":       false,
		"dm-0":      false,
	}
	for name, want := range cases {
		if got := isPhysicalWholeDisk(name); got != want {
			t.Errorf("isPhysicalWholeDisk(%q) = %v, want %v", name, got, want)
		}
	}

	// Test section builder and rendering at normal and minimal bounds
	sec := BuildDiskIOSection(nil)
	if sec.Items() != nil {
		t.Error("telemetry section should not have interactive items")
	}

	lines := renderDiskIO(nil, 50, 10)
	if len(lines) == 0 {
		t.Fatal("renderDiskIO returned 0 lines")
	}

	// Test boundary safety down to 1x1
	tiny := renderDiskIO(nil, 1, 1)
	if len(tiny) == 0 {
		t.Fatal("renderDiskIO at 1x1 returned 0 lines")
	}
}

func TestCVSystemSection(t *testing.T) {
	badge := CVBadge(nil)
	if !strings.Contains(badge, "OFFLINE") {
		t.Errorf("CVBadge(nil) = %q, want OFFLINE", badge)
	}

	sec := BuildCVSystemSection(nil)
	if sec.Items() != nil {
		t.Error("cv_system telemetry section should not have interactive items")
	}

	if lines := renderCVSystem(nil, 50, 10); lines != nil {
		t.Errorf("renderCVSystem(nil) = %v, want nil", lines)
	}
}

func TestTSMeshSection(t *testing.T) {
	cases := map[string]bool{
		"cloudvault.example.ts.net": true,
		"100.64.0.1":                true,
		"":                          false,
		"No MagicDNS":               false,
		"[not ready]":               false,
	}
	for host, want := range cases {
		if got := isHostname(host); got != want {
			t.Errorf("isHostname(%q) = %v, want %v", host, got, want)
		}
	}

	badge := TSBadge(nil)
	if !strings.Contains(badge, "DISCONNECTED") {
		t.Errorf("TSBadge(nil) = %q, want DISCONNECTED", badge)
	}

	sec := BuildTSMeshSection(nil)
	if sec.Items() != nil {
		t.Error("ts_mesh telemetry section should not have interactive items")
	}

	if lines := renderTSMesh(nil, 50, 10); lines != nil {
		t.Errorf("renderTSMesh(nil) = %v, want nil", lines)
	}
}

func TestTSStatusSection(t *testing.T) {
	badge := TSBadge(nil)
	if !strings.Contains(badge, "DISCONNECTED") {
		t.Errorf("TSBadge(nil) = %q, want DISCONNECTED", badge)
	}

	sec := BuildTSStatusSection(nil)
	if sec.Items() != nil {
		t.Error("ts_status telemetry section should not have interactive items")
	}

	if lines := renderTSStatus(nil, 50, 10); lines != nil {
		t.Errorf("renderTSStatus(nil) = %v, want nil", lines)
	}
}

func TestTSStatusLinesOnlyContainsRequiredFields(t *testing.T) {
	// Verify tsStatusLines produces exactly 3 rows: Endpoint, Peers, SSL Cert only
	m := &tui.Model{}
	lines := tsStatusLines(m, 50)
	if len(lines) != 3 {
		t.Fatalf("expected exactly 3 rows in Tailscale status, got %d", len(lines))
	}
	joined := strings.Join(lines, "\n")
	for _, expected := range []string{"Endpoint", "Peers", "SSL Cert"} {
		if !strings.Contains(joined, expected) {
			t.Errorf("expected %q in Tailscale status, got: %s", expected, joined)
		}
	}
	for _, forbidden := range []string{"IP Addr", "Proxy", "Traffic", "Status"} {
		if strings.Contains(joined, forbidden) {
			t.Errorf("forbidden row %q found in Tailscale status: %s", forbidden, joined)
		}
	}
}

func TestTSStatusLinesPeersConnected(t *testing.T) {
	m := &tui.Model{}

	// Case 1: Active peers connected
	var snap tui.Snapshot
	snap.TS.ActivePeersCount = 2
	snap.TS.ActivePeersList = []string{"laptop", "phone"}
	snap.TS.PeersCount = 3
	snap.TS.PeersList = []string{"laptop", "phone", "workstation"}
	m.SetSnap(snap)

	lines := tsStatusLines(m, 80)
	if len(lines) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(lines))
	}
	peersRow := lines[1]
	if !strings.Contains(peersRow, "2 connected") {
		t.Errorf("expected '2 connected' in peers row, got: %s", peersRow)
	}
	if !strings.Contains(peersRow, "laptop, phone") {
		t.Errorf("expected active peer names in peers row, got: %s", peersRow)
	}
	if !strings.Contains(peersRow, "3 on tailnet") {
		t.Errorf("expected tailnet count in peers row, got: %s", peersRow)
	}

	// Case 2: 0 connected, but online on tailnet
	snap.TS.ActivePeersCount = 0
	snap.TS.ActivePeersList = nil
	snap.TS.PeersCount = 2
	snap.TS.PeersList = []string{"laptop", "phone"}
	m.SetSnap(snap)

	lines = tsStatusLines(m, 80)
	peersRow = lines[1]
	if !strings.Contains(peersRow, "0 connected") {
		t.Errorf("expected '0 connected' in peers row, got: %s", peersRow)
	}
	if !strings.Contains(peersRow, "2 online on tailnet: laptop, phone") {
		t.Errorf("expected online tailnet list, got: %s", peersRow)
	}

	// Case 3: None detected
	snap.TS.ActivePeersCount = 0
	snap.TS.PeersCount = 0
	snap.TS.PeersList = nil
	m.SetSnap(snap)

	lines = tsStatusLines(m, 80)
	peersRow = lines[1]
	if !strings.Contains(peersRow, "None detected") {
		t.Errorf("expected 'None detected' in peers row, got: %s", peersRow)
	}
}

func TestNetMonitorSection(t *testing.T) {
	badge := NetTrafficBadge(nil)
	if !strings.Contains(badge, "IDLE") {
		t.Errorf("NetTrafficBadge(nil) = %q, want IDLE", badge)
	}

	sec := BuildNetMonitorSection(nil)
	if sec.Items() != nil {
		t.Error("net_monitor telemetry section should not have interactive items")
	}

	if lines := renderNetMonitor(nil, 50, 10); lines != nil {
		t.Errorf("renderNetMonitor(nil) = %v, want nil", lines)
	}
}

func TestNetMonitorOnlyContainsTraffic(t *testing.T) {
	m := &tui.Model{}
	lines := netLines(m, 50, 5)
	if len(lines) != 5 {
		t.Fatalf("expected 5 rows for innerH=5, got %d", len(lines))
	}
	row0 := lines[0]
	if !strings.Contains(row0, "Traffic") {
		t.Fatalf("expected row 0 to contain 'Traffic', got: %q", row0)
	}
	joined := strings.Join(lines, "\n")
	for _, forbidden := range []string{"Endpoint", "Peers", "SSL Cert", "IP Addr", "Proxy", "Status"} {
		if strings.Contains(joined, forbidden) {
			t.Errorf("forbidden row %q found in Network Monitor: %s", forbidden, joined)
		}
	}
}

func TestTSMeshSparklineBounds(t *testing.T) {
	// Braille with 0 cells or 0 height returns nil
	if spark := tui.Braille([]float64{10, 20}, 100, 0, 1); len(spark) != 0 {
		t.Errorf("Braille(..., 0, 1) = %v, want empty", spark)
	}
	if spark := tui.Braille([]float64{10, 20}, 100, 10, 0); len(spark) != 0 {
		t.Errorf("Braille(..., 10, 0) = %v, want empty", spark)
	}
	// Braille with 1 cell returns 1 row
	if spark := tui.Braille([]float64{10, 20}, 100, 1, 1); len(spark) != 1 {
		t.Errorf("Braille(..., 1, 1) returned %d rows, want 1", len(spark))
	}
}

func TestUniversalThemeOptions(t *testing.T) {
	opts := ThemeOptions()
	if len(opts) != 1 {
		t.Fatalf("expected 1 universal theme option, got %d", len(opts))
	}
	if opts[0].Num() != 19 || opts[0].Label() != "Section Gap" {
		t.Errorf("expected option [19] Section Gap, got [%d] %s", opts[0].Num(), opts[0].Label())
	}
}

func TestColorThemeAddonRegistration(t *testing.T) {
	palettes := tui.ColorPalettes()
	if len(palettes) != 4 {
		t.Fatalf("expected 4 palettes, got %d", len(palettes))
	}
	expected := map[string]bool{
		"catppuccin": false,
		"dracula":    false,
		"nord":       false,
		"default":    false,
	}
	for _, p := range palettes {
		if _, ok := expected[p.ID]; !ok {
			t.Errorf("unexpected palette ID %q", p.ID)
		}
		expected[p.ID] = true
	}
	for id, found := range expected {
		if !found {
			t.Errorf("palette %q was not found in ColorPalettes()", id)
		}
	}
}

func TestColorThemeModalKind(t *testing.T) {
	modal := &ColorThemeModal{Cursor: 0}
	if modal.Kind() != tui.ModalColorTheme {
		t.Errorf("modal.Kind() = %v, want ModalColorTheme", modal.Kind())
	}
}

func TestWebappModalKind(t *testing.T) {
	modal := &WebappModal{Cursor: 0}
	if modal.Kind() != tui.ModalWebapp {
		t.Errorf("modal.Kind() = %v, want ModalWebapp", modal.Kind())
	}
}
