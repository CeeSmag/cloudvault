package system

// The dashboard's settings actions and the facts its settings rows show.
// Every action reads the current config, validates, saves, and applies the
// change: settings the server reads when it starts are applied by restarting
// a running server; the web app switch and the trash days are sent to it live.

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
	"cloudvault/internal/media"
	"cloudvault/internal/release"
	"cloudvault/internal/rows"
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
	TranscodeID   string // "auto", or the ID of the encoder in use

	WorkersAuto bool
	Workers     int // the upload workers in use
	Threads     int // this machine's hardware threads
	Machine     Profile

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
		TranscodeID:    transcodeID(mode),
		WorkersAuto:    config.NormalizeUploadWorkersMode(cfg.UploadWorkersMode) == config.UploadWorkersModeAuto,
		Workers:        config.NormalizeUploadWorkers(cfg.UploadWorkers),
		Threads:        max(runtime.NumCPU(), 1),
		Machine:        Evaluate(cfg.StorageDir),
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

// LimitWarning says what it would mean to save value as the storage limit, or as the
// reserve, where the user should hear it first. "" is no reason to ask: a value that
// cannot be saved is refused anyway.
func (st SettingsState) LimitWarning(reserve bool, value string) string {
	mb, err := config.ParseSizeMB(value)
	f := config.SpaceFacts{FreeBytes: st.Disk.FreeBytes, UsedBytes: st.Vault.UsedBytes()}
	limit, most := st.StorageLimitMB, config.StorageLimitMax(mb, f)
	switch {
	case err != nil:
	case !reserve && config.CheckStorageLimit(mb, st.DiskReserveMB, f) == nil && config.LimitBelowUsed(mb, f):
		return fmt.Sprintf("The folder already holds %s, more than %s. Nothing is deleted, but no new file is accepted until you delete files or empty the trash below the limit.",
			formatBytes(f.UsedBytes), config.FormatMB(mb))
	case reserve && config.CheckReserve(mb, f) == nil && limit > most:
		return fmt.Sprintf("With a %s reserve the disk can give the storage folder at most %s, less than its %s limit. The limit is kept, but uploads stop when the disk is down to the reserve.",
			config.FormatMB(mb), config.FormatMB(max(most, 0)), config.FormatMB(limit))
	}
	return ""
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
func applyByRestart(ctx context.Context, cfg config.Config, saved string) (string, error) {
	notApplied := func(err error) error {
		return fmt.Errorf("%s It is saved but not in use yet, as your cloud did not restart: %w. %s tries again", saved, err, rows.Restart)
	}
	// The value is saved, so its restart waits for an action under way. Only
	// then is the server looked for: that action may be starting it.
	unlock, err := lockActions(context.Background(), true)
	if err != nil {
		return "", notApplied(err)
	}
	defer unlock()
	if !serviceOnline(cfg.ListenAddr) {
		return saved + " It is in use from the next start.", nil
	}
	switch err := restartServer(ctx, cfg, DetectServiceScope(), runPrivilegedQuiet); {
	case errors.Is(err, errNotBack):
		return "", fmt.Errorf("%s It is saved. %w", saved, err)
	case err != nil:
		return "", notApplied(err)
	}
	return saved + " Your cloud has restarted and uses it.", nil
}

// SetPassword saves a new master password.
func (Settings) SetPassword(_ context.Context, value string) (string, error) {
	if err := config.CheckNewPassword(value); err != nil {
		return "", err
	}
	if err := updateSettings(func(c *config.Config) { c.MasterPassword = value }); err != nil {
		return "", err
	}
	return "Saved. It is in use after a restart: " + rows.Restart + ".", nil
}

// SetStorageFolder saves the storage folder, creating it and its trash.
func (Settings) SetStorageFolder(_ context.Context, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("enter a folder")
	}
	old := loadConfig().TrashDir
	dir, err := UseStorageFolder(value, config.Update)
	if err != nil {
		return "", err
	}
	return "Saved: " + dir + ". It is in use after a restart: " + rows.Restart + "." + LeftInTrash(old, loadConfig().TrashDir), nil
}

// SetStorageLimit saves a storage limit ("0" is Max Storage) that is in
// range, and restarts a running server to apply it. A limit below what is
// stored is allowed: the dashboard asked first.
func (s Settings) SetStorageLimit(ctx context.Context, value string) (string, error) {
	cfg := loadConfig()
	mb, err := config.ParseSizeMB(value)
	if err != nil {
		return "", fmt.Errorf("reading the size: %w", err)
	}
	if mb == cfg.StorageLimitMB {
		return "Nothing has changed: that is the limit already.", nil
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
		msg = fmt.Sprintf("No limit: your files may fill the disk, but for %s.", config.FormatMB(cfg.DiskReserveMB))
	}
	return applyByRestart(ctx, cfg, msg)
}

