package main

import (
	"bufio"
	"context"
	"embed"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"slices"

	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/dashboard"
	"cloudvault/internal/dashboard/addons"
	dashstore "cloudvault/internal/dashboard/store"
	"cloudvault/internal/diag"
	"cloudvault/internal/storage/junk"
	"cloudvault/internal/system"
	"cloudvault/internal/tailscale"
	"cloudvault/internal/tray"
)

// uiFS holds the web UI. scripts/build.sh (or `npm run build` in web/)
// writes the production bundle to cmd/cloudvault/ui/dist before `go build`.
//
//go:embed all:ui
var uiFS embed.FS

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
	forceTray        bool
	flagIgnoreOSJunk bool
	flagWebapp       bool
)

func main() {
	cfg := config.LoadConfig()
	ignoreOSJunkGiven, webappGiven := parseFlags()

	if forceTray {
		runTrayMode(cfg)
		return
	}
	if forceInstall {
		checkAndPromptSelfInstall()
		return
	}

	flagPasswordProvided := applyFlagOverrides(cfg, ignoreOSJunkGiven, webappGiven)

	if forceDashboard || (!forceServer && !flagPasswordProvided) {
		runDashboardMode(cfg)
		return
	}

	masterPassword = cfg.MasterPassword
	listenAddr = cfg.ListenAddr
	rootDir = cfg.StorageDir
	trashDirPath = cfg.TrashDir

	if masterPassword == "" {
		fmt.Fprintln(os.Stderr, "Error: Master password is required.")
		fmt.Fprintln(os.Stderr, "Run './cloudvault' in an interactive terminal to configure it, or pass --password <PASSWORD>.")
		os.Exit(1)
	}

	runServer(cfg)
}

func parseFlags() (ignoreOSJunkGiven, webappGiven bool) {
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
	flag.BoolVar(&flagIgnoreOSJunk, "ignore-os-junk", true, "Hide OS metadata junk files like Thumbs.db and .DS_Store and drop them on upload for this run (--ignore-os-junk=false turns it off); without the flag the saved setting is used, on by default")
	flag.BoolVar(&flagWebapp, "webapp", true, "Enable or disable web application UI (--webapp=false turns it off); without the flag the saved setting is used, on by default")
	flag.Parse()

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
	return ignoreOSJunkGiven, webappGiven
}

// storedPasswordForFlag returns the master password value the server keeps
// for a --password flag (empty: no flag). A flag that matches the saved
// password keeps the saved hash: session tokens are signed with the stored
// value, and a fresh salt on every start would make the dashboard's tokens
// (signed with the saved hash) fail and sign everyone out on each restart.
func storedPasswordForFlag(flagPassword, saved string) string {
	if flagPassword == "" || config.VerifyPassword(flagPassword, saved) {
		return saved
	}
	if hashed, err := config.HashPassword(flagPassword); err == nil {
		return hashed
	}
	return flagPassword
}

func applyFlagOverrides(cfg *config.Config, ignoreOSJunkGiven, webappGiven bool) bool {
	flagPasswordProvided := masterPassword != ""
	cfg.MasterPassword = storedPasswordForFlag(masterPassword, cfg.MasterPassword)
	if listenAddr != "" {
		cfg.ListenAddr = listenAddr
	}
	if rootDir != "" {
		cfg.StorageDir = rootDir
	}
	if trashDirPath != "" {
		cfg.TrashDir = trashDirPath
	}
	if storageLimitArg != "" {
		mb, err := config.ParseSizeMB(storageLimitArg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "--storage-limit: %v\n", err)
			os.Exit(2)
		}
		cfg.StorageLimitMB = mb
	}
	if diskReserveArg != "" {
		mb, err := config.ParseSizeMB(diskReserveArg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "--disk-reserve: %v\n", err)
			os.Exit(2)
		}
		cfg.DiskReserveMB = mb
	}
	for _, w := range cfg.NormalizeStorage() {
		log.Printf("Warning: %s", w)
	}
	if forceDebug {
		cfg.Debug = true
	}
	if forceDebug || cfg.Debug {
		diag.SetVerboseDebug(true)
	}
	if ignoreOSJunkGiven {
		cfg.IgnoreOSJunk = flagIgnoreOSJunk
	}
	junk.SetIgnoreOSJunk(cfg.IgnoreOSJunk)
	if webappGiven {
		cfg.WebappEnabled = flagWebapp
	}
	return flagPasswordProvided
}

func runTrayMode(cfg *config.Config) {
	tray.Run(tray.Callbacks{
		CheckStatus: func() (bool, error) {
			online, _ := system.CloudVaultOnline(cfg.ListenAddr)
			return online, nil
		},
		LaunchDash: func() {
			_ = tray.OpenDashboardInTerminal()
		},
		LaunchWeb: func() {
			if cfg.WebappEnabled {
				_ = openWebAppInBrowser(cfg.ListenAddr)
			}
		},
	})
}

func runDashboardMode(cfg *config.Config) {
	checkAndPromptSelfInstall()
	if err := ensureMasterPassword(cfg, bufio.NewReader(os.Stdin), os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "Setup was not completed: %v.\nCloudVault needs a master password before it serves any files.\n", err)
		os.Exit(1)
	}
	system.LaunchChecks(*cfg, os.Stdout)
	var startView []string
	if forceDebug || forceLiveLogs {
		startView = []string{"diagnostics", "logs"}
	}
	restore := dashboard.Logs.Divert(log.Default())
	info, err := dashboard.Run(context.Background(), dashstore.Store{}, dashboard.Real(), addons.Map(), startView...)
	restore()
	if err != nil {
		fmt.Fprintf(os.Stderr, "The dashboard stopped with an error: %v\n", err)
		os.Exit(1)
	}
	if info.Message != "" {
		fmt.Println(info.Message)
	}
	switch info.Reason {
	case "uninstall", "uninstall-delete-storage":
		extra := []string{auth.SessionKeyPath(), tailscale.DefaultStateDir()}
		system.Uninstall(*config.LoadConfig(), info.Reason == "uninstall-delete-storage", extra, os.Stdout)
	}
}

func openWebAppInBrowser(listenAddr string) error {
	opener := "xdg-open"
	if p, err := exec.LookPath(opener); err == nil {
		cmd := exec.Command(p, config.LocalWebURL(listenAddr))
		return tray.StartDetached(cmd)
	}
	return fmt.Errorf("no browser opener found")
}
