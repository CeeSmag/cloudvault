package system

// The dashboard's settings actions and the facts its settings rows show.
// Every action reads the current config, validates, saves, and applies the
// change: settings the server reads when it starts are applied by restarting
// a running server; the web app switch and the trash days are sent to it live.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
	"cloudvault/internal/media"
	"cloudvault/internal/storage"
)

// Settings runs the dashboard's settings actions. Vault is the meter whose
// last measurement the storage checks use; a nil Vault counts the folder's
// size as unknown.
type Settings struct {
	Vault             *VaultMeter
	API               *localapi.Client
	ExtraCleanupPaths []string
}

func (s Settings) apiClient() *localapi.Client {
	if s.API != nil {
		return s.API
	}
	return localapi.NewClient()
}

// SettingsState is what the settings rows show, derived from the config.
type SettingsState struct {
	ConfigFile string // the config file's path
	Home       string // the user's home folder (paths under it are shown with ~)

	PasswordSet bool
	StorageDir  string // as configured

	StorageLimitMB int64 // 0 is Max Storage
	DiskReserveMB  int64
	TrashDays      int
	Junk           bool
	Webapp         bool
	Debug          bool

	TranscodeAuto bool   // the encoder is chosen automatically
	TranscodeName string // the encoder in use, such as "AMD iGPU"
	TranscodeID   string // the configured mode

	WorkersAuto bool
	Workers     int // the upload workers in use
	Threads     int // this machine's hardware threads

	Vault Vault
	Disk  Disk

	// RoomBytes is how much more CloudVault may store: the free disk space
	// above the reserve, or less when the storage limit is closer. It is -1
	// while the vault was not measured yet.
	RoomBytes int64
}

// ReadSettings derives what the settings rows show from cfg, the vault's last
// measurement and the storage disk.
func (s Settings) ReadSettings(cfg config.Config) SettingsState {
	var vault Vault
	if s.Vault != nil {
		vault = s.Vault.Read(cfg)
	}
	disk := ReadDisk(config.ResolveStorageDir(cfg.StorageDir))
	mode := config.NormalizeHardwareAccel(cfg.HardwareAccel)
	st := SettingsState{
		ConfigFile:     config.ConfigFilePath(),
		Home:           config.GetUserHome(),
		PasswordSet:    cfg.MasterPassword != "",
		StorageDir:     cfg.StorageDir,
		StorageLimitMB: cfg.StorageLimitMB,
		DiskReserveMB:  cfg.DiskReserveMB,
		TrashDays:      cfg.TrashDays(),
		Junk:           cfg.IgnoreOSJunk,
		Webapp:         cfg.WebappEnabled,
		Debug:          cfg.Debug,
		TranscodeAuto:  mode == "auto",
		TranscodeName:  transcodeName(mode),
		TranscodeID:    mode,
		WorkersAuto:    config.NormalizeUploadWorkersMode(cfg.UploadWorkersMode) == config.UploadWorkersModeAuto,
		Workers:        config.NormalizeUploadWorkers(cfg.UploadWorkers),
		Threads:        max(runtime.NumCPU(), 1),
		Vault:          vault,
		Disk:           disk,
		RoomBytes:      -1,
	}
	if vault.Ready && disk.Readable {
		room := disk.FreeBytes - cfg.DiskReserveMB<<20
		if cfg.StorageLimitMB > 0 {
			room = min(room, cfg.StorageLimitMB<<20-vault.UsedBytes())
		}
		st.RoomBytes = max(room, 0)
	}
	return st
}

// space is the free disk space and what the folder holds, for the checks.
func (s Settings) space(cfg config.Config) (config.SpaceFacts, error) {
	disk := ReadDisk(config.ResolveStorageDir(cfg.StorageDir))
	if !disk.Readable {
		return config.SpaceFacts{}, errors.New("the free disk space cannot be read")
	}
	f := config.SpaceFacts{FreeBytes: disk.FreeBytes, UsedBytes: -1}
	if s.Vault != nil {
		f.UsedBytes = s.Vault.Read(cfg).UsedBytes()
	}
	return f, nil
}

