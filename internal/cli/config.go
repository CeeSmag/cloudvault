package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
	"cloudvault/internal/rows"
	"cloudvault/internal/system"
)

func cmdConfig(ctx context.Context, args []string, d Deps) int {
	if len(args) == 0 {
		fmt.Fprintln(d.Stderr, "Usage: cloudvault config <path|show|get|set> [...]")
		return ExitUsage
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "path":
		fmt.Fprintln(d.Stdout, d.ConfigPath())
		return ExitOK
	case "show":
		return cmdConfigShow(rest, d)
	case "get":
		return cmdConfigGet(rest, d)
	case "set":
		return cmdConfigSet(ctx, rest, d)
	default:
		fmt.Fprintf(d.Stderr, "Unknown config subcommand %q (expected path, show, get, or set).\n", sub)
		return ExitUsage
	}
}

func redactedConfigMap(cfg *config.Config) map[string]any {
	return map[string]any{
		"master_password":     redactSecret(cfg.MasterPassword),
		"listen_addr":         cfg.ListenAddr,
		"storage_dir":         cfg.StorageDir,
		"trash_dir":           cfg.TrashDir,
		"storage_limit_mb":    cfg.StorageLimitMB,
		"disk_reserve_mb":     cfg.DiskReserveMB,
		"trash_ttl_days":      cfg.TrashTTLDays,
		"debug":               cfg.Debug,
		"tailscale_enabled":   cfg.TailscaleEnabled,
		"tailscale_auth_key":  redactSecret(cfg.TailscaleAuthKey),
		"tailscale_hostname":  cfg.TailscaleHostname,
		"tailscale_https":     cfg.TailscaleHTTPS,
		"ignore_os_junk":      cfg.IgnoreOSJunk,
		"webapp_enabled":      cfg.WebappEnabled,
		"update_check":        cfg.UpdateCheck,
		"hardware_accel":      cfg.HardwareAccel,
		"upload_workers":      cfg.UploadWorkers,
		"upload_workers_mode": config.NormalizeUploadWorkersMode(cfg.UploadWorkersMode),
		"rescan_minutes":      cfg.RescanMinutes,
	}
}

func redactSecret(val string) string {
	if val == "" {
		return "<unset>"
	}
	return "<set>"
}

