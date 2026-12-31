package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"cloudvault/internal/fsatomic"
)

var configMutex sync.Mutex

// WarnLogger allows the diagnostics subsystem to hook into config warnings.
var WarnLogger func(format string, args ...any)

func logWarn(format string, args ...any) {
	if WarnLogger != nil {
		WarnLogger(format, args...)
	} else {
		log.Printf("WARN [CONFIG] "+format, args...)
	}
}

// TailscaleHostnamePrefix is the required prefix for CloudVault Tailscale hostnames.
const TailscaleHostnamePrefix = "cloudvault"

// MaxHostnameLen is the DNS label limit Tailscale applies to device names.
const MaxHostnameLen = 63

// ErrHostnameEmpty is returned when an input hostname has no usable characters.
var ErrHostnameEmpty = errors.New("the name has no usable characters (use letters, digits and \"-\")")

// GetUserHome returns the reliable user home directory across interactive and non-interactive systemd environments.
func GetUserHome() string {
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

// ConfigDir returns the user's XDG configuration directory: $XDG_CONFIG_HOME
// when set to an absolute path (per the XDG Base Directory Specification), or
// $HOME/.config otherwise. Returns "" if no home directory can be determined.
func ConfigDir() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Clean(xdg)
	}
	if home := GetUserHome(); home != "" && home != "/home" {
		return filepath.Join(home, ".config")
	}
	return ""
}

// StateDir returns CloudVault's XDG state directory: $XDG_STATE_HOME/cloudvault
// when $XDG_STATE_HOME is an absolute path, or $HOME/.local/state/cloudvault
// otherwise.
func StateDir() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(filepath.Clean(xdg), "cloudvault")
	}
	if home := GetUserHome(); home != "" && home != "/home" {
		return filepath.Join(home, ".local", "state", "cloudvault")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("cloudvault-state-%d", os.Getuid()))
}

// SyncDir fsyncs a directory so renames inside it are durable across crashes.
func SyncDir(dir string) error {
	return fsatomic.SyncDir(dir)
}

// WriteFileAtomic writes data to path via a private temporary file in the same
// directory, fsyncs the file, atomically renames it into place, and fsyncs the
// parent directory. Parent directories are created with mode 0700 if missing.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	return fsatomic.WriteFileAtomicMkdir(path, data, perm, 0o700)
}

// DefaultStorageDir is where a new install keeps its files: ~/VaultStorage.
// Older versions used ~/cloudvault; when that folder holds a CloudVault
// storage (it has the .trash folder the server creates) it is kept, so a
// missing or empty storage_dir never makes existing files seem to vanish.
func DefaultStorageDir(home string) string {
	legacy := filepath.Join(home, "cloudvault")
	if info, err := os.Stat(filepath.Join(legacy, ".trash")); err == nil && info.IsDir() {
		return legacy
	}
	return filepath.Join(home, "VaultStorage")
}

