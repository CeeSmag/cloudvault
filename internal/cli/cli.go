// Package cli implements CloudVault's non-interactive operational subcommand
// interface (status, service control, doctor, logs, tailscale, config,
// completions, install, version, help). Running `cloudvault` with no
// subcommand continues to launch the interactive TUI dashboard.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/install"
	"cloudvault/internal/rows"
	"cloudvault/internal/system"
)

// Standard POSIX exit codes returned by Run.
const (
	ExitOK    = 0
	ExitError = 1
	ExitUsage = 2
)

// LocalClient is the subset of localapi.Client used by CLI subcommands.
type LocalClient interface {
	GetSettings(ctx context.Context, cfg config.Config) (localapi.SettingsSnapshot, error)
	GetTailscale(ctx context.Context, cfg config.Config) (localapi.TailscaleStatus, error)
	UpdateTailscale(ctx context.Context, cfg config.Config, req localapi.TailscaleUpdate) (localapi.TailscaleUpdateResponse, error)
	GetDebugReport(ctx context.Context, cfg config.Config, dst any) error
	GetLogs(ctx context.Context, cfg config.Config, query string, dst any) error
}

// Deps holds injectable I/O and system adapters so every CLI subcommand can be
// tested deterministically without touching the real host.
type Deps struct {
	Stdin            io.Reader
	Stdout           io.Writer
	Stderr           io.Writer
	LoadConfig       func() *config.Config
	CheckConfig      func() error // the settings file cannot be used
	UpdateConfig     func(func(*config.Config)) error
	ConfigPath       func() string
	LocalAPI         LocalClient
	ServiceStatus    func() system.ServiceStatus
	ServiceOnline    func(addr string) (bool, string)
	CheckStorage     func(cfg config.Config) error // the folder with the files is gone
	CheckListen      func(addr string) error       // the server could not listen there
	DetectScope      func() system.ServiceScope
	StartService     func(ctx context.Context, scope system.ServiceScope) (string, error)
	StopService      func(ctx context.Context, scope system.ServiceScope) (string, error)
	RestartService   func(ctx context.Context, scope system.ServiceScope) (string, error)
	ReloadService    func(ctx context.Context) (string, error)
	InstallService   func(scope system.ServiceScope, cfg config.Config, out io.Writer) error
	UninstallService func(scope system.ServiceScope, out io.Writer) error
	SetBootEnabled   func(scope system.ServiceScope, enabled bool) (string, error)
	RenderUnit       func(scope system.ServiceScope) (string, error)
	RunDoctorOffline func(cfg *config.Config) diag.DoctorReport
	RunJournalctl    func(ctx context.Context, scope system.ServiceScope, limit int, follow bool, out, errOut io.Writer) error
	InstallBinary    func(scope system.ServiceScope, noPrompt bool, in io.Reader, out io.Writer) error
}

// DefaultDeps returns production CLI dependencies wired to the local machine.
func DefaultDeps() Deps {
	svc := system.Service{Wait: true}
	return Deps{
		Stdin:            os.Stdin,
		Stdout:           os.Stdout,
		Stderr:           os.Stderr,
		LoadConfig:       config.LoadConfig,
		CheckConfig:      func() error { _, err := config.Load(); return err },
		UpdateConfig:     config.Update,
		ConfigPath:       config.ConfigFilePath,
		LocalAPI:         localapi.NewClient(),
		ServiceStatus:    system.CloudVaultServiceStatus,
		ServiceOnline:    system.CloudVaultOnline,
		CheckStorage:     system.CheckStorageFolder,
		CheckListen:      system.CheckListenAddr,
		DetectScope:      system.DetectServiceScope,
		StartService:     svc.StartWithScope,
		StopService:      svc.StopWithScope,
		RestartService:   svc.RestartWithScope,
		ReloadService:    svc.Reload,
		InstallService:   defaultInstallService,
		UninstallService: defaultUninstallService,
		SetBootEnabled:   system.SetBootEnabled,
		RenderUnit:       system.RenderUnitForScope,
		RunDoctorOffline: func(cfg *config.Config) diag.DoctorReport { return diag.RunCloudVaultDoctor(cfg, storageFolder{cfg}) },
		RunJournalctl:    defaultRunJournalctl,
		InstallBinary:    defaultInstallBinary,
	}
}

