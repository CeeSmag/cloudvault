package main

import (
	"bufio"
	"context"
	"embed"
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

// uiFS holds the web UI. scripts/build.sh (or `npm run build` in web/)
// writes the production bundle to cmd/cloudvault/ui/dist before `go build`.
//
//go:embed all:ui
var uiFS embed.FS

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
	noInstall         bool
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

// run does what opts ask for and returns the exit code. Nothing begins with a
// settings file that cannot be used.
func run(opts cliOptions, errOut io.Writer) int {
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
		checkAndPromptSelfInstall(opts)
		return 0
	}

	flagPasswordProvided, err := applyFlagOverrides(cfg, opts)
	if err != nil {
		fmt.Fprintf(errOut, "%v\n", err)
		return 2
	}

	if opts.forceDashboard || (!opts.forceServer && !flagPasswordProvided) {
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
	flag.StringVar(&storageLimitArg, "storage-limit", "", "Most the storage folder may hold, e.g. 20GB or 500MB (0 = Max Storage: the free disk space minus the reserve; at least 500MB otherwise)")
	flag.StringVar(&diskReserveArg, "disk-reserve", "", "Free disk space that is never used, e.g. 1GB (at least 500MB)")
	flag.BoolVar(&forceDashboard, "dashboard", false, "Open interactive terminal dashboard")
	flag.BoolVar(&forceServer, "server", false, "Run server directly in headless/daemon mode")
	flag.BoolVar(&forceDebug, "debug", false, "Enable verbose debug and diagnostic logging (opens live logs directly in dashboard mode)")
	flag.BoolVar(&forceLiveLogs, "livedebug", false, "Open interactive dashboard directly into live debug logs")
	flag.BoolVar(&forceLiveLogs, "live-debug", false, "Open interactive dashboard directly into live debug logs")
	flag.BoolVar(&forceLiveLogs, "live-logs", false, "Open interactive dashboard directly into live debug logs")
	flag.BoolVar(&forceLiveLogs, "logs", false, "Open interactive dashboard directly into live debug logs")
	flag.BoolVar(&forceInstall, "install", false, "Install or update CloudVault to system PATH")
	flag.BoolVar(&noInstall, "no-install", false, "Skip self-installation check")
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
		noInstall:         noInstall,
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
	})
}

func runDashboardMode(opts cliOptions, cfg *config.Config) {
	checkAndPromptSelfInstall(opts)
	if err := ensureMasterPassword(cfg, bufio.NewReader(os.Stdin), os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "Setup was not completed: %v.\nCloudVault needs a master password before it serves any files.\n", err)
		os.Exit(1)
	}
	system.LaunchChecks(*cfg, os.Stdout)
	var startView []string
	if opts.forceDebug || opts.forceLiveLogs {
		startView = []string{"diagnostics", "logs"}
	}
	restore := dashboard.Logs.Divert(log.Default())
	// A closed terminal ends the dashboard as quitting does, and lets a job finish that must not be
	// stopped halfway. What comes after the dashboard ends with the terminal, as before.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGHUP)
	info, err := dashboard.Run(ctx, dashstore.Store{}, newDashboardDeps(), addons.Map(), startView...)
	stop()
	restore()
	if err != nil {
		fmt.Fprintf(os.Stderr, "The dashboard stopped with an error: %v\n", err)
		os.Exit(1)
	}
	if info.Reason == "uninstall" { // with the folder to delete, if there is one
		extra := []string{auth.SessionKeyPath(), tailscale.DefaultStateDir()}
		system.Uninstall(*config.LoadConfig(), info.Message, extra, os.Stdout)
	} else if info.Message != "" {
		fmt.Println(info.Message)
	}
}
