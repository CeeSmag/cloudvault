package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var (
	forceInstall bool
	noInstall    bool
)

// checkAndPromptSelfInstall checks whether CloudVault is installed into the user's or system PATH.
// If running from an uninstalled directory (e.g. Downloads, Desktop, temporary extraction),
// it prompts the user with an interactive setup wizard to install it permanently.
func checkAndPromptSelfInstall() {
	if forceServer || noInstall {
		return
	}

	// Only prompt when running in an interactive terminal, unless explicitly requested via --install
	stat, err := os.Stdin.Stat()
	if !forceInstall && (err != nil || (stat.Mode()&os.ModeCharDevice) == 0) {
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

	homeDir, _ := os.UserHomeDir()
	userBinTarget := filepath.Join(homeDir, ".local", "bin", "cloudvault")
	systemBinTarget := "/usr/local/bin/cloudvault"

	// If already running directly from standard install locations, skip
	if !forceInstall {
		if isSamePath(exePath, systemBinTarget) || isSamePath(exePath, userBinTarget) || isSamePath(exePath, "/usr/bin/cloudvault") {
			return
		}
		// If system-wide or user install exists and matches the current binary, skip
		if isSameExecutable(exePath, systemBinTarget) || isSameExecutable(exePath, userBinTarget) {
			return
		}
	}

	// Prompt user to install
	promptSelfInstall(exePath, userBinTarget, systemBinTarget)
}

func isSamePath(p1, p2 string) bool {
	if p1 == p2 {
		return true
	}
	r1, err1 := filepath.EvalSymlinks(p1)
	r2, err2 := filepath.EvalSymlinks(p2)
	if err1 == nil && err2 == nil && r1 == r2 {
		return true
	}
	return false
}

func isSameExecutable(src, dst string) bool {
	dstFi, err := os.Lstat(dst)
	if err != nil {
		return false
	}

	// If symlink, resolve destination
	if dstFi.Mode()&os.ModeSymlink != 0 {
		linkTarget, err := filepath.EvalSymlinks(dst)
		if err == nil && linkTarget == src {
			return true
		}
	}

	srcFi, err := os.Stat(src)
	if err != nil {
		return false
	}
	if srcFi.Size() != dstFi.Size() {
		return false
	}

	srcHash, err1 := hashFile(src)
	dstHash, err2 := hashFile(dst)
	return err1 == nil && err2 == nil && srcHash == dstHash
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// promptSelfInstall renders the installation wizard banner and executes the chosen installation mode.
func promptSelfInstall(exePath, userBinTarget, systemBinTarget string) {
	fmt.Print("\033[H\033[2J") // Clear screen

	boxWidth := 74
	title := "CloudVault First-Time Setup & Installation"
	dashCount := boxWidth - 4 - len(title)
	if dashCount < 2 {
		dashCount = 2
	}
	dashL := dashCount / 2
	dashR := dashCount - dashL

	displayPath := exePath
	homeDir, _ := os.UserHomeDir()
	if homeDir != "" && strings.HasPrefix(displayPath, homeDir) {
		displayPath = "~" + strings.TrimPrefix(displayPath, homeDir)
	}

	line1 := fmt.Sprintf("  %s[1]%s Install system-wide (/usr/local/bin/cloudvault) %s[Recommended]%s",
		ansiBold+colCyan, ansiReset, ansiBold+colNeonGreen, ansiReset)
	line1Sub := "      Available to all users • Auto-starts on boot via systemd (requires sudo)"

	line2 := fmt.Sprintf("  %s[2]%s Install for current user only (~/.local/bin/cloudvault)",
		ansiBold+colCyan, ansiReset)
	line2Sub := "      No sudo required • User-level installation"

	line3 := fmt.Sprintf("  %s[3]%s Run once without installing (Skip)",
		ansiBold+colCyan, ansiReset)

	line4 := fmt.Sprintf("  %s[4]%s Quit",
		ansiBold+colCyan, ansiReset)

	contentLines := []string{
		"CloudVault is running from: " + displayPath,
		"It is not yet installed into your system command PATH.",
		"",
		"Would you like to install CloudVault so you can run 'cloudvault'",
		"from any terminal window (Bash, Zsh, Fish) on this system?",
		"",
		line1,
		line1Sub,
		"",
		line2,
		line2Sub,
		"",
		line3,
		"",
		line4,
	}

	fmt.Printf("%s╭%s %s%s%s %s╮%s\n", colBorder, strings.Repeat("─", dashL), ansiBold+colWhite, title, ansiReset+colBorder, strings.Repeat("─", dashR), ansiReset)
	for _, l := range contentLines {
		fmt.Printf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l, boxWidth-4), colBorder, ansiReset)
	}
	fmt.Printf("%s╰%s╯%s\n\n", colBorder, strings.Repeat("─", boxWidth-2), ansiReset)

	reader := bufio.NewReader(os.Stdin)
	fmt.Printf("%sSelect an option [1-4, or 'q' to quit, default 1]: %s", ansiBold+colWhite, ansiReset)
	input, _ := reader.ReadString('\n')
	input = strings.TrimSpace(input)
	if input == "" {
		input = "1"
	}

	isGitWorkspace := false
	if _, err := os.Stat(filepath.Join(filepath.Dir(exePath), ".git")); err == nil {
		isGitWorkspace = true
	}

	switch strings.ToLower(input) {
	case "1":
		fmt.Printf("\n%s[Step 1/2] Installing CloudVault system-wide to /usr/local/bin/cloudvault...%s\n", ansiBold+colCyan, ansiReset)
		installed := installToSystemWide(exePath, systemBinTarget, isGitWorkspace)
		if installed {
			fmt.Printf("\n%s✓ CloudVault successfully installed to %s!%s\n", colNeonGreen, systemBinTarget, ansiReset)
			fmt.Printf("%s✓ You can now open any terminal (Bash, Zsh, Fish) and type: %scloudvault%s\n\n", colNeonGreen, ansiBold+colWhite, ansiReset)
			fmt.Printf("%s[Step 2/2] Configuring systemd service for automatic startup on reboot...%s\n", ansiBold+colCyan, ansiReset)
			installOrEnableSystemdService(loadConfig())
			time.Sleep(2 * time.Second)
		} else {
			fmt.Println("\nSystem-wide installation could not be completed. Continuing to dashboard...")
			time.Sleep(2 * time.Second)
		}

	case "2":
		fmt.Printf("\n%s[Step 1/1] Installing CloudVault for current user to ~/.local/bin/cloudvault...%s\n", ansiBold+colCyan, ansiReset)
		installed := installToUserLocal(exePath, userBinTarget, isGitWorkspace)
		if installed {
			fmt.Printf("\n%s✓ CloudVault successfully installed to %s!%s\n", colNeonGreen, userBinTarget, ansiReset)
			fmt.Printf("%s✓ You can now open any terminal (Bash, Zsh, Fish) and type: %scloudvault%s\n\n", colNeonGreen, ansiBold+colWhite, ansiReset)
			time.Sleep(2 * time.Second)
		} else {
			fmt.Println("\nUser installation could not be completed. Continuing to dashboard...")
			time.Sleep(2 * time.Second)
		}

	case "3":
		fmt.Printf("\n%sContinuing without installing...%s\n", ansiDim, ansiReset)
		time.Sleep(1 * time.Second)

	case "4", "q", "quit", "exit":
		fmt.Printf("\n%sExiting CloudVault. Goodbye!%s\n", ansiDim, ansiReset)
		os.Exit(0)

	default:
		fmt.Printf("\n%sContinuing without installing...%s\n", ansiDim, ansiReset)
		time.Sleep(1 * time.Second)
	}
}