// SpaceCheck is the verdict on a typed storage limit or reserve.
type SpaceCheck struct {
	MB        int64 // the value, in MB
	Unchanged bool  // it is the value already saved

	FreeBytes int64 // free disk space
	UsedBytes int64 // what the folder holds, -1 while unknown

	// OutOfRange: the value is outside Min..Max. Fits is false when no value
	// fits at all; Nearest is the allowed value closest to the typed one.
	OutOfRange bool
	Fits       bool
	MinMB      int64
	MaxMB      int64
	NearestMB  int64
	Reason     string // why MaxMB is what it is

	// BelowUsed: a storage limit the folder already exceeds.
	BelowUsed bool
	// LimitSqueezed: with this reserve the disk cannot give the folder its
	// current storage limit (LimitMB); at most LimitMaxMB.
	LimitSqueezed bool
	LimitMB       int64
	LimitMaxMB    int64
}

// CheckStorageLimit parses and checks a typed storage limit against the disk
// as it is now. The error is for a value that cannot be read or checked.
func (s Settings) CheckStorageLimit(value string) (SpaceCheck, error) {
	cfg := loadConfig()
	mb, err := config.ParseSizeMB(value)
	if err != nil {
		return SpaceCheck{}, fmt.Errorf("reading the size: %w", err)
	}
	f, err := s.space(cfg)
	if err != nil {
		return SpaceCheck{}, fmt.Errorf("the limit cannot be checked: %w", err)
	}
	c := SpaceCheck{MB: mb, Unchanged: mb == cfg.StorageLimitMB, FreeBytes: f.FreeBytes, UsedBytes: f.UsedBytes}
	if mb == 0 || c.Unchanged {
		return c, nil
	}
	var re *config.RangeError
	if err := config.CheckStorageLimit(mb, cfg.DiskReserveMB, f); errors.As(err, &re) {
		c.setRange(re)
	} else if err != nil {
		return SpaceCheck{}, fmt.Errorf("checking the limit: %w", err)
	}
	c.BelowUsed = config.LimitBelowUsed(mb, f)
	return c, nil
}

// CheckReserve parses and checks a typed reserve against the disk as it is now.
func (s Settings) CheckReserve(value string) (SpaceCheck, error) {
	cfg := loadConfig()
	mb, err := config.ParseSizeMB(value)
	if err != nil {
		return SpaceCheck{}, fmt.Errorf("reading the size: %w", err)
	}
	f, err := s.space(cfg)
	if err != nil {
		return SpaceCheck{}, fmt.Errorf("the reserve cannot be checked: %w", err)
	}
	c := SpaceCheck{MB: mb, Unchanged: mb == cfg.DiskReserveMB, FreeBytes: f.FreeBytes, UsedBytes: f.UsedBytes}
	if c.Unchanged {
		return c, nil
	}
	var re *config.RangeError
	if err := config.CheckReserve(mb, f); errors.As(err, &re) {
		c.setRange(re)
	} else if err != nil {
		return SpaceCheck{}, fmt.Errorf("checking the reserve: %w", err)
	}
	if limit := cfg.StorageLimitMB; limit > 0 {
		if hi := config.StorageLimitMax(mb, f); limit > hi {
			c.LimitSqueezed, c.LimitMB, c.LimitMaxMB = true, limit, max(hi, 0)
		}
	}
	return c, nil
}

func (c *SpaceCheck) setRange(re *config.RangeError) {
	c.OutOfRange, c.Fits = true, re.Fits()
	c.MinMB, c.MaxMB, c.Reason = re.Min, re.Max, re.Reason
	if c.Fits {
		c.NearestMB = re.Nearest()
	}
}

