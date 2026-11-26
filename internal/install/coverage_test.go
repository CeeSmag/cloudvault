package install

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInstall_PromptCheckAndHelpers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	// CheckAndPrompt early returns: Skip, non-interactive
	CheckAndPrompt(Options{Skip: true})
	CheckAndPrompt(Options{Interactive: func() bool { return false }})

	tmp := t.TempDir()
	srcBin := filepath.Join(tmp, "cloudvault")
	if err := os.WriteFile(srcBin, []byte("binary-content"), 0755); err != nil {
		t.Fatal(err)
	}

	// IsSamePath with symlink + IsSameExecutable with symlink & copy
	linkPath := filepath.Join(tmp, "link")
	if err := os.Symlink(srcBin, linkPath); err != nil {
		t.Fatal(err)
	}
	if !IsSamePath(srcBin, linkPath) || !IsSameExecutable(srcBin, linkPath) {
		t.Fatal("symlink should match IsSamePath and IsSameExecutable")
	}
	if !AlreadyInstalled(srcBin, linkPath, filepath.Join(tmp, "none")) {
		t.Fatal("AlreadyInstalled should detect symlinked userBinTarget")
	}

	// fitWidth strips ANSI codes and pads or keeps long lines
	if got := fitWidth("\033[1mhi\033[0m", 5); !strings.HasSuffix(got, "   ") {
		t.Fatalf("fitWidth padded = %q", got)
	}
	if got := fitWidth("abcdef", 3); got != "abcdef" {
		t.Fatalf("fitWidth long = %q", got)
	}

	// Prompt choice 1 (default empty input) installs to userBinTarget (both non-git copy and git symlink)
	userTarget := filepath.Join(home, ".local", "bin", "cloudvault")
	var out bytes.Buffer
	Prompt(srcBin, userTarget, filepath.Join(tmp, "sysbin"), Options{
		In:    strings.NewReader("\n"),
		Out:   &out,
		Sleep: func(time.Duration) {},
		Exit:  func(int) {},
	})
	if !strings.Contains(out.String(), "successfully installed") {
		t.Fatalf("Prompt(1) output = %s", out.String())
	}

	// Git workspace mode creates a symlink
	gitDir := filepath.Join(tmp, "repo")
	_ = os.MkdirAll(filepath.Join(gitDir, ".git"), 0755)
	gitBin := filepath.Join(gitDir, "cloudvault")
	_ = os.WriteFile(gitBin, []byte("git-bin"), 0755)
	gitTarget := filepath.Join(tmp, "git-user-bin", "cloudvault")
	out.Reset()
	Prompt(gitBin, gitTarget, filepath.Join(tmp, "sysbin"), Options{
		In:    strings.NewReader("1\n"),
		Out:   &out,
		Sleep: func(time.Duration) {},
		Exit:  func(int) {},
	})
	if fi, err := os.Lstat(gitTarget); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected symlink in git workspace, got (%v, %v)", fi, err)
	}

	// Prompt choice 3 (skip)
	out.Reset()
	Prompt(srcBin, userTarget, filepath.Join(tmp, "sysbin"), Options{
		In:    strings.NewReader("3\n"),
		Out:   &out,
		Sleep: func(time.Duration) {},
		Exit:  func(int) {},
	})
	if !strings.Contains(out.String(), "Continuing without installing") {
		t.Fatalf("Prompt(3) output = %s", out.String())
	}

	// Prompt choice 4 / quit invokes Exit(0)
	exited := -1
	out.Reset()
	Prompt(srcBin, userTarget, filepath.Join(tmp, "sysbin"), Options{
		In:    strings.NewReader("q\n"),
		Out:   &out,
		Sleep: func(time.Duration) {},
		Exit:  func(code int) { exited = code },
	})
	if exited != 0 {
		t.Fatalf("Prompt(q) exit code = %d, want 0", exited)
	}

	// ToUserLocal error path when parent dir is a regular file
	blocker := filepath.Join(tmp, "blocker")
	_ = os.WriteFile(blocker, []byte("x"), 0644)
	out.Reset()
	if ToUserLocal(srcBin, filepath.Join(blocker, "cloudvault"), false, &out) {
		t.Fatal("expected ToUserLocal failure on blocked dir")
	}
	if ToUserLocal(filepath.Join(tmp, "missing-src"), filepath.Join(tmp, "dst", "cloudvault"), false, &out) {
		t.Fatal("expected ToUserLocal copy failure for missing source")
	}
}