// ResolveStorageDir resolves ~, absolute, or relative paths based on user home or working directory.
func ResolveStorageDir(p string) string {
	if strings.HasPrefix(p, "~/") || p == "~" {
		home := GetUserHome()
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
	MasterPassword    string `json:"master_password"`
	ListenAddr        string `json:"listen_addr"`
	StorageDir        string `json:"storage_dir"`
	TrashDir          string `json:"trash_dir"`
	StorageLimitMB    int64  `json:"storage_limit_mb"` // 0 = Max Storage (see storage_limits.go)
	DiskReserveMB     int64  `json:"disk_reserve_mb"`
	TrashTTLDays      int    `json:"trash_ttl_days"`
	Debug             bool   `json:"debug"`
	TailscaleEnabled  bool   `json:"tailscale_enabled"`
	TailscaleAuthKey  string `json:"tailscale_auth_key"`
	TailscaleHostname string `json:"tailscale_hostname"`
	TailscaleHTTPS    bool   `json:"tailscale_https"`
	// How the Tailscale node last logged in: "auth_key", "interactive"
	// (QR code or web link) or "web_link" (link opened from the dashboard).
	TailscaleLoginMethod string `json:"tailscale_login_method,omitempty"`
	IgnoreOSJunk         bool   `json:"ignore_os_junk"`
	// WebappEnabled controls whether the web UI (single page app) is served.
	// When false, web requests return 404 while API and sync clients (VaultDrive) work normally.
	WebappEnabled bool `json:"webapp_enabled"`
	// Hardware acceleration mode for video transcoding: "auto" (default),
	// "cpu", "nvidia-dgpu", "amd-dgpu", "amd-igpu", "intel-dgpu", "intel-igpu",
	// or legacy "nvidia", "amd", "intel", "nvenc", "vaapi", "qsv".
	HardwareAccel string `json:"hardware_accel,omitempty"`
	// UploadWorkers is the maximum number of parallel upload streams.
	UploadWorkers int `json:"upload_workers,omitempty"`
	// UploadWorkersMode determines concurrency tuning: "auto" (default) or "manual".
	UploadWorkersMode string `json:"upload_workers_mode,omitempty"`
	// RescanMinutes is how often the server reads the folders clients listed in
	// the last hour again, to put files added or removed outside the API into
	// the change feed. 0 switches the rescan off.
	RescanMinutes int `json:"rescan_minutes"`
	// TerminalPageGap is the horizontal space between the terminal edge and the page (0..6, default 0).
	TerminalPageGap *int `json:"terminal_page_gap,omitempty"`
	// PageSectionGap is the horizontal space between the page and its sections (0..6, default 0).
	PageSectionGap *int `json:"page_section_gap,omitempty"`
	// SectionGap is the horizontal gap in spaces between side-by-side panels
	// on the dashboard (0..10, default 2).
	SectionGap *int `json:"section_gap,omitempty"`
	// SectionOptionGap is the horizontal space between a section border and its options/add-ons (0..6, default 0).
	SectionOptionGap *int `json:"section_option_gap,omitempty"`
	// ColorPalette is the color theme for the dashboard ("default", "catppuccin", "dracula", "nord").
	ColorPalette string `json:"color_palette,omitempty"`
	// DashboardIntervalMS is how often the terminal dashboard refreshes, in
	// milliseconds (0 = the dashboard's default).
	DashboardIntervalMS int `json:"dashboard_interval_ms,omitempty"`
	// DashboardGlyphs is the dashboard's symbol set: "auto" (the plain set on
	// the Linux console), "unicode" or "tty" ("" = auto).
	DashboardGlyphs string `json:"dashboard_glyphs,omitempty"`
	// DashboardBackground is whether the theme colours the terminal: "terminal",
	// "paint" or "off" (transparent; "" = terminal).
	DashboardBackground string `json:"dashboard_background,omitempty"`
	// DashboardBackgroundBeforeTransparent is the background mode the
	// transparency switch restores when it is turned off again.
	DashboardBackgroundBeforeTransparent string `json:"dashboard_background_before_transparent,omitempty"`
}

// DefaultRescanMinutes is the default of Config.RescanMinutes.
const DefaultRescanMinutes = 5

// Dashboard color theme constants.
const (
	DefaultColorPalette = "default"
)

// NormalizeColorPalette returns a clean palette identifier, defaulting to "default" when empty.
func NormalizeColorPalette(name string) string {
	clean := strings.ToLower(strings.TrimSpace(name))
	if clean == "" {
		return DefaultColorPalette
	}
	return clean
}

// EffectiveColorPalette returns the configured color palette.
func (c Config) EffectiveColorPalette() string {
	return NormalizeColorPalette(c.ColorPalette)
}

// Theme spacing bounds and defaults for the dashboard.
const (
	DefaultTerminalPageGap = 0
	MinTerminalPageGap     = 0
	MaxTerminalPageGap     = 6

	DefaultPageSectionGap = 0
	MinPageSectionGap     = 0
	MaxPageSectionGap     = 6

	DefaultSectionGap = 2
	MinSectionGap     = 0
	MaxSectionGap     = 10

	DefaultSectionOptionGap = 0
	MinSectionOptionGap     = 0
	MaxSectionOptionGap     = 6
)

// IntPtr returns a pointer to v.
func IntPtr(v int) *int { return &v }

// NormalizeTerminalPageGap clamps a terminal-to-page gap to [MinTerminalPageGap, MaxTerminalPageGap].
func NormalizeTerminalPageGap(gap int) int {
	return min(max(gap, MinTerminalPageGap), MaxTerminalPageGap)
}

// EffectiveTerminalPageGap returns the configured terminal-to-page gap.
func (c Config) EffectiveTerminalPageGap() int {
	if c.TerminalPageGap == nil {
		return DefaultTerminalPageGap
	}
	return NormalizeTerminalPageGap(*c.TerminalPageGap)
}

// NormalizePageSectionGap clamps a page-to-section gap to [MinPageSectionGap, MaxPageSectionGap].
func NormalizePageSectionGap(gap int) int {
	return min(max(gap, MinPageSectionGap), MaxPageSectionGap)
}

// EffectivePageSectionGap returns the configured page-to-section gap.
func (c Config) EffectivePageSectionGap() int {
	if c.PageSectionGap == nil {
		return DefaultPageSectionGap
	}
	return NormalizePageSectionGap(*c.PageSectionGap)
}

// NormalizeSectionGap clamps a section gap to [MinSectionGap, MaxSectionGap].
func NormalizeSectionGap(gap int) int {
	return min(max(gap, MinSectionGap), MaxSectionGap)
}

// EffectiveSectionGap returns the configured section gap, defaulting to
// DefaultSectionGap when unset and clamping to [MinSectionGap, MaxSectionGap].
func (c Config) EffectiveSectionGap() int {
	if c.SectionGap == nil {
		return DefaultSectionGap
	}
	return NormalizeSectionGap(*c.SectionGap)
}

// NormalizeSectionOptionGap clamps a section-to-option gap to [MinSectionOptionGap, MaxSectionOptionGap].
func NormalizeSectionOptionGap(gap int) int {
	return min(max(gap, MinSectionOptionGap), MaxSectionOptionGap)
}

// EffectiveSectionOptionGap returns the configured section-to-option gap.
func (c Config) EffectiveSectionOptionGap() int {
	if c.SectionOptionGap == nil {
		return DefaultSectionOptionGap
	}
	return NormalizeSectionOptionGap(*c.SectionOptionGap)
}

const (
	UploadWorkersModeAuto   = "auto"
	UploadWorkersModeManual = "manual"
)

// NormalizeUploadWorkersMode returns "auto" or "manual" (defaulting to "auto").
func NormalizeUploadWorkersMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case UploadWorkersModeManual:
		return UploadWorkersModeManual
	default:
		return UploadWorkersModeAuto
	}
}

