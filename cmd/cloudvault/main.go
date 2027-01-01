package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"

	"cloudvault/internal/auth"
	"cloudvault/internal/cli"
	"cloudvault/internal/config"
	"cloudvault/internal/dashboard"
	"cloudvault/internal/dashboard/addons"
	dashstore "cloudvault/internal/dashboard/store"
	"cloudvault/internal/diag"
	"cloudvault/internal/system"
	"cloudvault/internal/tailscale"
	"cloudvault/internal/tray"
)

// cliOptions holds parsed command-line flags without package-level mutable state.
type cliOptions struct {
	masterPassword    string
	listenAddr        string
	rootDir           string
	trashDirPath      string
	storageLimitArg   string
	diskReserveArg    string
	forceDashboard    bool
	forceServer       bool
	forceDebug        bool
	forceLiveLogs     bool
	forceInstall      bool
	forceTray         bool
	showVersion       bool
	flagIgnoreOSJunk  bool
	flagWebapp        bool
	ignoreOSJunkGiven bool
	webappGiven       bool
}

func main() {
	config.WarnLogger = func(format string, args ...any) {
		diag.LogWarn("CONFIG", format, args...)
	}
	system.DebugLog = func(format string, args ...any) {
		if diag.IsVerboseDebug() {
			diag.LogDebug("SYSTEM", format, args...)
		}
	}

	serveSubcommand := false
	if len(os.Args) > 1 {
		switch {
		case os.Args[1] == "serve":
			serveSubcommand = true
			os.Args = append([]string{os.Args[0]}, os.Args[2:]...)
		case cli.IsSubcommand(os.Args[1]):
			os.Exit(cli.Run(context.Background(), os.Args[1:], cli.DefaultDeps()))
		}
	}

	opts := parseFlags()
	if serveSubcommand {
		opts.forceServer = true
	}

	if opts.showVersion {
		fmt.Printf("cloudvault %s (%s)\n", config.Version, config.Commit)
		return
	}

	if code := run(opts, os.Stderr); code != 0 {
		os.Exit(code)
	}
}

// geteuid is a variable for tests.
var geteuid = os.Geteuid

// run does what opts ask for and returns the exit code. Nothing begins with a
// settings file that cannot be used.
func run(opts cliOptions, errOut io.Writer) int {
	if opts.forceServer && system.UndoFailedUpdate(system.CurrentExecutable()) {
		fmt.Fprintf(errOut, "CloudVault %s did not start the last time, so the version before it is back, and starts now.\n", config.Version)
		// It is this process, for systemd too. "serve" is --server, and has been taken out of os.Args.
		err := syscall.Exec(system.InstalledBinaryPath(), append([]string{os.Args[0], "--server"}, os.Args[1:]...), os.Environ())
		fmt.Fprintf(errOut, "Error: %v.\n", err)
		return 1
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(errOut, "Error: %v.\n", err)
		return 1
	}

	if opts.forceTray {
		runTrayMode(cfg)
		return 0
	}
	if opts.forceInstall {
		if err := system.InstallCommand(system.ScopeUser, os.Stdout); err != nil {
			fmt.Fprintf(errOut, "Error: %v.\n", err)
			return 1
		}
		return 0
	}

	flagPasswordProvided, err := applyFlagOverrides(cfg, opts)
	if err != nil {
		fmt.Fprintf(errOut, "%v\n", err)
		return 2
	}

	if opts.forceDashboard || (!opts.forceServer && !flagPasswordProvided) {
		if geteuid() == 0 && os.Getenv("SUDO_USER") != "" { // its settings would be in the home of root
			fmt.Fprintln(errOut, "Start CloudVault without sudo: it asks for the password of this computer itself when it needs it.")
			return 1
		}
		runDashboardMode(opts, cfg)
		return 0
	}

	if cfg.MasterPassword == "" {
		fmt.Fprintln(errOut, "Error: Master password is required.")
		fmt.Fprintln(errOut, "Run './cloudvault' in an interactive terminal to configure it, or pass --password <PASSWORD>.")
		return 1
	}

	return runServer(cfg)
}

