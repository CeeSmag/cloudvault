package system

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/config"
)

func TestInstallAndRemoveUserAssets(t *testing.T) {
	home := t.TempDir()
	dataHome := filepath.Join(home, "xdg-data")
	cfgHome := filepath.Join(home, "xdg-cfg")
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", dataHome)
	t.Setenv("XDG_CONFIG_HOME", cfgHome)

	if err := InstallUserAssets("/home/test/.local/bin/cloudvault"); err != nil {
		t.Fatalf("InstallUserAssets: %v", err)
	}

	wantFiles := []string{
		filepath.Join(dataHome, "man", "man1", "cloudvault.1"),
		filepath.Join(dataHome, "applications", "cloudvault.desktop"),
		filepath.Join(dataHome, "icons", "hicolor", "scalable", "apps", "cloudvault.svg"),
		filepath.Join(dataHome, "bash-completion", "completions", "cloudvault"),
		filepath.Join(dataHome, "zsh", "site-functions", "_cloudvault"),
		filepath.Join(cfgHome, "fish", "completions", "cloudvault.fish"),
	}
	for _, p := range wantFiles {
		fi, err := os.Stat(p)
		if err != nil {
			t.Errorf("expected installed asset %s: %v", p, err)
			continue
		}
		if fi.Size() == 0 {
			t.Errorf("installed asset %s is empty", p)
		}
	}

	RemoveUserAssets()
	for _, p := range wantFiles {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("expected %s to be removed, err=%v", p, err)
		}
	}
}

func TestInstallAndRemoveSystemAssetsViaRunner(t *testing.T) {
	var calls [][]string
	run := func(args ...string) error {
		calls = append(calls, append([]string(nil), args...))
		return nil
	}

	if err := InstallSystemAssets("/usr/local/bin/cloudvault", run); err != nil {
		t.Fatalf("InstallSystemAssets: %v", err)
	}
	if len(calls) != 6 {
		t.Fatalf("expected 6 install calls (man, desktop, icon, 3 completions), got %d", len(calls))
	}
	var dsts []string
	for _, c := range calls {
		if len(c) < 4 || c[0] != "install" || c[1] != "-Dm644" {
			t.Fatalf("unexpected install command: %v", c)
		}
		dsts = append(dsts, c[3])
	}
	joined := strings.Join(dsts, "\n")
	for _, want := range []string{
		filepath.Join(config.ManDir(true), "cloudvault.1"),
		filepath.Join(config.DesktopDir(true), "cloudvault.desktop"),
		filepath.Join(config.IconDir(true), "cloudvault.svg"),
		config.CompletionPath("bash", true),
		config.CompletionPath("zsh", true),
		config.CompletionPath("fish", true),
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing system asset destination %q in %v", want, dsts)
		}
	}

	calls = nil
	RemoveSystemAssets(run)
	if len(calls) != 1 || calls[0][0] != "rm" || calls[0][1] != "-f" {
		t.Fatalf("unexpected RemoveSystemAssets calls: %v", calls)
	}
}