const (
	HWAccelAuto       = "auto"
	HWAccelCPU        = "cpu"
	HWAccelNvidiaDGPU = "nvidia-dgpu"
	HWAccelAMDDGPU    = "amd-dgpu"
	HWAccelAMDIGPU    = "amd-igpu"
	HWAccelIntelDGPU  = "intel-dgpu"
	HWAccelIntelIGPU  = "intel-igpu"
	HWAccelNvidia     = "nvidia"
	HWAccelAMD        = "amd"
	HWAccelIntel      = "intel"
	HWAccelNVENC      = "nvenc"
	HWAccelVAAPI      = "vaapi"
	HWAccelQSV        = "qsv"
)

// IsValidHardwareAccel reports whether mode is a recognized hardware acceleration setting.
func IsValidHardwareAccel(mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case HWAccelAuto, HWAccelCPU,
		HWAccelNvidiaDGPU, HWAccelAMDDGPU, HWAccelAMDIGPU, HWAccelIntelDGPU, HWAccelIntelIGPU,
		HWAccelNvidia, HWAccelAMD, HWAccelIntel,
		HWAccelNVENC, HWAccelVAAPI, HWAccelQSV:
		return true
	default:
		return false
	}
}

// NormalizeHardwareAccel returns a canonical hardware acceleration mode,
// defaulting to "auto" when empty or unrecognized.
func NormalizeHardwareAccel(mode string) string {
	m := strings.ToLower(strings.TrimSpace(mode))
	if IsValidHardwareAccel(m) {
		return m
	}
	return HWAccelAuto
}

