package install

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIsSamePathAndExecutable(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bin := filepath.Join(dir, "cloudvault")
	if err := os.WriteFile(bin, []byte("binary-v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(bin, link); err != nil {
		t.Fatal(err)
	}
	copyBin := filepath.Join(dir, "copy")
	if err := os.WriteFile(copyBin, []byte("binary-v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "other")
	if err := os.WriteFile(other, []byte("binary-v2"), 0o755); err != nil {
		t.Fatal(err)
	}

	if !IsSamePath(bin, bin) || !IsSamePath(bin, link) || IsSamePath(bin, other) {
		t.Fatal("IsSamePath mismatch")
	}
	if !IsSameExecutable(bin, link) || !IsSameExecutable(bin, copyBin) || IsSameExecutable(bin, other) {
		t.Fatal("IsSameExecutable mismatch")
	}
	if !AlreadyInstalled(bin, link, filepath.Join(dir, "missing")) {
		t.Fatal("AlreadyInstalled should detect matching user bin")
	}
}

func TestToUserLocalAndPromptFlows(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	exe := filepath.Join(dir, "src", "cloudvault")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("payload"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Copy mode
	var out bytes.Buffer
	copyTarget := filepath.Join(dir, "user-copy", "cloudvault")
	if !ToUserLocal(exe, copyTarget, false, &out) {
		t.Fatalf("ToUserLocal copy failed: %s", out.String())
	}
	if !IsSameExecutable(exe, copyTarget) {
		t.Fatal("copied executable does not match source")
	}

	// Symlink mode (git workspace)
	linkTarget := filepath.Join(dir, "user-link", "cloudvault")
	if !ToUserLocal(exe, linkTarget, true, &out) {
		t.Fatalf("ToUserLocal symlink failed: %s", out.String())
	}
	if !IsSamePath(exe, linkTarget) {
		t.Fatal("symlink target does not resolve to source")
	}

	// Prompt: option 3 (skip) and option 4 (quit)
	var skipOut bytes.Buffer
	Prompt(exe, copyTarget, filepath.Join(dir, "sys"), Options{
		In:    strings.NewReader("3\n"),
		Out:   &skipOut,
		Sleep: func(time.Duration) {},
	})
	if !strings.Contains(skipOut.String(), "Continuing without installing") {
		t.Fatalf("unexpected skip output: %s", skipOut.String())
	}

	exited := -1
	var quitOut bytes.Buffer
	Prompt(exe, copyTarget, filepath.Join(dir, "sys"), Options{
		In:    strings.NewReader("q\n"),
		Out:   &quitOut,
		Sleep: func(time.Duration) {},
		Exit:  func(code int) { exited = code },
	})
	if exited != 0 {
		t.Fatalf("exit code = %d, want 0", exited)
	}
}