// StorageLimits are the bounds the storage pop-up explains.
type StorageLimits struct {
	FreeBytes  int64
	UsedBytes  int64 // -1 while unknown
	MinMB      int64
	LimitMaxMB int64 // the largest storage limit the disk allows now
	ReserveMax int64 // the largest reserve, in MB
}

// Limits reports the bounds of the storage settings on the disk as it is now.
func (s Settings) Limits() (StorageLimits, error) {
	cfg := loadConfig()
	f, err := s.space(cfg)
	if err != nil {
		return StorageLimits{}, err
	}
	return StorageLimits{
		FreeBytes:  f.FreeBytes,
		UsedBytes:  f.UsedBytes,
		MinMB:      config.MinStorageMB,
		LimitMaxMB: config.StorageLimitMax(cfg.DiskReserveMB, f),
		ReserveMax: max(f.FreeBytes, 0) >> 20,
	}, nil
}

// updateSettings atomically applies mut to the config file; the error is
// formatted for the dashboard footer.
func updateSettings(mut func(*config.Config)) error {
	if err := config.Update(mut); err != nil {
		return fmt.Errorf("could not save the settings: %w", err)
	}
	return nil
}

// applyByRestart makes a running server use a setting it reads at start: it
// restarts the server (without sudo when it can), and says what happened.
func applyByRestart(cfg config.Config, saved string) (string, error) {
	notApplied := func(err error) error {
		return fmt.Errorf("%s It is saved, but the server did not restart (%w), so it still uses the old value; [8] Restart Server tries again", saved, err)
	}
	// The value is saved, so its restart waits for an action under way. Only
	// then is the server looked for: that action may be starting it.
	unlock, err := lockActions(context.Background(), true)
	if err != nil {
		return "", notApplied(err)
	}
	defer unlock()
	if !serviceOnline(cfg.ListenAddr) {
		return saved + " It applies when the server starts.", nil
	}
	err = selfRestart(cfg)
	if errors.Is(err, errNoSelfRestart) {
		if runPrivilegedQuiet("systemctl", "restart", "cloudvault") != nil {
			return saved + " Restart the server ([8]) so it uses it.", nil
		}
		err = nil
	}
	if err != nil {
		return "", notApplied(err)
	}
	return saved + " The server restarted and uses it now.", nil
}

// SetPassword saves a new master password.
func (Settings) SetPassword(_ context.Context, value string) (string, error) {
	if value == "" {
		return "", errors.New("the password cannot be empty")
	}
	if err := updateSettings(func(c *config.Config) { c.MasterPassword = value }); err != nil {
		return "", err
	}
	return "Master password saved. Restart the service (r) so it uses the new one.", nil
}

// SetStorageFolder saves the storage folder, creating it and its trash.
func (Settings) SetStorageFolder(_ context.Context, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("enter a folder")
	}
	dir := config.ResolveStorageDir(value)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("could not create %s: %w", dir, err)
	}
	trashDir := filepath.Join(dir, ".trash")
	if err := os.MkdirAll(trashDir, 0o755); err != nil {
		return "", fmt.Errorf("could not create the trash folder: %w", err)
	}
	if err := updateSettings(func(c *config.Config) {
		c.StorageDir, c.TrashDir = dir, trashDir
	}); err != nil {
		return "", err
	}
	// The user has seen this folder: it is the right one from now on, also when it is empty.
	if err := (storage.Served{Path: servedFoldersPath()}).Remember(dir); err != nil {
		return "", fmt.Errorf("the storage folder is saved, but the server may refuse it: %w", err)
	}
	return "Storage directory set to " + dir + ". Restart the service (r) to use it.", nil
}