func parseFlags() cliOptions {
	var (
		masterPassword   string
		listenAddr       string
		rootDir          string
		trashDirPath     string
		storageLimitArg  string
		diskReserveArg   string
		forceDashboard   bool
		forceServer      bool
		forceDebug       bool
		forceLiveLogs    bool
		forceInstall     bool
		noInstall        bool
		forceTray        bool
		showVersion      bool
		flagIgnoreOSJunk bool
		flagWebapp       bool
	)

	flag.StringVar(&masterPassword, "password", "", "Master password for web access")
	flag.StringVar(&listenAddr, "addr", "", "Network address and listening port")
	flag.StringVar(&rootDir, "dir", "", "Root directory path where files are hosted")
	flag.StringVar(&trashDirPath, "trash-dir", "", "Trash directory path (default: <dir>/.trash)")
	// Older service units and scripts may still pass a flag that no longer
	// does anything; accepting and ignoring it keeps them starting.
	retiredFlags := []string{"max-upload"}
	for _, name := range retiredFlags {
		flag.String(name, "", "")
	}
	flag.StringVar(&storageLimitArg, "storage-limit", "", "Most the storage folder may hold, e.g. 20GB or 500MB (0 = no limit: the free disk space minus the reserve; at least 500MB otherwise)")
	flag.StringVar(&diskReserveArg, "disk-reserve", "", "Free disk space that is never used, e.g. 1GB (at least 500MB)")
	flag.BoolVar(&forceDashboard, "dashboard", false, "Open interactive terminal dashboard")
	flag.BoolVar(&forceServer, "server", false, "Run server directly in headless/daemon mode")
	flag.BoolVar(&forceDebug, "debug", false, "Enable verbose debug and diagnostic logging (opens live logs directly in dashboard mode)")
	flag.BoolVar(&forceLiveLogs, "livedebug", false, "Open interactive dashboard directly into live debug logs")
	flag.BoolVar(&forceLiveLogs, "live-debug", false, "Open interactive dashboard directly into live debug logs")
	flag.BoolVar(&forceLiveLogs, "live-logs", false, "Open interactive dashboard directly into live debug logs")
	flag.BoolVar(&forceLiveLogs, "logs", false, "Open interactive dashboard directly into live debug logs")
	flag.BoolVar(&forceInstall, "install", false, "Install or update the command cloudvault, as cloudvault install does")
	flag.BoolVar(&noInstall, "no-install", false, "Kept for scripts: nothing is installed without a question any more")
	flag.BoolVar(&forceTray, "tray", false, "Show the server status icon in the desktop system tray")
	flag.BoolVar(&showVersion, "version", false, "Print version and commit and exit")
	flag.BoolVar(&flagIgnoreOSJunk, "ignore-os-junk", true, "Hide OS metadata junk files like Thumbs.db and .DS_Store and drop them on upload for this run (--ignore-os-junk=false turns it off); without the flag the saved setting is used, on by default")
	flag.BoolVar(&flagWebapp, "webapp", true, "Enable or disable web application UI (--webapp=false turns it off); without the flag the saved setting is used, on by default")
	flag.Parse()

	var ignoreOSJunkGiven, webappGiven bool
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "ignore-os-junk" {
			ignoreOSJunkGiven = true
		}
		if f.Name == "webapp" {
			webappGiven = true
		}
		if slices.Contains(retiredFlags, f.Name) {
			log.Printf("Warning: --%s is no longer used and is ignored", f.Name)
		}
	})

	if forceLiveLogs {
		forceDebug = true
	}
	return cliOptions{
		masterPassword:    masterPassword,
		listenAddr:        listenAddr,
		rootDir:           rootDir,
		trashDirPath:      trashDirPath,
		storageLimitArg:   storageLimitArg,
		diskReserveArg:    diskReserveArg,
		forceDashboard:    forceDashboard,
		forceServer:       forceServer,
		forceDebug:        forceDebug,
		forceLiveLogs:     forceLiveLogs,
		forceInstall:      forceInstall,
		forceTray:         forceTray,
		showVersion:       showVersion,
		flagIgnoreOSJunk:  flagIgnoreOSJunk,
		flagWebapp:        flagWebapp,
		ignoreOSJunkGiven: ignoreOSJunkGiven,
		webappGiven:       webappGiven,
	}
}

// storedPasswordForFlag returns the master password value the server keeps
// for a --password flag (empty: no flag). A flag that matches the saved
// password keeps the saved hash: session tokens are signed with the stored
// value, and a fresh salt on every start would make the dashboard's tokens
// (signed with the saved hash) fail and sign everyone out on each restart.
func storedPasswordForFlag(flagPassword, saved string) (string, error) {
	if flagPassword == "" || config.VerifyPassword(flagPassword, saved) {
		return saved, nil
	}
	hashed, err := config.HashPassword(flagPassword)
	if err != nil {
		return "", fmt.Errorf("--password: %w", err)
	}
	return hashed, nil
}

// applyFolderFlags puts --dir and --trash-dir over the saved folders. Another folder has
// its own trash, unless one is given.
func applyFolderFlags(cfg *config.Config, opts cliOptions) {
	saved := cfg.TrashDir
	if opts.rootDir != "" && config.ResolveStorageDir(opts.rootDir) != config.ResolveStorageDir(cfg.StorageDir) {
		cfg.StorageDir, cfg.TrashDir = opts.rootDir, filepath.Join(opts.rootDir, ".trash")
	}
	if opts.trashDirPath != "" {
		cfg.TrashDir = opts.trashDirPath
	}
	if left := system.LeftInTrash(saved, cfg.TrashDir); left != "" {
		log.Printf("Warning:%s Use --trash-dir to go on with it.", left)
	}
}

