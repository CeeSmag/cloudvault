package main

import (
	"encoding/json"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

var configMutex sync.Mutex

// getUserHome returns the reliable user home directory across interactive and non-interactive systemd environments.
func getUserHome() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	if u, err := user.Current(); err == nil && u.HomeDir != "" {
		return u.HomeDir
	}
	if sudoUser := os.Getenv("SUDO_USER"); sudoUser != "" {
		if u, err := user.Lookup(sudoUser); err == nil && u.HomeDir != "" {
			return u.HomeDir
		}
	}
	return "/home"
}

// defaultStorageDir is where a new install keeps its files: ~/VaultStorage.
// Older versions used ~/cloudvault; when that folder holds a CloudVault
// storage (it has the .trash folder the server creates) it is kept, so a
// missing or empty storage_dir never makes existing files seem to vanish.
func defaultStorageDir(home string) string {
	legacy := filepath.Join(home, "cloudvault")
	if info, err := os.Stat(filepath.Join(legacy, ".trash")); err == nil && info.IsDir() {
		return legacy
	}
	return filepath.Join(home, "VaultStorage")
}

// resolveStorageDir resolves ~, absolute, or relative paths based on user home or working directory.
func resolveStorageDir(p string) string {
	if strings.HasPrefix(p, "~/") || p == "~" {
		home := getUserHome()
		if p == "~" {
			return home
		}
		return filepath.Join(home, p[2:])
	}
	abs, err := filepath.Abs(p)
	if err == nil {
		return abs
	}
	return p
}

// Config represents persistent application settings.
type Config struct {
	MasterPassword string `json:"master_password"`
	ListenAddr     string `json:"listen_addr"`
	StorageDir     string `json:"storage_dir"`
	TrashDir       string `json:"trash_dir"`
	MaxUploadMB    int64  `json:"max_upload_mb"`
	DiskReserveMB  int64  `json:"disk_reserve_mb"`
	TrashTTLDays   int    `json:"trash_ttl_days"`
	Debug          bool   `json:"debug"`
	// LegacyTUI opens the previous terminal dashboard instead of the
	// current one. Same effect as --legacy-tui, but it sticks.
	LegacyTUI         bool   `json:"legacy_tui,omitempty"`
	TailscaleEnabled  bool   `json:"tailscale_enabled"`
	TailscaleAuthKey  string `json:"tailscale_auth_key"`
	TailscaleHostname string `json:"tailscale_hostname"`
	TailscaleHTTPS    bool   `json:"tailscale_https"`
	// How the Tailscale node last logged in: "auth_key", "interactive"
	// (QR code or web link) or "web_link" (link opened from the dashboard).
	TailscaleLoginMethod string `json:"tailscale_login_method,omitempty"`
	IgnoreOSJunk         bool   `json:"ignore_os_junk"`
}

// defaultDiskReserveMB is the free space CloudVault never fills with
// uploads: 10 GB kept for the system, so a full storage disk does not take
// the machine down with it. Set disk_reserve_mb to 0 to switch it off (not
// recommended).
const defaultDiskReserveMB = 10 * 1024

// defaultListenAddr listens on every network interface, so other devices on
// the local network can reach CloudVault (http://<this-pc-ip>:8080). Use
// "127.0.0.1:8080" (dashboard [5] Local Network Access) to allow only this computer.
const defaultListenAddr = "0.0.0.0:8080"

// defaultConfig returns sensible default configuration values for new users.
func defaultConfig() *Config {
	home := getUserHome()
	storagePath := defaultStorageDir(home)
	return &Config{
		MasterPassword:    "", // no built-in password: first-time setup must set one
		ListenAddr:        defaultListenAddr,
		StorageDir:        storagePath,
		TrashDir:          filepath.Join(storagePath, ".trash"),
		MaxUploadMB:       5000, // 0 = unlimited: free space minus DiskReserveMB
		DiskReserveMB:     defaultDiskReserveMB,
		TrashTTLDays:      30,
		Debug:             false,
		TailscaleEnabled:  false,
		TailscaleAuthKey:  "",
		TailscaleHostname: tailscaleHostnamePrefix,
		TailscaleHTTPS:    true,
		IgnoreOSJunk:      false,
	}
}