// SetStorageLimit saves a storage limit ("0" is Max Storage) that is in
// range, and restarts a running server to apply it. A limit below what is
// stored is allowed: the dashboard asked first.
func (s Settings) SetStorageLimit(_ context.Context, value string) (string, error) {
	cfg := loadConfig()
	mb, err := config.ParseSizeMB(value)
	if err != nil {
		return "", fmt.Errorf("reading the size: %w", err)
	}
	if mb > 0 {
		f, err := s.space(cfg)
		if err != nil {
			return "", err
		}
		if err := config.CheckStorageLimit(mb, cfg.DiskReserveMB, f); err != nil {
			return "", err
		}
	}
	if err := updateSettings(func(c *config.Config) { c.StorageLimitMB = mb }); err != nil {
		return "", err
	}
	cfg.StorageLimitMB = mb
	msg := fmt.Sprintf("Storage limit set to %s.", config.FormatMB(mb))
	if mb == 0 {
		msg = fmt.Sprintf("Max Storage: the folder may use the free disk space minus the %s reserve.", config.FormatMB(cfg.DiskReserveMB))
	}
	return applyByRestart(cfg, msg)
}

// SetDiskReserve saves the disk space always left free, and restarts a
// running server to apply it.
func (s Settings) SetDiskReserve(_ context.Context, value string) (string, error) {
	cfg := loadConfig()
	mb, err := config.ParseSizeMB(value)
	if err != nil {
		return "", fmt.Errorf("reading the size: %w", err)
	}
	f, err := s.space(cfg)
	if err != nil {
		return "", err
	}
	if err := config.CheckReserve(mb, f); err != nil {
		return "", err
	}
	if err := updateSettings(func(c *config.Config) { c.DiskReserveMB = mb }); err != nil {
		return "", err
	}
	cfg.DiskReserveMB = mb
	return applyByRestart(cfg, fmt.Sprintf("Reserve set to %s of free disk space.", config.FormatMB(mb)))
}

// SetTranscode saves the video encoder ("auto", "cpu" or a device ID), and
// restarts a running server to apply it.
func (Settings) SetTranscode(_ context.Context, value string) (string, error) {
	if !config.IsValidHardwareAccel(value) {
		return "", errors.New("choose auto, cpu, or an available GPU encoder")
	}
	mode := config.NormalizeHardwareAccel(value)
	cfg := loadConfig()
	if mode == config.NormalizeHardwareAccel(cfg.HardwareAccel) {
		return "Video transcoding is already set to " + transcodeLabel(mode) + ".", nil
	}
	if err := updateSettings(func(c *config.Config) { c.HardwareAccel = mode }); err != nil {
		return "", err
	}
	cfg.HardwareAccel = mode
	return applyByRestart(cfg, "Video transcoding set to "+transcodeLabel(mode)+".")
}

// SetJunk turns the junk file filter "on" or "off", and restarts a running
// server to apply it.
func (Settings) SetJunk(_ context.Context, value string) (string, error) {
	on, err := parseOnOff(value)
	if err != nil {
		return "", err
	}
	cfg := loadConfig()
	if on == cfg.IgnoreOSJunk {
		return "The junk file filter is already " + onOff(on) + ".", nil
	}
	if err := updateSettings(func(c *config.Config) { c.IgnoreOSJunk = on }); err != nil {
		return "", err
	}
	cfg.IgnoreOSJunk = on
	msg := "Junk file filter is OFF: junk files are stored and shown like any other file."
	if on {
		msg = "Junk file filter is ON: junk files are hidden and dropped on upload."
	}
	return applyByRestart(cfg, msg)
}

// SetWebapp turns the browser web app "on" or "off". A running server is told
// at once and saves it itself; otherwise the config is saved.
func (s Settings) SetWebapp(ctx context.Context, value string) (string, error) {
	on, err := parseOnOff(value)
	if err != nil {
		return "", err
	}
	cfg := loadConfig()
	if on == cfg.WebappEnabled {
		return "The web app is already " + onOff(on) + ".", nil
	}
	if serviceOnline(cfg.ListenAddr) {
		if err := s.apiClient().SetWebapp(ctx, cfg, on); err != nil {
			return "", fmt.Errorf("could not update the web app setting: %w", err)
		}
	} else if err := updateSettings(func(c *config.Config) { c.WebappEnabled = on }); err != nil {
		return "", err
	}
	if on {
		return "Web app is ON: the web application is available in the browser.", nil
	}
	return "Web app is OFF: the web UI is disabled; the API and VaultDrive keep working.", nil
}

