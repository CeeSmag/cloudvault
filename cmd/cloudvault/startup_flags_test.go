package main

import (
	"os"
	"regexp"
	"testing"

	"cloudvault/internal/config"
)

// The integration tests of the VaultDrive client start this binary as
//
//	--server --no-install --password test-password --addr 0.0.0.0:8792
//	--disk-reserve 0 --dir /data/VaultStorage
//
// so these flags must stay. Removing or renaming one needs a heads-up to that
// project first (see HANDOFF.md).
func TestStartupFlagsTheClientTestsUse(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"server", "no-install", "password", "addr", "disk-reserve", "dir"} {
		re := regexp.MustCompile(`flag\.\w+Var\(&\w+, "` + regexp.QuoteMeta(name) + `",`)
		if !re.Match(src) {
			t.Errorf("main.go no longer defines the --%s flag", name)
		}
	}
}

func TestPasswordFlagKeepsTheSavedHashWhenItMatches(t *testing.T) {
	saved, err := config.HashPassword("test-password")
	if err != nil {
		t.Fatal(err)
	}
	if got := storedPasswordForFlag("test-password", saved); got != saved {
		t.Fatalf("a matching --password replaced the saved hash: %q", got)
	}
	if got := storedPasswordForFlag("", saved); got != saved {
		t.Fatalf("no --password changed the saved value: %q", got)
	}
	other := storedPasswordForFlag("other-password", saved)
	if other == saved || !config.IsPasswordHash(other) || !config.VerifyPassword("other-password", other) {
		t.Fatalf("a different --password was not hashed and used: %q", other)
	}
	if got := storedPasswordForFlag("test-password", ""); !config.VerifyPassword("test-password", got) {
		t.Fatalf("--password without a saved one was not used: %q", got)
	}
}
