package system_test

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cloudvault/internal/system"
)

func writeUFW(t *testing.T, dir string, enabled bool, tuples ...string) {
	t.Helper()
	confPath := filepath.Join(dir, "ufw.conf")
	rulesPath := filepath.Join(dir, "user.rules")

	system.UFWConfPath = confPath
	system.UFWRulesPaths = []string{rulesPath}

	conf := "ENABLED=no\n"
	if enabled {
		conf = "ENABLED=yes\n"
	}
	if err := os.WriteFile(confPath, []byte(conf), 0644); err != nil {
		t.Fatal(err)
	}
	rules := "*filter\n:ufw-user-input - [0:0]\n### RULES ###\n\n"
	for _, tp := range tuples {
		rules += "### tuple ### " + tp + "\n-A ufw-user-input -p tcp -j ACCEPT\n\n"
	}
	rules += "### END RULES ###\nCOMMIT\n"
	if err := os.WriteFile(rulesPath, []byte(rules), 0644); err != nil {
		t.Fatal(err)
	}
}

func hexComment(s string) string {
	return "comment=" + hex.EncodeToString([]byte(s))
}

func TestReadFirewall(t *testing.T) {
	tmp := t.TempDir()
	writeUFW(t, tmp, true,
		"allow tcp 8080 0.0.0.0/0 any 0.0.0.0/0 in",
		"allow tcp 8080 0.0.0.0/0 any 192.168.1.0/24 in "+hexComment("cloudvault"),
		"deny tcp 8080 0.0.0.0/0 any 203.0.113.0/24 in",
		"allow udp 8080 0.0.0.0/0 any 0.0.0.0/0 in",
	)

	st := system.ReadFirewall("8080")
	if !st.Installed || !st.Enabled || st.ReadErr != nil {
		t.Fatalf("state: %+v", st)
	}
	if len(st.Allowed) != 2 {
		t.Fatalf("expected 2 TCP allow rules for 8080, got %d", len(st.Allowed))
	}
	if st.Allowed[1].Source != "192.168.1.0/24" || st.Allowed[1].Comment != "cloudvault" {
		t.Fatalf("rule 1: %+v", st.Allowed[1])
	}
}

func TestPortListIncludes(t *testing.T) {
	cases := map[string]bool{
		"8080":        true,
		"80,8080,443": true,
		"8000:8100":   true,
		"any":         true,
		"80":          false,
		"9000:9100":   false,
		"x":           false,
	}
	for spec, want := range cases {
		if got := system.PortListIncludes(spec, "8080"); got != want {
			t.Errorf("%q: %v, want %v", spec, got, want)
		}
	}
}

func writeExe(t *testing.T, path, content string, mtime time.Time) {
	t.Helper()
	_ = os.MkdirAll(filepath.Dir(path), 0755)
	if err := os.WriteFile(path, []byte(content), 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(path, mtime, mtime)
}

func TestSyncInstalledBinary(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	src := filepath.Join(tmp, "project", "cloudvault")
	now := time.Now()

	writeExe(t, src, "v1", now.Add(-time.Hour))
	changed, err := system.SyncInstalledBinary(src)
	if err != nil || !changed {
		t.Fatalf("missing copy must be installed: %v %v", changed, err)
	}

	changed, _ = system.SyncInstalledBinary(src)
	if changed {
		t.Fatal("an identical copy must not be rewritten")
	}

	writeExe(t, src, "v2", now)
	changed, _ = system.SyncInstalledBinary(src)
	if !changed {
		t.Fatal("a newer build must replace the copy")
	}

	writeExe(t, src, "old", now.Add(-48*time.Hour))
	changed, _ = system.SyncInstalledBinary(src)
	if changed {
		t.Fatal("an older build must not replace a newer copy")
	}

	dst := system.InstalledBinaryPath()
	data, _ := os.ReadFile(dst)
	if string(data) != "v2" {
		t.Fatalf("installed copy = %q", data)
	}
}

func TestUnitExecStart(t *testing.T) {
	for _, start := range []string{"/opt/cv/cloudvault", "/usr/bin/env /opt/cv/cloudvault", `-/usr/bin/env "/opt/cv/cloudvault"`} {
		unit := "[Service]\nUser=x\nExecStart=" + start + " --server\nRestart=on-failure\n"
		if got := system.UnitExecStart(unit); got != "/opt/cv/cloudvault" {
			t.Fatalf("%s: got %q, want /opt/cv/cloudvault", start, got)
		}
	}
	if system.UnitExecStart("[Unit]\n") != "" {
		t.Fatal("no ExecStart must give empty")
	}
}

func TestUnitBelongsToHome(t *testing.T) {
	unit := "[Service]\nEnvironment=HOME=/home/testuser\nExecStart=/home/testuser/cloudvault\n"
	if !system.UnitBelongsToHome(unit, "/home/testuser") {
		t.Fatalf("Expected unit to belong to /home/testuser")
	}
	if system.UnitBelongsToHome(unit, "/home/otheruser") {
		t.Fatalf("Expected unit NOT to belong to /home/otheruser")
	}
}
