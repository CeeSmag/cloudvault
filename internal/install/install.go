// Package install handles interactive PATH installation of the CloudVault
// binary (~/.local/bin or /usr/local/bin) and deduplicates executable checks.
package install

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/system"
)

const (
	ansiReset       = "\033[0m"
	ansiBold        = "\033[1m"
	ansiDim         = "\033[2m"
	ansiBrightCyan  = "\033[1;36m"
	ansiBrightGreen = "\033[1;32m"
	colNeonGreen    = "\033[38;2;48;209;88m"
	colCyan         = "\033[38;2;100;210;255m"
	colWhite        = "\033[38;2;255;255;255m"
	colBorder       = "\033[38;2;72;72;74m"
)

// Options controls CheckAndPrompt behavior.
type Options struct {
	Force       bool
	Skip        bool
	In          io.Reader
	Out         io.Writer
	Interactive func() bool
	Sleep       func(time.Duration)
	Exit        func(int)
}

// CheckAndPrompt checks whether the running binary is already installed in
// PATH and prompts interactively when it is not.
func CheckAndPrompt(opts Options) {
	if opts.Skip {
		return
	}
	interactive := opts.Interactive
	if interactive == nil {
		interactive = stdinIsCharDevice
	}
	if !opts.Force && !interactive() {
		return
	}

	exePath, err := os.Executable()
	if err != nil {
		return
	}
	exePath, err = filepath.Abs(exePath)
	if err != nil {
		return
	}

	homeDir, _ := os.UserHomeDir() // fallback handled by target path check
	userBinTarget := filepath.Join(homeDir, ".local", "bin", "cloudvault")
	systemBinTarget := "/usr/local/bin/cloudvault"

	if !opts.Force && AlreadyInstalled(exePath, userBinTarget, systemBinTarget) {
		return
	}
	Prompt(exePath, userBinTarget, systemBinTarget, opts)
}

func stdinIsCharDevice() bool {
	stat, err := os.Stdin.Stat()
	return err == nil && (stat.Mode()&os.ModeCharDevice) != 0
}

// AlreadyInstalled reports whether exePath matches any standard PATH target.
func AlreadyInstalled(exePath, userBinTarget, systemBinTarget string) bool {
	if IsSamePath(exePath, systemBinTarget) || IsSamePath(exePath, userBinTarget) || IsSamePath(exePath, "/usr/bin/cloudvault") {
		return true
	}
	return IsSameExecutable(exePath, systemBinTarget) || IsSameExecutable(exePath, userBinTarget)
}

// IsSamePath reports whether p1 and p2 resolve to the same filesystem path.
func IsSamePath(p1, p2 string) bool {
	if p1 == p2 {
		return true
	}
	r1, err1 := filepath.EvalSymlinks(p1)
	r2, err2 := filepath.EvalSymlinks(p2)
	return err1 == nil && err2 == nil && r1 == r2
}

// IsSameExecutable reports whether dst links to src or contains identical bytes.
func IsSameExecutable(src, dst string) bool {
	dstFi, err := os.Lstat(dst)
	if err != nil {
		return false
	}
	if dstFi.Mode()&os.ModeSymlink != 0 {
		if linkTarget, err := filepath.EvalSymlinks(dst); err == nil && linkTarget == src {
			return true
		}
	}
	same, err := system.SameFileContent(src, dst)
	return err == nil && same
}

// Prompt displays the interactive installation menu and executes the chosen action.
func Prompt(exePath, userBinTarget, systemBinTarget string, opts Options) {
	in := opts.In
	if in == nil {
		in = os.Stdin
	}
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}
	pause := opts.Sleep
	if pause == nil {
		pause = time.Sleep
	}
	exitFn := opts.Exit
	if exitFn == nil {
		exitFn = os.Exit
	}

	renderMenu(out, exePath)

	reader := bufio.NewReader(in)
	fmt.Fprintf(out, "%sSelect an option [1-4, or 'q' to quit, default 1]: %s", ansiBold+colWhite, ansiReset)
	input, _ := reader.ReadString('\n') // EOF defaults to option 1
	input = strings.TrimSpace(input)
	if input == "" {
		input = "1"
	}

	_, gitErr := os.Stat(filepath.Join(filepath.Dir(exePath), ".git"))
	isGitWorkspace := gitErr == nil

	switch strings.ToLower(input) {
	case "1":
		fmt.Fprintf(out, "\n%s[Step 1/1] Installing CloudVault for current user to ~/.local/bin/cloudvault...%s\n", ansiBold+colCyan, ansiReset)
		if ToUserLocal(exePath, userBinTarget, isGitWorkspace, out) {
			fmt.Fprintf(out, "\n%s✓ CloudVault successfully installed to %s!%s\n", colNeonGreen, userBinTarget, ansiReset)
			fmt.Fprintf(out, "%s✓ You can now open any terminal (Bash, Zsh, Fish) and type: %scloudvault%s\n\n", colNeonGreen, ansiBold+colWhite, ansiReset)
		} else {
			fmt.Fprintln(out, "\nUser installation could not be completed. Continuing to dashboard...")
		}
		pause(2 * time.Second)

	case "2":
		fmt.Fprintf(out, "\n%s[Step 1/2] Installing CloudVault system-wide to /usr/local/bin/cloudvault...%s\n", ansiBold+colCyan, ansiReset)
		if toSystemWide(exePath, systemBinTarget, isGitWorkspace, out) {
			fmt.Fprintf(out, "\n%s✓ CloudVault successfully installed to %s!%s\n", colNeonGreen, systemBinTarget, ansiReset)
			fmt.Fprintf(out, "%s✓ You can now open any terminal (Bash, Zsh, Fish) and type: %scloudvault%s\n\n", colNeonGreen, ansiBold+colWhite, ansiReset)
			fmt.Fprintf(out, "%s[Step 2/2] Configuring systemd service for automatic startup on reboot...%s\n", ansiBold+colCyan, ansiReset)
			fmt.Fprintf(out, "\n%s[8] Enable CloudVault Run on Startup (systemd)%s\n", ansiBrightCyan, ansiReset)
			if err := system.InstallService(*config.LoadConfig(), out); err != nil {
				fmt.Fprintf(out, "Error installing the systemd service: %v\n", err)
			} else {
				fmt.Fprintf(out, "%sCloudVault service configured and enabled on startup!%s\n", ansiBrightGreen, ansiReset)
			}
		} else {
			fmt.Fprintln(out, "\nSystem-wide installation could not be completed. Continuing to dashboard...")
		}
		pause(2 * time.Second)

	case "4", "q", "quit", "exit":
		fmt.Fprintf(out, "\n%sExiting CloudVault. Goodbye!%s\n", ansiDim, ansiReset)
		exitFn(0)

	default:
		fmt.Fprintf(out, "\n%sContinuing without installing...%s\n", ansiDim, ansiReset)
		pause(time.Second)
	}
}