// configFilePath locates or defaults to /home/[user]/.config/couldvault-config.json.
func configFilePath() string {
	home := getUserHome()

	// 1. Primary default location: /home/[user]/.config/couldvault-config.json
	if home != "" && home != "/home" {
		primary := filepath.Join(home, ".config", "couldvault-config.json")
		if _, err := os.Stat(primary); err == nil {
			return primary
		}
		// Also accept cloudvault-config.json if existing
		alt := filepath.Join(home, ".config", "cloudvault-config.json")
		if _, err := os.Stat(alt); err == nil {
			return alt
		}
	}

	// 2. Default target for new users: /home/[user]/.config/couldvault-config.json
	if home != "" && home != "/home" {
		return filepath.Join(home, ".config", "couldvault-config.json")
	}
	return "couldvault-config.json"
}

// loadConfig reads ~/.config/couldvault-config.json or returns defaults.
func loadConfig() *Config {
	configMutex.Lock()
	defer configMutex.Unlock()

	cfg := defaultConfig()
	target := configFilePath()
	data, err := os.ReadFile(target)
	if err == nil {
		_ = json.Unmarshal(data, cfg)
		// An empty or legacy relative storage_dir falls back to the default folder
		if cfg.StorageDir == "" || cfg.StorageDir == "./storage" || cfg.StorageDir == "storage" {
			home := getUserHome()
			if home != "" && home != "/home" {
				cfg.StorageDir = defaultStorageDir(home)
				cfg.TrashDir = filepath.Join(cfg.StorageDir, ".trash")
			}
		}
		if fixed, changed := migrateHostname(cfg.TailscaleHostname); changed {
			old := cfg.TailscaleHostname
			cfg.TailscaleHostname = fixed
			if old != "" {
				if err := saveConfigLocked(cfg); err != nil {
					LogWarn("CONFIG", "Tailscale hostname %q changed to %q in memory (could not save: %v)", old, fixed, err)
				} else {
					LogWarn("CONFIG", "Tailscale hostname %q changed to %q: VaultDrive finds the server by the %q prefix", old, fixed, tailscaleHostnamePrefix)
				}
			}
		}
	} else if os.IsNotExist(err) {
		// If legacy local config.json exists, copy password and settings over
		if legacyData, lErr := os.ReadFile("config.json"); lErr == nil {
			_ = json.Unmarshal(legacyData, cfg)
		}
		// Default storage for new users: /home/[user]/VaultStorage
		home := getUserHome()
		if home != "" && home != "/home" {
			cfg.StorageDir = defaultStorageDir(home)
			cfg.TrashDir = filepath.Join(cfg.StorageDir, ".trash")
		}
		if err := saveConfigLocked(cfg); err != nil {
			LogWarn("CONFIG", "Could not create the config file %s: %v", target, err)
		}
	}
	return cfg
}

// migrateHostname applies the hostname rule to a stored value: a name
// without the "cloudvault" prefix gets it added ("myserver" ->
// "cloudvault-myserver"); a value with nothing usable becomes "cloudvault".
func migrateHostname(stored string) (string, bool) {
	if stored == "" {
		return tailscaleHostnamePrefix, true
	}
	fixed, err := normalizeHostname(stored)
	if err != nil {
		fixed = tailscaleHostnamePrefix
	}
	return fixed, fixed != stored
}

// saveConfig saves the configuration to ~/.config/couldvault-config.json with thread-safety and atomic rename.
func saveConfig(cfg *Config) error {
	configMutex.Lock()
	defer configMutex.Unlock()
	return saveConfigLocked(cfg)
}

func saveConfigLocked(cfg *Config) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	target := configFilePath()
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}

	tmpTarget := target + ".tmp." + strconv.Itoa(os.Getpid())
	f, err := os.OpenFile(tmpTarget, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpTarget)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpTarget)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpTarget)
		return err
	}

	return os.Rename(tmpTarget, target)
}
