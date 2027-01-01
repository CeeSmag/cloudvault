package system

import (
	"os/user"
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
	if !strings.Contains(unit, `ExecStart=/usr/bin/env "/home/alice/my dir/cloudvault%%i" --server`) {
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
	if _, err := FirewallBlockPort("0", runQuiet); err == nil {
		t.Fatal("FirewallBlockPort accepted port 0")
	}
	changes := ufwRules(t, "allow tcp 8080 0.0.0.0/0 any 0.0.0.0/0 in", "allow tcp 8080 0.0.0.0/0 any 192.0.2.0/24 in comment="+ownComment)
	removed, err := FirewallBlockPort("8080", runQuiet)
	if err == nil || !strings.Contains(err.Error(), "still allowed") {
		t.Fatalf("the first rule still opens the port, but: %v", err)
	}
	if len(removed) != 1 || len(*changes) != 1 || !strings.Contains((*changes)[0], "delete allow from 192.0.2.0/24 ") {
		t.Fatalf("expected only the rule with cloudvault's comment deleted, got removed=%v changes=%v", removed, *changes)
	}
}

// Accounts that a company or systemd-homed keeps are not in /etc/passwd and /etc/group, and there
// a program that is built without cgo does not find them.
func TestAnAccountThatIsNotInTheFiles(t *testing.T) {
	anna := &user.User{Uid: "4100000", Gid: "4100001", Username: "anna", HomeDir: "/home/anna"}
	if got := buildServiceUnitParams(anna, "/x").Group; got != "4100001" {
		t.Errorf("the service is to run in the group %q, which nobody has ever seen", got)
	}
	t.Setenv("SUDO_USER", "nobody-knows-anna")
	if me, err := resolveTargetUser(); err == nil {
		t.Errorf("CloudVault is set up for %s in place of an account that is not found", me.Username)
	}
}