// SetTrashDays saves how many days a deleted file stays in the trash, and tells
// a running server, which uses them from then on without a restart.
func (s Settings) SetTrashDays(ctx context.Context, value string) (string, error) {
	days, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return "", fmt.Errorf("enter a whole number of days, 1 to %d", config.MaxTrashDays)
	}
	if err := config.CheckTrashDays(days); err != nil {
		return "", err
	}
	if err := updateSettings(func(c *config.Config) { c.TrashTTLDays = days }); err != nil {
		return "", err
	}
	saved := fmt.Sprintf("Keep Deleted Files set to %d days.", days)
	err = s.apiClient().SetTrashDays(ctx, loadConfig(), days)
	switch {
	case err == nil:
		return saved + " The server uses it now.", nil
	case errors.Is(err, localapi.ErrServiceDown):
		return saved + " It applies when the server starts.", nil
	case errors.Is(err, localapi.ErrNeedsRestart), errors.Is(err, localapi.ErrStalePassword):
		return saved + " Restart the server ([8]) so it uses it.", nil
	}
	return "", fmt.Errorf("saved, but not in use yet: Enter tries again, or [8] Restart Server. Reason: %w", err)
}

// SetWorkers saves the upload workers: "auto", or a number up to what this
// machine can take, and restarts a running server to apply it.
func (Settings) SetWorkers(_ context.Context, value string) (string, error) {
	cfg := loadConfig()
	profile := Evaluate(cfg.StorageDir)
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "auto" {
		if err := updateSettings(func(c *config.Config) {
			c.UploadWorkersMode = config.UploadWorkersModeAuto
			c.UploadWorkers = profile.OptimalWorkers
		}); err != nil {
			return "", err
		}
		cfg.UploadWorkersMode = config.UploadWorkersModeAuto
		cfg.UploadWorkers = profile.OptimalWorkers
		return applyByRestart(cfg, fmt.Sprintf("Upload workers set to Auto (%d workers evaluated).", profile.OptimalWorkers))
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return "", errors.New("enter a whole number, e.g. 4")
	}
	val, err := config.ValidateUploadWorkers(n, profile.CeilingWorkers)
	if err != nil {
		return "", fmt.Errorf("checking the worker count: %w", err)
	}
	if err := updateSettings(func(c *config.Config) {
		c.UploadWorkersMode = config.UploadWorkersModeManual
		c.UploadWorkers = val
	}); err != nil {
		return "", err
	}
	cfg.UploadWorkersMode = config.UploadWorkersModeManual
	cfg.UploadWorkers = val
	return applyByRestart(cfg, fmt.Sprintf("Upload workers set to %d.", val))
}

// CheckWorkers reports whether a typed worker count is allowed on this
// machine, for the editor to show before saving.
func (Settings) CheckWorkers(value string) error {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	switch {
	case err != nil:
		return errors.New("please enter a valid whole number")
	case n < 1:
		return errors.New("must be at least 1 worker")
	}
	if ceiling := Evaluate(loadConfig().StorageDir).CeilingWorkers; n > ceiling {
		return fmt.Errorf("cannot exceed the evaluator limit of %d on this system", ceiling)
	}
	return nil
}

// Evaluate inspects the CPU, the storage drive and the network for the
// upload worker tuning.
func (Settings) Evaluate() Profile {
	return Evaluate(loadConfig().StorageDir)
}