func renderMenu(out io.Writer, exePath string) {
	fmt.Fprint(out, "\033[H\033[2J")
	const boxWidth = 74
	const title = "CloudVault First-Time Setup & Installation"
	dashCount := max(boxWidth-4-len(title), 2)
	dashL := dashCount / 2
	dashR := dashCount - dashL

	displayPath := exePath
	if homeDir, err := os.UserHomeDir(); err == nil && homeDir != "" && strings.HasPrefix(displayPath, homeDir) {
		displayPath = "~" + strings.TrimPrefix(displayPath, homeDir)
	}

	contentLines := []string{
		"CloudVault is running from: " + displayPath,
		"It is not yet installed into your system command PATH.",
		"",
		"Would you like to install CloudVault so you can run 'cloudvault'",
		"from any terminal window (Bash, Zsh, Fish) on this system?",
		"",
		fmt.Sprintf("  %s[1]%s Install for current user (~/.local/bin/cloudvault) %s[Recommended]%s",
			ansiBold+colCyan, ansiReset, ansiBold+colNeonGreen, ansiReset),
		"      No sudo required • User-level installation",
		"",
		fmt.Sprintf("  %s[2]%s Install system-wide (/usr/local/bin/cloudvault)", ansiBold+colCyan, ansiReset),
		"      Available to all users • Auto-starts on boot via systemd (requires sudo)",
		"",
		fmt.Sprintf("  %s[3]%s Run once without installing (Skip)", ansiBold+colCyan, ansiReset),
		"",
		fmt.Sprintf("  %s[4]%s Quit", ansiBold+colCyan, ansiReset),
	}

	fmt.Fprintf(out, "%s╭%s %s%s%s %s╮%s\n", colBorder, strings.Repeat("─", dashL), ansiBold+colWhite, title, ansiReset+colBorder, strings.Repeat("─", dashR), ansiReset)
	for _, l := range contentLines {
		fmt.Fprintf(out, "%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l, boxWidth-4), colBorder, ansiReset)
	}
	fmt.Fprintf(out, "%s╰%s╯%s\n\n", colBorder, strings.Repeat("─", boxWidth-2), ansiReset)
}

func fitWidth(s string, width int) string {
	plainLen := 0
	inEsc := false
	for _, r := range s {
		if r == '\033' {
			inEsc = true
			continue
		}
		if inEsc {
			if r == 'm' {
				inEsc = false
			}
			continue
		}
		plainLen++
	}
	if plainLen < width {
		return s + strings.Repeat(" ", width-plainLen)
	}
	return s
}

// ToUserLocal installs exePath into target (symlinking inside a git workspace, copying otherwise).
func ToUserLocal(exePath, target string, isGitWorkspace bool, out io.Writer) bool {
	targetDir := filepath.Dir(target)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		fmt.Fprintf(out, "Failed to create %s: %v\n", targetDir, err)
		return false
	}

	if isGitWorkspace {
		_ = os.Remove(target) // remove stale link/copy before symlinking
		if err := os.Symlink(exePath, target); err != nil {
			fmt.Fprintf(out, "Failed to create symlink: %v\n", err)
			return false
		}
		return true
	}

	if err := system.CopyBinary(exePath, target); err != nil {
		fmt.Fprintf(out, "Failed to copy binary to %s: %v\n", target, err)
		return false
	}
	return true
}

func toSystemWide(exePath, target string, isGitWorkspace bool, out io.Writer) bool {
	targetDir := filepath.Dir(target)

	if isGitWorkspace {
		_ = os.Remove(target) // best effort without sudo first
		if err := os.Symlink(exePath, target); err == nil {
			return true
		}
		fmt.Fprintln(out, "Configuring system symlink via sudo...")
		cmd := exec.Command("sudo", "ln", "-sf", exePath, target)
		cmd.Stdin = os.Stdin
		cmd.Stdout = out
		cmd.Stderr = os.Stderr
		return cmd.Run() == nil
	}

	if err := system.CopyBinary(exePath, target); err == nil {
		return true
	}

	fmt.Fprintln(out, "Copying binary to /usr/local/bin via sudo (please enter password if prompted)...")
	_ = exec.Command("sudo", "mkdir", "-p", targetDir).Run() // best effort before cp
	cmd := exec.Command("sudo", "cp", "-f", exePath, target)
	cmd.Stdin = os.Stdin
	cmd.Stdout = out
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return false
	}
	_ = exec.Command("sudo", "chmod", "0755", target).Run() // ensure executable mode
	return true
}