func installToSystemWide(exePath, target string, isGitWorkspace bool) bool {
	targetDir := filepath.Dir(target)

	// If running inside a development git repo, prefer symlink so builds update automatically
	if isGitWorkspace {
		// Try without sudo first
		_ = os.Remove(target)
		if err := os.Symlink(exePath, target); err == nil {
			return true
		}
		// Run via sudo
		fmt.Println("Configuring system symlink via sudo...")
		cmd := exec.Command("sudo", "ln", "-sf", exePath, target)
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run() == nil
	}

	// Standalone binary distribution: copy binary permanently
	// Try without sudo first
	if err := copyBinary(exePath, target); err == nil {
		_ = os.Chmod(target, 0755)
		return true
	}

	// Run via sudo
	fmt.Println("Copying binary to /usr/local/bin via sudo (please enter password if prompted)...")
	_ = exec.Command("sudo", "mkdir", "-p", targetDir).Run()
	cmd := exec.Command("sudo", "cp", "-f", exePath, target)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return false
	}
	_ = exec.Command("sudo", "chmod", "0755", target).Run()
	return true
}

func installToUserLocal(exePath, target string, isGitWorkspace bool) bool {
	targetDir := filepath.Dir(target)
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		fmt.Printf("Failed to create %s: %v\n", targetDir, err)
		return false
	}

	if isGitWorkspace {
		_ = os.Remove(target)
		if err := os.Symlink(exePath, target); err != nil {
			fmt.Printf("Failed to create symlink: %v\n", err)
			return false
		}
		return true
	}

	if err := copyBinary(exePath, target); err != nil {
		fmt.Printf("Failed to copy binary to %s: %v\n", target, err)
		return false
	}
	_ = os.Chmod(target, 0755)
	return true
}

func copyBinary(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmpDst := dst + ".tmp." + strconv.Itoa(os.Getpid())
	out, err := os.OpenFile(tmpDst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return err
	}
	defer func() {
		_ = out.Close()
		_ = os.Remove(tmpDst)
	}()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	_ = out.Close()

	return os.Rename(tmpDst, dst)
}