// DefaultListenAddr listens on every network interface, so other devices on
// the local network can reach CloudVault (http://<this-pc-ip>:8080). Use
// "127.0.0.1:8080" (dashboard [5] Local Network Access) to allow only this computer.
const DefaultListenAddr = "0.0.0.0:8080"

// DefaultUploadWorkers returns a sensible default for parallel upload workers (4, or the CPU threads if fewer).
func DefaultUploadWorkers() int {
	return min(4, max(runtime.NumCPU(), 1))
}

// NormalizeUploadWorkers ensures the worker count stays within [1, runtime.NumCPU()].
func NormalizeUploadWorkers(workers int) int {
	cores := max(runtime.NumCPU(), 1)
	if workers <= 0 {
		return min(4, cores)
	}
	if workers > cores {
		return cores
	}
	return workers
}

// DefaultTrashDays is how long a deleted file stays in the trash when nothing
// else is set, and MaxTrashDays the longest that can be chosen: ten years.
const (
	DefaultTrashDays = 30
	MaxTrashDays     = 3650
)

// TrashDays is how many days a deleted file stays in the trash: trash_ttl_days,
// or the default when that is not set.
func (c *Config) TrashDays() int {
	if c.TrashTTLDays <= 0 {
		return DefaultTrashDays
	}
	return c.TrashTTLDays
}

// CheckTrashDays reports whether days can be chosen for the trash.
func CheckTrashDays(days int) error {
	if days < 1 || days > MaxTrashDays {
		return fmt.Errorf("deleted files can be kept for 1 to %d days", MaxTrashDays)
	}
	return nil
}

// ValidateUploadWorkers checks whether workers is an integer within [1, ceiling].
func ValidateUploadWorkers(workers, ceiling int) (int, error) {
	if ceiling < 1 {
		ceiling = 1
	}
	if workers < 1 {
		return 0, errors.New("upload workers must be at least 1")
	}
	if workers > ceiling {
		return 0, fmt.Errorf("upload workers cannot exceed the evaluator limit of %d on this system", ceiling)
	}
	return workers, nil
}

// DefaultConfig returns sensible default configuration values for new users.
func DefaultConfig() *Config {
	home := GetUserHome()
	storagePath := DefaultStorageDir(home)
	return &Config{
		MasterPassword:    "", // no built-in password: first-time setup must set one
		ListenAddr:        DefaultListenAddr,
		StorageDir:        storagePath,
		TrashDir:          filepath.Join(storagePath, ".trash"),
		DiskReserveMB:     DefaultDiskReserveMB,
		TrashTTLDays:      DefaultTrashDays,
		Debug:             false,
		TailscaleEnabled:  false,
		TailscaleAuthKey:  "",
		TailscaleHostname: TailscaleHostnamePrefix,
		TailscaleHTTPS:    true,
		IgnoreOSJunk:      true, // hide desktop junk (Thumbs.db, .DS_Store, ...) and drop it on upload
		WebappEnabled:     true, // web application enabled by default
		HardwareAccel:     HWAccelAuto,
		UploadWorkers:     DefaultUploadWorkers(),
		RescanMinutes:     DefaultRescanMinutes,
	}
}

