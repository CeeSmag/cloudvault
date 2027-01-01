package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/config"
	"cloudvault/internal/release"
	"cloudvault/internal/system"
)

// A new version that did not come to serve the last time starts the one of before in its own
// place: the same process, whoever has started it, by hand or in a container, too.
func TestTheVersionOfBeforeStartsItself(t *testing.T) {
	home := os.Getenv("UNDO")
	again := home != ""
	if !again {
		home = t.TempDir()
	}
	t.Setenv("HOME", home) // TestMain gives each program another one
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	if again {
		os.Args = []string{os.Args[0], "--addr", "127.0.0.1:1"} // of "cloudvault serve --addr 127.0.0.1:1"
		os.Exit(run(cliOptions{forceServer: true}, os.Stderr))
	}
	installed := system.InstalledBinaryPath()
	program, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.MkdirAll(filepath.Dir(installed), 0o755), os.WriteFile(installed, program, 0o755),
		os.WriteFile(installed+".tried", []byte("#!/bin/sh\necho \"$$ is the one before: $*\"\n"), 0o755)); err != nil {
		t.Fatal(err)
	}
	server := exec.CommandContext(t.Context(), installed, "-test.run=^"+t.Name()+"$")
	server.Env = append(os.Environ(), "UNDO="+home, "TMPDIR="+home)
	out, err := server.CombinedOutput()
	if err != nil || !strings.HasSuffix(string(out), fmt.Sprintf("is back, and starts now.\n%d is the one before: --server --addr 127.0.0.1:1\n", server.Process.Pid)) {
		t.Errorf("%v\n%s", err, out)
	}
	if found := release.ReadFound(); found.Failed != config.Version {
		t.Errorf("it is noted that %q has failed", found.Failed)
	}
}
