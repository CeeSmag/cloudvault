package main

import (
	"bufio"
	"fmt"
	"strings"
)

// actionDriveAccess is dashboard option [14]: the WebDAV address for the
// Windows drive app (or any WebDAV client) and app password management.
func actionDriveAccess(cfg *Config, reader *bufio.Reader) {
	for {
		fmt.Print("\033[H\033[2J")
		fmt.Printf("%s[14] Drive Access (Windows drive app / WebDAV)%s\n\n", ansiBrightCyan, ansiReset)

		fmt.Printf("%sServer address for the drive app:%s\n", ansiBold, ansiReset)
		if ts := getTailscaleLiveInfo(); ts.ServeURL != "" {
			fmt.Printf("  %s%s%s   (from other devices, over Tailscale)\n", ansiBrightGreen, strings.TrimRight(ts.ServeURL, "/"), ansiReset)
		}
		for _, u := range lanWebURLs(cfg.ListenAddr) {
			fmt.Printf("  %s   (devices on your local network; plain HTTP)\n", u)
		}
		fmt.Printf("  %s   (this machine)\n", getLocalWebURL(cfg.ListenAddr))
		fmt.Printf("  WebDAV clients use the address followed by %s/\n\n", davPrefix)

		fmt.Printf("%sApp passwords%s (sign in to the drive; any user name):\n", ansiBold, ansiReset)
		if len(cfg.AppPasswords) == 0 {
			fmt.Println("  (none yet)")
		}
		for _, ap := range cfg.AppPasswords {
			fmt.Printf("  %s\n", describeAppPassword(ap))
		}

		fmt.Printf("\n  [n] New app password   [r] Revoke one   [Enter] Back\n> ")
		choice, _ := reader.ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(choice)) {
		case "n", "new":
			fmt.Print("Name for this device (e.g. Windows laptop): ")
			name, _ := reader.ReadString('\n')
			name = strings.TrimSpace(name)
			if name == "" {
				name = "Drive"
			}
			if len(name) > 40 {
				name = name[:40]
			}
			plain, _ := newAppPassword(cfg, name)
			if err := saveConfig(cfg); err != nil {
				fmt.Printf("%s✗ Could not save: %v%s\n", ansiBrightRed, err, ansiReset)
			} else {
				fmt.Printf("\n%s✓ App password for \"%s\":%s\n\n    %s%s%s\n\n", ansiBrightGreen, name, ansiReset, ansiBold, plain, ansiReset)
				fmt.Println("  Enter it in the drive app now. It is shown only once (only a hash is stored).")
			}
			fmt.Print("\nPress Enter to continue...")
			_, _ = reader.ReadString('\n')
		case "r", "revoke":
			fmt.Print("ID of the app password to revoke: ")
			id, _ := reader.ReadString('\n')
			if revokeAppPassword(cfg, strings.TrimSpace(id)) {
				if saveConfigReported(cfg) {
					fmt.Printf("%s✓ Revoked. Devices using it are signed out.%s\n", ansiBrightGreen, ansiReset)
				}
			} else {
				fmt.Printf("%sNo app password with that ID.%s\n", ansiBrightRed, ansiReset)
			}
			fmt.Print("Press Enter to continue...")
			_, _ = reader.ReadString('\n')
		default:
			return
		}
	}
}
