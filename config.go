package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// resolveStorageDir resolves ~, absolute, or relative paths based on config location.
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
	if filepath.IsAbs(p) {
		return p
	}
	// Relative path: resolve relative to config.json directory
	cfgPath := configFilePath()
	baseDir := filepath.Dir(cfgPath)
	return filepath.Clean(filepath.Join(baseDir, p))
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

// defaultConfig returns sensible default configuration values.
func defaultConfig() *Config {
	pwd, _ := os.Getwd()
	if pwd == "" {
		pwd = "."
	}
	storagePath := filepath.Join(pwd, "storage")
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

// configFilePath locates or defaults to config.json.
func configFilePath() string {
	if _, err := os.Stat("config.json"); err == nil {
		return "config.json"
	}
	if exe, err := os.Executable(); err == nil {
		if realExe, err := filepath.EvalSymlinks(exe); err == nil {
			candidate := filepath.Join(filepath.Dir(realExe), "config.json")
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
		}
		candidate := filepath.Join(filepath.Dir(exe), "config.json")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	if uConfig, err := os.UserConfigDir(); err == nil {
		candidate := filepath.Join(uConfig, "cloudvault", "config.json")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return "config.json"
}

// loadConfig reads config.json or returns defaults.
func loadConfig() *Config {
	cfg := defaultConfig()
	data, err := os.ReadFile(configFilePath())
	if err == nil {
		_ = json.Unmarshal(data, cfg)
	}
	return cfg
}

// saveConfig saves the configuration to config.json.
func saveConfig(cfg *Config) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(configFilePath(), data, 0644)
}