func applyFlagOverrides(cfg *config.Config, opts cliOptions) (bool, error) {
	flagPasswordProvided := opts.masterPassword != ""
	var err error
	cfg.MasterPassword, err = storedPasswordForFlag(opts.masterPassword, cfg.MasterPassword)
	if err != nil {
		return false, err
	}
	if opts.listenAddr != "" {
		cfg.ListenAddr = opts.listenAddr
	}
	if err := cmp.Or(system.CheckFolder(opts.rootDir), system.CheckFolder(opts.trashDirPath)); err != nil {
		return false, err
	}
	applyFolderFlags(cfg, opts)
	if opts.storageLimitArg != "" {
		mb, err := config.ParseSizeMB(opts.storageLimitArg)
		if err != nil {
			return false, fmt.Errorf("--storage-limit: %w", err)
		}
		cfg.StorageLimitMB = mb
	}
	if opts.diskReserveArg != "" {
		mb, err := config.ParseSizeMB(opts.diskReserveArg)
		if err != nil {
			return false, fmt.Errorf("--disk-reserve: %w", err)
		}
		cfg.DiskReserveMB = mb
	}
	for _, w := range cfg.NormalizeStorage() {
		log.Printf("Warning: %s", w)
	}
	if opts.forceDebug {
		cfg.Debug = true
	}
	if opts.forceDebug || cfg.Debug {
		diag.SetVerboseDebug(true)
	}
	if opts.ignoreOSJunkGiven {
		cfg.IgnoreOSJunk = opts.flagIgnoreOSJunk
	}
	if opts.webappGiven {
		cfg.WebappEnabled = opts.flagWebapp
	}
	return flagPasswordProvided, nil
}

func runTrayMode(cfg *config.Config) {
	tray.Run(tray.Callbacks{
		CheckStatus: func() (bool, error) {
			online, _ := system.CloudVaultOnline(cfg.ListenAddr)
			return online, nil
		},
		LaunchDash: func() {
			if err := tray.OpenDashboardInTerminal(); err != nil {
				diag.LogWarn("TRAY", "Could not open dashboard terminal: %v", err)
			}
		},
		LaunchWeb: func() {
			if cfg.WebappEnabled {
				if err := system.OpenBrowser(config.LocalWebURL(cfg.ListenAddr)); err != nil {
					diag.LogWarn("TRAY", "Could not open web app in browser: %v", err)
				}
			}
		},
		LogDebug: func(format string, args ...any) {
			if diag.IsVerboseDebug() {
				diag.LogDebug("TRAY", format, args...)
			}
		},
		NewVersion: func() string { return system.ReadUpdate(*config.LoadConfig()).Told() },
	})
}

// startView is what the dashboard opens with: the live log when it was asked for, and on a
// new computer the window that sets it up.
func startView(opts cliOptions, fresh bool) []string {
	switch {
	case opts.forceDebug || opts.forceLiveLogs:
		return []string{"diagnostics", "logs"}
	case fresh:
		return []string{"setup"}
	}
	return nil
}

func runDashboardMode(opts cliOptions, cfg *config.Config) {
	fresh := system.NotSetUp(*cfg)
	if !fresh { // on a new computer nothing is changed before the user has said so
		system.LaunchChecks(*cfg, os.Stdout)
	}
	restore := dashboard.Logs.Divert(log.Default())
	// A closed terminal ends the dashboard as quitting does, and lets a job finish that must not be
	// stopped halfway. What comes after the dashboard ends with the terminal, as before.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGHUP)
	info, err := dashboard.Run(ctx, dashstore.Store{}, newDashboardDeps(fresh), addons.Map(), startView(opts, fresh)...)
	stop()
	restore()
	if err != nil {
		fmt.Fprintf(os.Stderr, "The dashboard stopped with an error: %v\nWithout a terminal: cloudvault config set master_password - reads the password from standard input, then cloudvault service install. More: cloudvault help.\n", err)
		os.Exit(1)
	}
	if info.Reason == "uninstall" { // with the folder to delete, if there is one
		extra := []string{auth.SessionKeyPath(), tailscale.DefaultStateDir()}
		system.Uninstall(*config.LoadConfig(), info.Message, extra, os.Stdout)
		return
	}
	if info.Reason == "update" { // go on with the new version
		err = syscall.Exec(system.InstalledBinaryPath(), []string{"cloudvault"}, os.Environ())
		info.Message += fmt.Sprintf(" Open it again: cloudvault (%v)", err)
	}
	for _, line := range []string{info.Message, system.CommandHint()} {
		if line != "" {
			fmt.Println(line)
		}
	}
}