func defaultInstallService(scope system.ServiceScope, cfg config.Config, out io.Writer) error {
	if scope == system.ScopeUser {
		return system.InstallUserService(cfg, out)
	}
	return system.InstallService(cfg, out)
}

func defaultUninstallService(scope system.ServiceScope, out io.Writer) error {
	if scope == system.ScopeUser {
		if err := system.UninstallUserService(); err != nil {
			return err
		}
		fmt.Fprintln(out, "CloudVault user service uninstalled.")
		return nil
	}
	return system.UninstallSystemService(out)
}

func defaultRunJournalctl(ctx context.Context, scope system.ServiceScope, limit int, follow bool, out, errOut io.Writer) error {
	args := make([]string, 0, 8)
	if scope == system.ScopeUser {
		args = append(args, "--user")
	}
	args = append(args, "-u", "cloudvault", "-n", strconv.Itoa(limit))
	if follow {
		args = append(args, "-f")
	} else {
		args = append(args, "--no-pager")
	}
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	cmd.Stdout = out
	cmd.Stderr = errOut
	return cmd.Run()
}

func defaultInstallBinary(scope system.ServiceScope, noPrompt bool, in io.Reader, out io.Writer) error {
	if !noPrompt && scope == "" {
		install.CheckAndPrompt(install.Options{Force: true, In: in, Out: out})
		return nil
	}
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locating executable: %w", err)
	}
	exePath, err = filepath.Abs(exePath)
	if err != nil {
		return err
	}
	_, gitErr := os.Stat(filepath.Join(filepath.Dir(exePath), ".git"))
	isGit := gitErr == nil

	if scope == system.ScopeSystem {
		if !install.ToSystemWide(exePath, "/usr/local/bin/cloudvault", isGit, out) {
			return errors.New("system-wide installation failed")
		}
		fmt.Fprintln(out, "Installed CloudVault system-wide to /usr/local/bin/cloudvault.")
		return nil
	}
	home := config.GetUserHome()
	target := filepath.Join(home, ".local", "bin", "cloudvault")
	if !install.ToUserLocal(exePath, target, isGit, out) {
		return errors.New("user-local installation failed")
	}
	fmt.Fprintf(out, "Installed CloudVault to %s.\n", target)
	return nil
}

type commandSpec struct {
	name    string
	summary string
	usage   string
	run     func(ctx context.Context, args []string, d Deps) int
}

func commandSpecs() []commandSpec {
	return []commandSpec{
		{name: "status", summary: "Show service, endpoint, storage, and Tailscale status", usage: "cloudvault status [--json]", run: cmdStatus},
		{name: "start", summary: "Start the CloudVault systemd service", usage: "cloudvault start [--user|--system]", run: cmdStart},
		{name: "stop", summary: "Stop the CloudVault systemd service", usage: "cloudvault stop [--user|--system]", run: cmdStop},
		{name: "restart", summary: "Restart the CloudVault systemd service", usage: "cloudvault restart [--user|--system]", run: cmdRestart},
		{name: "reload", summary: "Live-reload config via SIGHUP without dropping connections", usage: "cloudvault reload", run: cmdReload},
		{name: "service", summary: "Manage systemd service unit (install|uninstall|boot|unit)", usage: "cloudvault service <install|uninstall|boot|unit> [--user|--system]", run: cmdService},
		{name: "doctor", summary: "Run storage, FFmpeg, hardware, and runtime diagnostics", usage: "cloudvault doctor [--json]", run: cmdDoctor},
		{name: "logs", summary: "Inspect recent server logs or follow journald", usage: "cloudvault logs [-n N] [--level LVL] [--category CAT] [-f] [--json]", run: cmdLogs},
		{name: "tailscale", summary: "Inspect or control embedded Tailscale remote access", usage: "cloudvault tailscale <status|url|enable|disable|https>", run: cmdTailscale},
		{name: "config", summary: "Inspect or update saved CloudVault configuration", usage: "cloudvault config <path|show|get|set> [...]", run: cmdConfig},
		{name: "completion", summary: "Print shell completion script (bash|zsh|fish)", usage: "cloudvault completion <bash|zsh|fish>", run: cmdCompletion},
		{name: "install", summary: "Install binary, man page, icon, and shell completions", usage: "cloudvault install [--user|--system] [--no-prompt]", run: cmdInstall},
		{name: "version", summary: "Print version and commit information", usage: "cloudvault version [--json]", run: cmdVersion},
		{name: "help", summary: "Show command help", usage: "cloudvault help [command]", run: cmdHelp},
	}
}