// SetDiskReserve saves the disk space always left free, and restarts a
// running server to apply it.
func (s Settings) SetDiskReserve(ctx context.Context, value string) (string, error) {
	cfg := loadConfig()
	mb, err := config.ParseSizeMB(value)
	if err != nil {
		return "", fmt.Errorf("reading the size: %w", err)
	}
	if mb == cfg.DiskReserveMB {
		return "Nothing has changed: that much stays free already.", nil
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
	return applyByRestart(ctx, cfg, fmt.Sprintf("%s of the disk always stay free.", config.FormatMB(mb)))
}

// SetTranscode saves the video encoder ("auto", "cpu" or a device ID), and
// restarts a running server to apply it.
func (Settings) SetTranscode(ctx context.Context, value string) (string, error) {
	if !config.IsValidHardwareAccel(value) {
		return "", errors.New("choose auto, cpu, or an available GPU encoder")
	}
	mode := config.NormalizeHardwareAccel(value)
	cfg := loadConfig()
	if mode == config.NormalizeHardwareAccel(cfg.HardwareAccel) {
		return "Nothing has changed: " + transcodeName(mode) + " converts the videos already.", nil
	}
	if err := updateSettings(func(c *config.Config) { c.HardwareAccel = mode }); err != nil {
		return "", err
	}
	cfg.HardwareAccel = mode
	return applyByRestart(ctx, cfg, transcodeName(mode)+" converts the videos.")
}

// SetJunk turns the junk file filter "on" or "off", and restarts a running
// server to apply it.
func (Settings) SetJunk(ctx context.Context, value string) (string, error) {
	on, err := parseOnOff(value)
	if err != nil {
		return "", err
	}
	cfg := loadConfig()
	if on == cfg.IgnoreOSJunk {
		return "Nothing has changed: it is " + onOff(on) + " already.", nil
	}
	if err := updateSettings(func(c *config.Config) { c.IgnoreOSJunk = on }); err != nil {
		return "", err
	}
	cfg.IgnoreOSJunk = on
	msg := "Off: junk files are kept and shown like any other file."
	if on {
		msg = "On: junk files are hidden, and left out when they are uploaded."
	}
	return applyByRestart(ctx, cfg, msg)
}

// SetWebapp turns the browser web app "on" or "off", and tells a running server,
// also one that still answers on an older address.
func (s Settings) SetWebapp(ctx context.Context, value string) (string, error) {
	on, err := parseOnOff(value)
	if err != nil {
		return "", err
	}
	cfg := loadConfig()
	if on == cfg.WebappEnabled {
		return "Nothing has changed: it is " + onOff(on) + " already.", nil
	}
	if err := updateSettings(func(c *config.Config) { c.WebappEnabled = on }); err != nil {
		return "", err
	}
	switch err := s.apiClient().SetWebapp(ctx, cfg, on); {
	case errors.Is(err, localapi.ErrServiceDown) && serviceStatus().Active, errors.Is(err, localapi.ErrStalePassword):
		return "Saved. It is in use after a restart: " + rows.Restart + ".", nil
	case err != nil && !errors.Is(err, localapi.ErrServiceDown):
		return "", fmt.Errorf("saved, but not in use yet: %w. %s helps", err, rows.Restart)
	}
	if on {
		return "On: any browser can open your cloud, with the password.", nil
	}
	return "Off: browsers find nothing. VaultDrive goes on working.", nil
}

// InstallWebapp fetches the web app that goes with this CloudVault, and lets browsers in.
func (s Settings) InstallWebapp(ctx context.Context) (string, error) {
	const installed = "The web app is installed."
	if err := release.InstallWeb(ctx, TaskOutput(ctx)); err != nil {
		return "", err
	}
	if loadConfig().WebappEnabled {
		return installed, nil
	}
	on, err := s.SetWebapp(ctx, "on")
	return installed + " " + on, err
}

// RemoveWebapp removes the web app, and switches browsers off: they would find nothing.
func (s Settings) RemoveWebapp(ctx context.Context) (string, error) {
	if err := release.RemoveWeb(ctx); err != nil {
		return "", err
	}
	if _, err := s.SetWebapp(ctx, "off"); err != nil {
		return "", err
	}
	return "The web app is removed, and browsers are switched off. VaultDrive goes on working.", nil
}

// SetUpdateCheck switches the daily look for a new version "on" or "off".
func (Settings) SetUpdateCheck(_ context.Context, value string) (string, error) {
	on, err := parseOnOff(value)
	if err != nil {
		return "", err
	}
	if err := updateSettings(func(c *config.Config) { c.UpdateCheck = on }); err != nil {
		return "", err
	}
	if on {
		return "On: your cloud looks once a day, and tells you when there is a new version.", nil
	}
	return "Off: nobody looks, and you are told nothing. " + rows.Update + " looks when you open it.", nil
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
		return saved + " It is in use now.", nil
	case errors.Is(err, localapi.ErrServiceDown) && !serviceStatus().Active:
		return saved + " It is in use from the next start.", nil
	case errors.Is(err, localapi.ErrServiceDown), errors.Is(err, localapi.ErrNeedsRestart), errors.Is(err, localapi.ErrStalePassword):
		return saved + " It is in use after a restart: " + rows.Restart + ".", nil
	}
	return "", fmt.Errorf("saved, but not in use yet: Enter tries again, or %s. Reason: %w", rows.Restart, err)
}

// SetWorkers saves the upload workers: "auto", or a number up to what this
// machine can take, and restarts a running server to apply it.
func (Settings) SetWorkers(ctx context.Context, value string) (string, error) {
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
		return applyByRestart(ctx, cfg, fmt.Sprintf("Files at Once is automatic: %d now.", profile.OptimalWorkers))
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return "", errors.New("enter a whole number, such as 4")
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
	return applyByRestart(ctx, cfg, fmt.Sprintf("Files at Once set to %d.", val))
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

// transcodeID is the ID that TranscodeChoices has for the encoder a mode uses: an
// older name such as "vaapi" becomes that of the device.
func transcodeID(mode string) string {
	if res := media.ResolveDevice(mode, manualDevices()); mode != "auto" && !res.Fallback {
		return res.Device.ID
	}
	return mode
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
		return "on"
	}
	return "off"
}