func cmdConfigShow(args []string, d Deps) int {
	fs := newFlagSet("config show", d.Stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	m := redactedConfigMap(d.LoadConfig())
	if *asJSON {
		return writeJSON(d.Stdout, m)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		fmt.Fprintf(d.Stdout, "%-20s %v\n", k+":", m[k])
	}
	return ExitOK
}

func cmdConfigGet(args []string, d Deps) int {
	if len(args) != 1 {
		fmt.Fprintln(d.Stderr, "Usage: cloudvault config get <key>")
		return ExitUsage
	}
	m := redactedConfigMap(d.LoadConfig())
	v, ok := m[args[0]]
	if !ok {
		fmt.Fprintf(d.Stderr, "Unknown config key %q.\n", args[0])
		return ExitUsage
	}
	fmt.Fprintln(d.Stdout, v)
	return ExitOK
}

func cmdConfigSet(ctx context.Context, args []string, d Deps) int {
	if len(args) != 2 {
		fmt.Fprintln(d.Stderr, "Usage: cloudvault config set <key> <value>")
		return ExitUsage
	}
	key, val := args[0], args[1]
	switch {
	case key == "master_password" && val == "-":
		line, _ := bufio.NewReader(io.LimitReader(d.Stdin, 4096)).ReadString('\n') // what is too short is refused below
		if val = strings.TrimRight(line, "\r\n"); len(val) == 4096 {
			fmt.Fprintln(d.Stderr, "Error: a master password has less than 4096 bytes, and ends with the line.")
			return ExitUsage
		}
	case key == "master_password" || key == "tailscale_auth_key":
		fmt.Fprintf(d.Stderr, "Refusing to accept %s on the command line (visible in shell history and process list). Set it in the interactive dashboard. "+
			"A script can write the master password to: cloudvault config set master_password -\n", key)
		return ExitUsage
	}
	old := d.LoadConfig().TrashDir
	mut, err := buildConfigMutator(key, val)
	if key == "listen_addr" {
		err = d.CheckListen(val)
	}
	if err != nil {
		fmt.Fprintf(d.Stderr, "Error: %s\n", rows.Plain(err.Error()))
		return ExitUsage
	}
	updated := key
	if key == "storage_dir" && val != "" { // as the dashboard does
		updated = "storage_dir and trash_dir"
		_, err = system.UseStorageFolder(val, d.UpdateConfig)
	} else {
		err = d.UpdateConfig(mut)
	}
	if err != nil {
		fmt.Fprintf(d.Stderr, "Error saving config: %v\n", err)
		return ExitError
	}
	next, err := tellServer(ctx, key, d)
	if err != nil {
		fmt.Fprintf(d.Stderr, "Saved %s, but the running server still uses the old value (%s). Run: cloudvault restart\n", key, rows.Plain(err.Error()))
		return ExitError
	}
	fmt.Fprintf(d.Stdout, "Updated %s. %s%s\n", updated, next, system.LeftInTrash(old, d.LoadConfig().TrashDir))
	return ExitOK
}

// tellServer has a running server use the setting that was just saved under key,
// and returns what became of it, as a sentence.
func tellServer(ctx context.Context, key string, d Deps) (string, error) {
	cfg := d.LoadConfig()
	if online, _ := d.ServiceOnline(cfg.ListenAddr); !online && !d.ServiceStatus().Active {
		return "It applies when the server starts.", nil
	}
	var err error
	switch key {
	case "master_password", "listen_addr", "storage_dir", "trash_dir", "rescan_minutes": // read only when it starts
		return "The running server uses it after a restart: cloudvault restart", nil
	case "tailscale_enabled", "tailscale_hostname", "tailscale_https": // a reload leaves the node alone
		_, err = d.LocalAPI.UpdateTailscale(ctx, *cfg, localapi.TailscaleUpdate{
			Enabled: &cfg.TailscaleEnabled, Hostname: &cfg.TailscaleHostname, HTTPS: &cfg.TailscaleHTTPS})
	default:
		_, err = d.ReloadService(ctx)
	}
	return "The running server uses it now.", err
}

func buildConfigMutator(key, val string) (func(*config.Config), error) {
	if mut, ok, err := buildStringMutator(key, val); ok {
		return mut, err
	}
	if mut, ok, err := buildBoolMutator(key, val); ok {
		return mut, err
	}
	if mut, ok, err := buildNumericMutator(key, val); ok {
		return mut, err
	}
	if key == "debug_mode" { // what the manual called it
		return nil, fmt.Errorf("%s is called debug: cloudvault config set debug %s", key, val)
	}
	return nil, fmt.Errorf("unknown config key %q", key)
}

func buildStringMutator(key, val string) (func(*config.Config), bool, error) {
	switch key {
	case "master_password":
		return func(c *config.Config) { c.MasterPassword = val }, true, config.CheckNewPassword(val)
	case "listen_addr":
		return func(c *config.Config) { c.ListenAddr = val }, true, nil
	case "storage_dir":
		return func(c *config.Config) { c.StorageDir = val }, true, nil
	case "trash_dir":
		return func(c *config.Config) { c.TrashDir = val }, true, system.CheckFolder(val)
	case "tailscale_hostname":
		return func(c *config.Config) { c.TailscaleHostname = val }, true, nil
	case "hardware_accel":
		return func(c *config.Config) { c.HardwareAccel = val }, true, nil
	case "upload_workers_mode":
		norm := strings.ToLower(strings.TrimSpace(val))
		if norm != config.UploadWorkersModeAuto && norm != config.UploadWorkersModeManual {
			return nil, true, fmt.Errorf("upload_workers_mode must be %q or %q", config.UploadWorkersModeAuto, config.UploadWorkersModeManual)
		}
		return func(c *config.Config) { c.UploadWorkersMode = norm }, true, nil
	default:
		return nil, false, nil
	}
}

func buildBoolMutator(key, val string) (func(*config.Config), bool, error) {
	switch key {
	case "debug", "ignore_os_junk", "webapp_enabled", "update_check", "tailscale_enabled", "tailscale_https":
		b, err := strconv.ParseBool(val)
		if err != nil {
			return nil, true, fmt.Errorf("%s expects a boolean (true/false): %w", key, err)
		}
		return applyBoolKey(key, b), true, nil
	default:
		return nil, false, nil
	}
}

func applyBoolKey(key string, b bool) func(*config.Config) {
	return func(c *config.Config) {
		switch key {
		case "debug":
			c.Debug = b
		case "ignore_os_junk":
			c.IgnoreOSJunk = b
		case "webapp_enabled":
			c.WebappEnabled = b
		case "update_check":
			c.UpdateCheck = b
		case "tailscale_enabled":
			c.TailscaleEnabled = b
		case "tailscale_https":
			c.TailscaleHTTPS = b
		}
	}
}

func buildNumericMutator(key, val string) (func(*config.Config), bool, error) {
	switch key {
	case "storage_limit_mb":
		n, err := parseNonNegInt64(key, val)
		return func(c *config.Config) { c.StorageLimitMB = n }, true, err
	case "disk_reserve_mb":
		n, err := parseNonNegInt64(key, val)
		return func(c *config.Config) { c.DiskReserveMB = n }, true, err
	case "trash_ttl_days":
		n, err := parseNonNegInt(key, val)
		return func(c *config.Config) { c.TrashTTLDays = n }, true, err
	case "upload_workers":
		n, err := parseNonNegInt(key, val)
		return func(c *config.Config) { c.UploadWorkers, c.UploadWorkersMode = n, config.UploadWorkersModeManual }, true, err
	case "rescan_minutes":
		n, err := parseNonNegInt(key, val)
		return func(c *config.Config) { c.RescanMinutes = n }, true, err
	default:
		return nil, false, nil
	}
}

func parseNonNegInt64(key, val string) (int64, error) {
	n, err := strconv.ParseInt(val, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s must be a non-negative integer", key)
	}
	return n, nil
}

func parseNonNegInt(key, val string) (int, error) {
	n, err := strconv.Atoi(val)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s must be a non-negative integer", key)
	}
	return n, nil
}