// IsSubcommand reports whether arg matches a registered CLI subcommand.
func IsSubcommand(arg string) bool {
	if arg == "" || strings.HasPrefix(arg, "-") {
		return false
	}
	for _, c := range commandSpecs() {
		if c.name == arg {
			return true
		}
	}
	return false
}

// Run dispatches args (starting with the subcommand name) and returns a POSIX
// exit code (0 = OK, 1 = runtime error, 2 = usage error).
func Run(ctx context.Context, args []string, d Deps) int {
	d = fillDefaults(d)
	if len(args) == 0 {
		printGlobalHelp(d.Stdout)
		return ExitOK
	}
	name := args[0]
	for _, c := range commandSpecs() {
		if c.name != name {
			continue
		}
		if needsSettings(args) {
			if err := d.CheckConfig(); err != nil {
				fmt.Fprintf(d.Stderr, "Error: %v.\n", err)
				return ExitError
			}
		}
		return c.run(ctx, args[1:], d)
	}
	fmt.Fprintf(d.Stderr, "Unknown command %q. Run 'cloudvault help' for usage.\n", name)
	return ExitUsage
}

// report prints how an action ended, for somebody who is not in the dashboard, and
// returns the exit code.
func report(d Deps, message string, err error) int {
	if err != nil {
		fmt.Fprintf(d.Stderr, "Error: %s\n", rows.Plain(err.Error()))
		return ExitError
	}
	fmt.Fprintln(d.Stdout, rows.Plain(message))
	return ExitOK
}

// needsSettings reports whether a command goes by the saved settings. The others
// work with a damaged file as well: a server can be stopped and removed.
func needsSettings(args []string) bool {
	switch args[0] {
	case "stop", "completion", "version", "help":
		return false
	case "config", "service":
		return len(args) > 1 && args[1] != "path" && args[1] != "uninstall"
	}
	return true
}

func fillDefaults(d Deps) Deps {
	if d.CheckConfig == nil {
		d.CheckConfig = func() error { return nil }
	}
	if d.Stdin == nil {
		d.Stdin = os.Stdin
	}
	if d.Stdout == nil {
		d.Stdout = os.Stdout
	}
	if d.Stderr == nil {
		d.Stderr = os.Stderr
	}
	return d
}

func cmdHelp(_ context.Context, args []string, d Deps) int {
	if len(args) == 0 {
		printGlobalHelp(d.Stdout)
		return ExitOK
	}
	target := args[0]
	if target == "serve" {
		fmt.Fprintln(d.Stdout, "Usage: cloudvault serve [--addr ADDR] [--dir DIR] [--password PW] [--debug]")
		fmt.Fprintln(d.Stdout, "\nRun CloudVault directly in headless/daemon server mode (alias for --server).")
		return ExitOK
	}
	for _, c := range commandSpecs() {
		if c.name == target {
			fmt.Fprintf(d.Stdout, "Usage: %s\n\n%s\n", c.usage, c.summary)
			return ExitOK
		}
	}
	fmt.Fprintf(d.Stderr, "Unknown command %q.\n", target)
	return ExitUsage
}

func printGlobalHelp(w io.Writer) {
	fmt.Fprintln(w, "CloudVault — Self-hosted private cloud storage & media server")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  cloudvault                   Open the interactive terminal dashboard")
	fmt.Fprintln(w, "  cloudvault serve [flags]     Run the server in headless/daemon mode")
	fmt.Fprintln(w, "  cloudvault <command> [args]  Run an operational CLI command")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Commands:")
	for _, c := range commandSpecs() {
		fmt.Fprintf(w, "  %-12s %s\n", c.name, c.summary)
	}
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "See 'man cloudvault' or 'cloudvault help <command>' for details.")
}

func newFlagSet(name string, errOut io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(errOut)
	return fs
}

func writeJSON(w io.Writer, v any) int {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return ExitError
	}
	return ExitOK
}
