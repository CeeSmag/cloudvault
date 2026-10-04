package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// resolveStorageDir resolves ~, absolute, or relative paths based on user home or working directory.
func resolveStorageDir(p string) string {
	if strings.HasPrefix(p, "~/") || p == "~" {
		home, err := os.UserHomeDir()
		if err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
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
	TrashTTLDays   int    `json:"trash_ttl_days"`
	TrayEnabled    bool   `json:"tray_enabled"`
}

// defaultConfig returns sensible default configuration values for new users.
func defaultConfig() *Config {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = os.Getenv("HOME")
		if home == "" {
			home = "/home"
		}
	}
	storagePath := filepath.Join(home, "cloudvault")
	return &Config{
		MasterPassword: "change-me",
		ListenAddr:     "127.0.0.1:8080",
		StorageDir:     storagePath,
		TrashDir:       filepath.Join(storagePath, ".trash"),
		MaxUploadMB:    5000,
		TrashTTLDays:   30,
		TrayEnabled:    true,
	}
}

// configFilePath locates or defaults to /home/[user]/.config/couldvault-config.json.
func configFilePath() string {
	home, _ := os.UserHomeDir()
	if home == "" {
		home = os.Getenv("HOME")
	}

	// 1. Primary default location: /home/[user]/.config/couldvault-config.json
	if home != "" {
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
	if home != "" {
		return filepath.Join(home, ".config", "couldvault-config.json")
	}
	return "couldvault-config.json"
}

// loadConfig reads ~/.config/couldvault-config.json or returns defaults.
func loadConfig() *Config {
	cfg := defaultConfig()
	target := configFilePath()
	data, err := os.ReadFile(target)
	if err == nil {
		_ = json.Unmarshal(data, cfg)
		// Ensure StorageDir defaults to ~/cloudvault if empty or legacy relative default
		if cfg.StorageDir == "" || cfg.StorageDir == "./storage" || cfg.StorageDir == "storage" {
			home, _ := os.UserHomeDir()
			if home != "" {
				cfg.StorageDir = filepath.Join(home, "cloudvault")
				cfg.TrashDir = filepath.Join(cfg.StorageDir, ".trash")
			}
		}
	} else if os.IsNotExist(err) {
		// If legacy local config.json exists, copy password and settings over
		if legacyData, lErr := os.ReadFile("config.json"); lErr == nil {
			_ = json.Unmarshal(legacyData, cfg)
		}
		// Default storage for new users: /home/[user]/cloudvault
		home, _ := os.UserHomeDir()
		if home != "" {
			cfg.StorageDir = filepath.Join(home, "cloudvault")
			cfg.TrashDir = filepath.Join(cfg.StorageDir, ".trash")
		}
		_ = saveConfig(cfg)
	}
	return cfg
}

// saveConfig saves the configuration to ~/.config/couldvault-config.json.
func saveConfig(cfg *Config) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	target := configFilePath()
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	return os.WriteFile(target, data, 0644)
}