// ConfigFilePath locates or defaults to $XDG_CONFIG_HOME/couldvault-config.json
// (falling back to ~/.config/couldvault-config.json when XDG_CONFIG_HOME is unset).
func ConfigFilePath() string {
	cfgDir := ConfigDir()

	if cfgDir == "" {
		if uDir, err := os.UserConfigDir(); err == nil && uDir != "" {
			cfgDir = uDir
		}
	}
	if cfgDir != "" {
		primary := filepath.Join(cfgDir, "couldvault-config.json")
		if _, err := os.Stat(primary); err == nil {
			return primary
		}
		// Also accept cloudvault-config.json if existing
		alt := filepath.Join(cfgDir, "cloudvault-config.json")
		if _, err := os.Stat(alt); err == nil {
			return alt
		}
		return primary
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("couldvault-config-%d.json", os.Getuid()))
}

// Load reads the settings file, or creates one with the default settings when
// there is none. A file that is there and cannot be read or understood is an
// error that says where and what to do: going on with default settings would
// serve an empty folder, and delete from the trash what was to stay. So is a
// file that has gone from a computer where a server has run.
func Load() (*Config, error) {
	configMutex.Lock()
	defer configMutex.Unlock()
	return loadConfigLocked(neverServed())
}

// Reload is Load for a server that runs. It has settings, so a missing file is
// never a first start.
func Reload() (*Config, error) {
	configMutex.Lock()
	defer configMutex.Unlock()
	return loadConfigLocked(false)
}

// LoadConfig is Load for a program that has begun, and has nobody to give an
// error to: with a file that can no longer be used it goes on with the settings
// it has read last. So every program begins with Load. Update and SaveConfig
// return the error, and leave such a file alone.
func LoadConfig() *Config {
	configMutex.Lock()
	defer configMutex.Unlock()
	if cfg, err := loadConfigLocked(neverServed()); err == nil {
		return cfg
	}
	if last, ok := lastRead[ConfigFilePath()]; ok {
		return &last
	}
	return DefaultConfig()
}

// lastRead is what each settings file held when it was last understood, guarded
// by configMutex.
var lastRead = map[string]Config{}

// Update changes some settings in the file and keeps every other one as the
// file has it: it reads the file, applies mut and saves, all under the
// configuration lock. A program that started with an older copy of the
// settings must save this way, or it would undo whatever was saved since.
func Update(mut func(*Config)) error {
	configMutex.Lock()
	defer configMutex.Unlock()
	cfg, err := loadConfigLocked(neverServed())
	if err != nil {
		return err
	}
	mut(cfg)
	return saveConfigLocked(cfg)
}

// loadConfigLocked is Load for a caller holding configMutex. first says that a
// missing file is a first start.
func loadConfigLocked(first bool) (*Config, error) {
	cfg, target := DefaultConfig(), ConfigFilePath()
	found, err := readConfigFile(target, cfg)
	if err != nil {
		return nil, err
	}
	switch {
	case found:
		applyLoadedConfig(cfg)
	case first:
		initDefaultUserConfig(cfg, target)
	default:
		return nil, fmt.Errorf("the settings file %s has gone, and CloudVault has been used on this computer: put a copy of the file back. To set CloudVault up anew instead, delete %s; your files stay where they are", target, ServedFoldersPath())
	}
	normalizeLoadedConfig(cfg)
	lastRead[target] = *cfg
	return cfg, nil
}

func applyLoadedConfig(cfg *Config) {
	if cfg.StorageDir == "" || cfg.StorageDir == "./storage" || cfg.StorageDir == "storage" {
		applyDefaultHomeStorage(cfg)
	}
	migrateLoadedHostname(cfg)
}

func applyDefaultHomeStorage(cfg *Config) {
	if home := GetUserHome(); home != "" && home != "/home" {
		cfg.StorageDir = DefaultStorageDir(home)
		cfg.TrashDir = filepath.Join(cfg.StorageDir, ".trash")
	}
}