// EmptyTrash deletes everything in the trash for good. A running server does
// it itself, so it cannot be moving a file into the trash at the same moment;
// without one the files are removed directly.
func (s Settings) EmptyTrash(ctx context.Context) (string, error) {
	cfg := loadConfig()
	before, _ := measureVault(cfg) // unknown counts as not empty
	err := s.apiClient().EmptyTrash(ctx, cfg)
	switch {
	case err == nil:
	case errors.Is(err, localapi.ErrServiceDown):
		if ferr := emptyTrashFiles(cfg); ferr != nil {
			return "", ferr
		}
	default:
		return "", fmt.Errorf("the trash was not emptied: %w", err)
	}
	if s.Vault != nil {
		s.Vault.Invalidate()
	}
	if before.Ready && before.TrashCount == 0 {
		return "The trash was already empty.", nil
	}
	return fmt.Sprintf("Trash emptied: %d items (%s) deleted for good.", before.TrashCount, formatBytes(before.TrashBytes)), nil
}

// ResetAll clears every setting and the Tailscale identity. A running server
// does it itself (and locks until a new password is set); otherwise the files
// are removed directly.
func (s Settings) ResetAll(ctx context.Context) (string, error) {
	cfg := loadConfig()
	err := s.apiClient().ResetAll(ctx, cfg)
	switch {
	case err == nil:
	case errors.Is(err, localapi.ErrServiceDown):
		if err := RemoveSettingsFiles(s.ExtraCleanupPaths...); err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("nothing was reset: %w", err)
	}
	return "All settings were reset.", nil
}

// TranscodeChoice is one encoder the user may pick.
type TranscodeChoice struct {
	ID     string // the config value
	Name   string // "AMD iGPU"
	Detail string
}

// TranscodeChoices lists the encoders available on this machine, CPU always
// among them.
func (Settings) TranscodeChoices() []TranscodeChoice {
	var out []TranscodeChoice
	for _, d := range manualDevices() {
		out = append(out, TranscodeChoice{ID: d.ID, Name: d.Name, Detail: d.Detail})
	}
	return out
}

// detectDevices lists the hardware encoders (a variable so tests decide).
var detectDevices = media.DetectAvailableDevices

// manualDevices is the detected encoders, with CPU added when missing.
func manualDevices() []media.Device {
	devs := detectDevices()
	out := make([]media.Device, 0, len(devs)+1)
	hasCPU := false
	for _, d := range devs {
		hasCPU = hasCPU || d.ID == "cpu"
		out = append(out, d)
	}
	if !hasCPU {
		out = append(out, media.CPUDevice())
	}
	return out
}

// transcodeName is the short name of the encoder a mode uses.
func transcodeName(mode string) string {
	switch mode {
	case "auto":
		return media.ResolveDevice("auto", manualDevices()).Device.Name
	case "cpu":
		return "CPU"
	}
	res := media.ResolveDevice(mode, manualDevices())
	if !res.Fallback {
		return res.Device.Name
	}
	switch mode {
	case "nvidia-dgpu", "nvidia", "nvenc":
		return "Nvidia dGPU"
	case "amd-dgpu":
		return "AMD dGPU"
	case "amd-igpu", "amd":
		return "AMD iGPU"
	case "intel-dgpu":
		return "Intel dGPU"
	case "intel-igpu", "intel", "qsv", "vaapi":
		return "Intel iGPU"
	}
	return res.Device.Name
}

// transcodeLabel is "Auto - AMD iGPU" or "Manual - CPU".
func transcodeLabel(mode string) string {
	if mode == "auto" {
		return "Auto - " + transcodeName(mode)
	}
	return "Manual - " + transcodeName(mode)
}

// parseOnOff reads an on/off setting: on, true, 1, yes or off, false, 0, no.
func parseOnOff(value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "on", "true", "1", "yes":
		return true, nil
	case "off", "false", "0", "no":
		return false, nil
	}
	return false, errors.New("choose on or off")
}

func onOff(on bool) string {
	if on {
		return "ON"
	}
	return "OFF"
}
