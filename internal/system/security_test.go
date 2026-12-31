package system

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSecurity_ServiceUnitSanitizesDirectives(t *testing.T) {
	unit := ServiceUnit(ServiceUnitParams{
		User:          "alice\nExecStartPre=/bin/evil",
		Group:         "alice",
		WorkDir:       "/home/alice",
		Home:          "/home/alice",
		XDGConfigHome: "/home/alice/.config\nUser=root",
		Executable:    "/home/alice/my dir/cloudvault%i",
	})
	if strings.Contains(unit, "\nExecStartPre=/bin/evil") {
		t.Fatalf("newline directive injection succeeded:\n%s", unit)
	}
	if strings.Contains(unit, "\nUser=root") {
		t.Fatalf("XDG newline directive injection succeeded:\n%s", unit)
	}
	if !strings.Contains(unit, `ExecStart="/home/alice/my dir/cloudvault%%i" --server`) {
		t.Fatalf("expected quoted/escaped ExecStart:\n%s", unit)
	}
}

func TestSecurity_SafeToDeleteStorageBlocksSystemAndSensitiveDirs(t *testing.T) {
	home := t.TempDir()
	blocked := []string{
		"", "/", ".", "..", "/etc", "/usr", "/var", "/home", "/root", "/tmp",
		home,
		filepath.Join(home, ".config"),
		filepath.Join(home, ".local"),
		filepath.Join(home, ".ssh"),
		filepath.Join(home, "Documents"),
	}
	for _, p := range blocked {
		if _, ok := safeToDeleteStorage(p, home); ok {
			t.Errorf("safeToDeleteStorage(%q) = true, want false", p)
		}
	}
	allowed := filepath.Join(home, "VaultStorage")
	if _, ok := safeToDeleteStorage(allowed, home); !ok {
		t.Errorf("safeToDeleteStorage(%q) = false, want true", allowed)
	}
}

func TestSecurity_OpenBrowserRejectsNonHTTPSchemes(t *testing.T) {
	if err := OpenBrowser("file:///etc/passwd"); err == nil {
		t.Fatal("OpenBrowser accepted file:// URL")
	}
	if err := OpenBrowser("--help"); err == nil {
		t.Fatal("OpenBrowser accepted flag-like argument")
	}
}

func TestSecurity_FirewallValidatesPortAndCommentScope(t *testing.T) {
	if _, err := FirewallAllowPort("8080;rm -rf /"); err == nil {
		t.Fatal("FirewallAllowPort accepted non-numeric port")
	}
	if _, err := FirewallBlockPort("0"); err == nil {
		t.Fatal("FirewallBlockPort accepted port 0")
	}
	orig := runPrivilegedOutput
	defer func() { runPrivilegedOutput = orig }()
	var deleted []string
	runPrivilegedOutput = func(args ...string) (string, error) {
		if len(args) >= 3 && args[1] == "status" {
			return "[ 1] 8080/tcp                   ALLOW IN    Anywhere\n[ 2] 8080/tcp                   ALLOW IN    192.0.2.0/24 # cloudvault\n", nil
		}
		deleted = append(deleted, strings.Join(args, " "))
		return "", nil
	}
	removed, err := FirewallBlockPort("8080")
	if err == nil || !strings.Contains(err.Error(), "still open") {
		t.Fatalf("rule #1 still opens the port, but: %v", err)
	}
	if len(removed) != 1 || len(deleted) != 1 || !strings.Contains(deleted[0], "delete 2") {
		t.Fatalf("expected only cloudvault-commented rule #2 deleted, got removed=%v deleted=%v", removed, deleted)
	}
}