func migrateLoadedHostname(cfg *Config) {
	fixed, changed := MigrateHostname(cfg.TailscaleHostname)
	if !changed {
		return
	}
	old := cfg.TailscaleHostname
	cfg.TailscaleHostname = fixed
	if old == "" {
		return
	}
	if err := saveConfigLocked(cfg); err != nil {
		logWarn("Tailscale hostname %q changed to %q in memory (could not save: %v)", old, fixed, err)
	} else {
		logWarn("Tailscale hostname %q changed to %q: VaultDrive finds the server by the %q prefix", old, fixed, TailscaleHostnamePrefix)
	}
}

func initDefaultUserConfig(cfg *Config, target string) {
	applyDefaultHomeStorage(cfg)
	if err := saveConfigLocked(cfg); err != nil {
		logWarn("Could not create the config file %s: %v", target, err)
	}
}

func normalizeLoadedConfig(cfg *Config) {
	cfg.HardwareAccel = NormalizeHardwareAccel(cfg.HardwareAccel)
	cfg.UploadWorkers = NormalizeUploadWorkers(cfg.UploadWorkers)
	if cfg.SectionGap != nil {
		clamped := NormalizeSectionGap(*cfg.SectionGap)
		cfg.SectionGap = &clamped
	}
	for _, w := range cfg.NormalizeStorage() {
		logWarn("%s", w)
	}
	if cfg.MasterPassword != "" && !IsPasswordHash(cfg.MasterPassword) {
		if hashed, err := HashPassword(cfg.MasterPassword); err == nil {
			cfg.MasterPassword = hashed
			_ = saveConfigLocked(cfg)
		}
	}
}

// NormalizeHostname turns user input (a suffix, or a full name) into a valid
// hostname that starts with the "cloudvault" prefix.
func NormalizeHostname(input string) (string, error) {
	raw := strings.ToLower(strings.TrimSpace(input))
	if raw == "" || raw == "-" {
		return TailscaleHostnamePrefix, nil
	}

	var b strings.Builder
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-', r == ' ', r == '.', r == '_', r == '\t':
			b.WriteByte('-')
		}
	}
	s := collapseDashes(b.String())

	hadPrefix := false
	if strings.HasPrefix(s, TailscaleHostnamePrefix) {
		s = strings.Trim(s[len(TailscaleHostnamePrefix):], "-")
		hadPrefix = true
	}
	if s == "" {
		if hadPrefix {
			return TailscaleHostnamePrefix, nil
		}
		return "", ErrHostnameEmpty
	}

	full := TailscaleHostnamePrefix + "-" + s
	if len(full) > MaxHostnameLen {
		return "", fmt.Errorf("the name is too long: %q is %d characters, the limit is %d", full, len(full), MaxHostnameLen)
	}
	return full, nil
}

func collapseDashes(s string) string {
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	return strings.Trim(s, "-")
}

// MigrateHostname applies the hostname rule to a stored value: a name
// without the "cloudvault" prefix gets it added ("myserver" ->
// "cloudvault-myserver"); a value with nothing usable becomes "cloudvault".
func MigrateHostname(stored string) (string, bool) {
	if stored == "" {
		return TailscaleHostnamePrefix, true
	}
	fixed, err := NormalizeHostname(stored)
	if err != nil {
		fixed = TailscaleHostnamePrefix
	}
	return fixed, fixed != stored
}

// SaveConfig saves the configuration to ~/.config/couldvault-config.json with thread-safety and atomic rename.
func SaveConfig(cfg *Config) error {
	configMutex.Lock()
	defer configMutex.Unlock()
	if _, err := readConfigFile(ConfigFilePath(), &Config{}); err != nil {
		return err
	}
	return saveConfigLocked(cfg)
}

func saveConfigLocked(cfg *Config) error {
	// Whatever wrote the values, the file never holds one out of range.
	cfg.NormalizeStorage()
	if cfg.MasterPassword != "" && !IsPasswordHash(cfg.MasterPassword) {
		hashed, err := HashPassword(cfg.MasterPassword)
		if err != nil {
			return fmt.Errorf("hashing master password: %w", err)
		}
		cfg.MasterPassword = hashed
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	target := ConfigFilePath()
	return WriteFileAtomic(target, data, 0o600)
}
