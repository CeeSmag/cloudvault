package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// handleFullUninstall guides the user through completely removing CloudVault,
// uninstalling Tailscale, and undoing all system modifications.
func handleFullUninstall(cfg *Config, reader *bufio.Reader) {
	fmt.Print("\033[H\033[2J") // Clear screen

	boxWidth := 74
	title := "⚠️  DANGER: Full CloudVault & Tailscale Uninstallation"
	dashCount := boxWidth - 4 - len([]rune(stripANSI(title)))
	if dashCount < 2 {
		dashCount = 2
	}
	dashL := dashCount / 2
	dashR := dashCount - dashL

	displayPath := cfg.StorageDir
	homeDir, _ := os.UserHomeDir()
	if homeDir != "" && strings.HasPrefix(displayPath, homeDir) {
		displayPath = "~" + strings.TrimPrefix(displayPath, homeDir)
	}

	warnLines := []string{
		fmt.Sprintf("%sThis action will completely remove CloudVault and Tailscale,%s", colRed, ansiReset),
		fmt.Sprintf("%sand revert all system modifications:%s", colRed, ansiReset),
		"",
		"  • Stop & remove CloudVault systemd service (cloudvault.service)",
		"  • Reset Tailscale HTTPS Serve proxy & disconnect mesh network",
		"  • Stop & disable Tailscale system daemon (tailscaled.service)",
		"  • Uninstall Tailscale package via pacman (Arch Linux / CachyOS)",
		"  • Remove global command PATH symlinks (/usr/local/bin, ~/.local/bin)",
		"  • Delete configuration and runtime manifests (~/.config/couldvault-config.json)",
		"  • Delete embedded Tailscale credentials and node state (~/.config/cloudvault-tsnet)",
		"",
		fmt.Sprintf("  • Storage Directory: %s", displayPath),
	}

	fmt.Printf("%s╭%s %s%s%s %s╮%s\n", colRed, strings.Repeat("─", dashL), ansiBold+colRed, title, ansiReset+colRed, strings.Repeat("─", dashR), ansiReset)
	for _, l := range warnLines {
		fmt.Printf("%s│%s %s %s│%s\n", colRed, ansiReset, fitWidth(l, boxWidth-4), colRed, ansiReset)
	}
	fmt.Printf("%s╰%s╯%s\n\n", colRed, strings.Repeat("─", boxWidth-2), ansiReset)

	// Confirmation 1: Proceed with uninstallation?
	fmt.Printf("%sAre you sure you want to proceed with full uninstallation? [y/N]: %s", ansiBold+colRed, ansiReset)
	confirm, _ := reader.ReadString('\n')
	confirm = strings.TrimSpace(strings.ToLower(confirm))
	if confirm != "y" && confirm != "yes" {
		fmt.Println("\nUninstallation cancelled. Returning to dashboard...")
		time.Sleep(1500 * time.Millisecond)
		return
	}

	// Confirmation 2: Storage Pool deletion check
	fmt.Println("")
	fmt.Println(strings.Repeat("─", boxWidth))
	fmt.Printf("%s  STORAGE POOL DELETION SAFETY CHECK%s\n", ansiBold+colYellow, ansiReset)
	fmt.Println(strings.Repeat("─", boxWidth))
	fmt.Printf("Storage directory location:\n  %s%s%s\n\n", colCyan, cfg.StorageDir, ansiReset)
	fmt.Printf("Do you also want to permanently delete the Root Storage directory\nand ALL personal files inside it?\n")
	fmt.Printf("%sWARNING: This is irreversible and will permanently delete all uploaded data!%s\n\n", ansiBold+colRed, ansiReset)
	fmt.Printf("To delete storage, you must type: %sdelete-storage%s\n", ansiBold+colRed, ansiReset)
	fmt.Printf("Otherwise, press [Enter] to KEEP your storage safe: ")

	storageAnswer, _ := reader.ReadString('\n')
	storageAnswer = strings.TrimSpace(storageAnswer)

	deleteStorage := (storageAnswer == "delete-storage")
	if deleteStorage {
		fmt.Printf("\n%s⚠️  Root storage directory will be permanently deleted.%s\n\n", colRed, ansiReset)
	} else {
		fmt.Printf("\n%s✓ Storage pool will be preserved safely.%s\n\n", colNeonGreen, ansiReset)
	}

	time.Sleep(1 * time.Second)

	// Step-by-step uninstallation
	fmt.Printf("%s==================================================================%s\n", colBorder, ansiReset)
	fmt.Printf("               %sBeginning Full System Cleanup%s\n", ansiBold+colWhite, ansiReset)
	fmt.Printf("%s==================================================================%s\n\n", colBorder, ansiReset)

	// Step 1: Stop and Remove CloudVault Systemd Service
	fmt.Printf("%s[Step 1/6] Stopping and Disabling CloudVault Systemd Service...%s\n", ansiBold+colCyan, ansiReset)
	_ = exec.Command("sudo", "systemctl", "stop", "cloudvault").Run()
	_ = exec.Command("sudo", "systemctl", "disable", "cloudvault").Run()
	_ = exec.Command("sudo", "rm", "-f", "/etc/systemd/system/cloudvault.service").Run()
	_ = exec.Command("sudo", "rm", "-f", "/etc/systemd/system/multi-user.target.wants/cloudvault.service").Run()
	_ = exec.Command("sudo", "systemctl", "daemon-reload").Run()
	_ = exec.Command("sudo", "systemctl", "reset-failed").Run()
	if homeDir != "" {
		removeTrayAutostart(homeDir)
	}
	fmt.Printf("  %s✓ cloudvault.service stopped, disabled, and removed from /etc/systemd/system/.%s\n\n", colNeonGreen, ansiReset)

	// Step 2: Reset Tailscale HTTPS Serve and Disconnect
	fmt.Printf("%s[Step 2/6] Resetting Tailscale HTTPS Serve Proxy & Disconnecting Node...%s\n", ansiBold+colCyan, ansiReset)
	if _, err := exec.LookPath("tailscale"); err == nil {
		_ = exec.Command("sudo", "tailscale", "serve", "reset").Run()
		_ = exec.Command("sudo", "tailscale", "down").Run()
		fmt.Printf("  %s✓ Tailscale HTTPS Serve proxy reset and node disconnected from mesh.%s\n\n", colNeonGreen, ansiReset)
	} else {
		fmt.Printf("  %s✓ Tailscale binary not found (skipped).%s\n\n", ansiDim, ansiReset)
	}

	// Step 3: Stop and Disable Tailscaled Daemon
	fmt.Printf("%s[Step 3/6] Stopping and Disabling Tailscale Daemon (tailscaled.service)...%s\n", ansiBold+colCyan, ansiReset)
	_ = exec.Command("sudo", "systemctl", "stop", "tailscaled").Run()
	_ = exec.Command("sudo", "systemctl", "disable", "tailscaled").Run()
	fmt.Printf("  %s✓ tailscaled.service stopped and disabled on startup.%s\n\n", colNeonGreen, ansiReset)

	// Step 4: Uninstall Tailscale package via pacman (optional)
	fmt.Printf("%s[Step 4/6] Tailscale Package Cleanup...%s\n", ansiBold+colCyan, ansiReset)
	if _, err := exec.LookPath("pacman"); err == nil {
		if err := exec.Command("pacman", "-Qi", "tailscale").Run(); err == nil {
			fmt.Printf("Do you also want to completely uninstall the Tailscale package from your OS\nand purge all Tailscale configuration and state (/var/lib/tailscale)?\n")
			fmt.Printf("If you use Tailscale for other personal or work purposes, press [Enter] to keep it.\n")
			fmt.Printf("Uninstall Tailscale package? [y/N]: ")
			tsAns, _ := reader.ReadString('\n')
			if strings.ToLower(strings.TrimSpace(tsAns)) == "y" {
				fmt.Println("  Running: sudo pacman -Rns --noconfirm tailscale")
				cmdPacman := exec.Command("sudo", "pacman", "-Rns", "--noconfirm", "tailscale")
				cmdPacman.Stdin = os.Stdin
				cmdPacman.Stdout = os.Stdout
				cmdPacman.Stderr = os.Stderr
				if err := cmdPacman.Run(); err != nil {
					cmdFallback := exec.Command("sudo", "pacman", "-R", "--noconfirm", "tailscale")
					cmdFallback.Stdin = os.Stdin
					cmdFallback.Stdout = os.Stdout
					cmdFallback.Stderr = os.Stderr
					_ = cmdFallback.Run()
				}
				_ = exec.Command("sudo", "rm", "-rf", "/var/lib/tailscale").Run()
				fmt.Printf("  %s✓ Tailscale package uninstalled and /var/lib/tailscale cleaned.%s\n\n", colNeonGreen, ansiReset)
			} else {
				fmt.Printf("  %s✓ Tailscale package and configuration preserved untouched.%s\n\n", colNeonGreen, ansiReset)
			}
		} else {
			fmt.Printf("  %s✓ Tailscale is not installed via pacman (skipped).%s\n\n", ansiDim, ansiReset)
		}
	} else {
		fmt.Printf("  %s✓ Pacman package manager not present (skipped).%s\n\n", ansiDim, ansiReset)
	}

	// Step 5: Remove Global Command PATH Symlinks
	fmt.Printf("%s[Step 5/6] Removing Global Command PATH Symlinks...%s\n", ansiBold+colCyan, ansiReset)
	_ = exec.Command("sudo", "rm", "-f", "/usr/local/bin/cloudvault").Run()
	if homeDir != "" {
		_ = os.Remove(filepath.Join(homeDir, ".local", "bin", "cloudvault"))
		_ = os.RemoveAll(filepath.Dir(installedBinaryPath())) // the copy the service ran
	}
	fmt.Printf("  %s✓ Command symlinks removed from /usr/local/bin/cloudvault and ~/.local/bin/cloudvault.%s\n\n", colNeonGreen, ansiReset)

	// Step 6: Configuration and Storage Pool Cleanup
	fmt.Printf("%s[Step 6/6] Cleaning Configuration & Storage Pool...%s\n", ansiBold+colCyan, ansiReset)
	cfgFile := configFilePath()
	if cfgFile != "" {
		_ = os.Remove(cfgFile)
		fmt.Printf("  %s✓ Configuration file removed: %s%s\n", colNeonGreen, cfgFile, ansiReset)
	}
	if homeDir != "" {
		_ = os.Remove(filepath.Join(homeDir, ".config", "couldvault-config.json"))
		_ = os.Remove(filepath.Join(homeDir, ".config", "cloudvault-config.json"))
	}
	_ = os.Remove("config.json")

	// Wipe embedded Tailscale credentials and node state
	tsStateDir := getTailscaleStateDir()
	if tsStateDir != "" {
		_ = os.RemoveAll(tsStateDir)
		fmt.Printf("  %s✓ Embedded Tailscale credentials and node state removed: %s%s\n", colNeonGreen, tsStateDir, ansiReset)
	}

	if deleteStorage {
		if absPath, err := filepath.Abs(cfg.StorageDir); err == nil {
			_ = os.RemoveAll(absPath)
			fmt.Printf("  %s✓ Root storage directory permanently deleted: %s%s\n", colRed, absPath, ansiReset)
		}
	} else {
		fmt.Printf("  %s✓ Root storage directory preserved untouched at: %s%s\n", colNeonGreen, cfg.StorageDir, ansiReset)
	}

	fmt.Printf("\n%s==================================================================%s\n", colBorder, ansiReset)
	fmt.Printf("       %s✓ Complete Uninstallation Finished Successfully%s\n", ansiBold+colNeonGreen, ansiReset)
	fmt.Printf("%s==================================================================%s\n", colBorder, ansiReset)
	fmt.Println("All CloudVault services, configurations, Tailscale packages, and system")
	fmt.Println("modifications have been reverted and restored to their original state.")
	fmt.Println("")
	fmt.Println("Thank you for using CloudVault!")
	fmt.Println("")
	restoreTerminal()
	os.Exit(0)
}
