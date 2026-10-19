package main

import (
	"os"
	"regexp"
	"testing"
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
