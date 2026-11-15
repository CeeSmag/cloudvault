package main

import (
	"bufio"
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"sync/atomic"
	"syscall"
	"time"

	"cloudvault/internal/api"
	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
	"cloudvault/internal/storage/junk"
	"cloudvault/internal/system"
	"cloudvault/internal/tailscale"
	"cloudvault/internal/tray"
	"cloudvault/internal/tui"
	_ "cloudvault/internal/tui/addons"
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
	ignoreOSJunkGiven := false
	webappGiven := false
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

	if forceTray {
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
		return
	}

	// Handle explicit install flag
	if forceInstall {
		checkAndPromptSelfInstall()
		return
	}

	// Apply CLI overrides if specified
	flagPasswordProvided := masterPassword != ""
	if masterPassword != "" {
		if hashed, err := config.HashPassword(masterPassword); err == nil {
			cfg.MasterPassword = hashed
		} else {
			cfg.MasterPassword = masterPassword
		}
	}
	if listenAddr != "" {
		cfg.ListenAddr = listenAddr
	}
	if rootDir != "" {
		cfg.StorageDir = rootDir
	}
	if trashDirPath != "" {
		cfg.TrashDir = trashDirPath
	}
	// A size flag that cannot be read is an error, not a guess; one out of
	// range is brought into range with a warning, like the saved setting.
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

	// Launch interactive dashboard if requested, or if not forcing server and no CLI password was provided
	if forceDashboard || (!forceServer && !flagPasswordProvided) {
		checkAndPromptSelfInstall()
		if err := ensureMasterPassword(cfg, bufio.NewReader(os.Stdin), os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "Setup was not completed: %v.\nCloudVault needs a master password before it serves any files.\n", err)
			os.Exit(1)
		}
		tui.LaunchChecks(cfg, os.Stdout)
		if forceDebug || forceLiveLogs {
			tui.RunBubbleDashboard(cfg, tui.WithLiveLogs())
		} else {
			tui.RunBubbleDashboard(cfg)
		}
		return
	}

	// Server mode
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

func runServer(cfg *config.Config) {
	// Resolve absolute paths
	rootDir = config.ResolveStorageDir(rootDir)

	if trashDirPath == "" {
		trashDirPath = filepath.Join(rootDir, ".trash")
	} else {
		trashDirPath = config.ResolveStorageDir(trashDirPath)
	}

	ttlDays := cfg.TrashTTLDays
	if ttlDays <= 0 {
		ttlDays = 30
	}

	store, err := storage.New(storage.Options{
		RootDir:        rootDir,
		TrashDir:       trashDirPath,
		StorageLimitMB: cfg.StorageLimitMB,
		DiskReserveMB:  cfg.DiskReserveMB,
		TrashTTLDays:   ttlDays,
		IgnoreOSJunk:   cfg.IgnoreOSJunk,
	})
	if err != nil {
		log.Fatalf("Failed to initialize storage: %v", err)
	}

	// The change journal (GET /api/fs/changes) keeps its numbers across
	// restarts. Without its file it still works, but every start is a new
	// epoch, so clients list again.
	if err := store.OpenJournal(storage.JournalOptions{}); err != nil {
		diag.LogWarn("SYSTEM", "Change journal is memory-only this run: %v", err)
	}

	// Every file and folder gets a permanent ID (ITEM_IDS_PLAN.md). Only this
	// process opens the index; the dashboard's own Storage leaves IDs off. A
	// damaged or foreign index is rebuilt in the background while the server
	// already answers. If it cannot be opened the server runs without IDs.
	if err := store.OpenIndex(storage.IndexOptions{
		Logf: func(format string, args ...any) { diag.LogInfo("SYSTEM", format, args...) },
	}); err != nil {
		diag.LogWarn("SYSTEM", "Item IDs are off this run: %v", err)
	}

	stopCleaners := make(chan struct{})
	store.StartTrashCleanerWorker(stopCleaners)
	store.StartUsageWorker(stopCleaners)
	// Files added or removed outside the API reach the change feed through this
	// periodic look at the folders clients listed recently (0 minutes: off).
	store.StartRescanWorker(stopCleaners, time.Duration(cfg.RescanMinutes)*time.Minute)
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				store.ReapStaleUploadSpools()
			case <-stopCleaners:
				return
			}
		}
	}()

	authMgr := auth.NewManager()
	if err := authMgr.Init(); err != nil {
		log.Fatalf("Failed to initialize auth manager: %v", err)
	}

	tsMgr := tailscale.NewManager(tailscale.ManagerOptions{
		LogInfo:  func(f string, a ...any) { diag.LogInfo("TSNET", f, a...) },
		LogWarn:  func(f string, a ...any) { diag.LogWarn("TSNET", f, a...) },
		LogError: func(err error, f string, a ...any) { diag.LogError("TSNET", err, f, a...) },
		LogDebug: func(f string, a ...any) { diag.LogDebug("TSNET", f, a...) },
	})

	// Auto-tune upload workers on every server startup if configured in Auto mode
	if config.NormalizeUploadWorkersMode(cfg.UploadWorkersMode) == config.UploadWorkersModeAuto {
		profile := system.EvaluateSystem(cfg.StorageDir)
		cfg.UploadWorkers = profile.OptimalWorkers
		diag.LogInfo("SYSTEM", "Upload workers auto-tuned to %d (%s, %s, %d threads)",
			profile.OptimalWorkers, profile.DriveDescription, profile.NetworkDesc, profile.CPUThreads)
	}

	server, err := api.NewServer(api.ServerOptions{
		Storage:     store,
		AuthManager: authMgr,
		Tailscale:   tsMgr,
		Config:      cfg,
		UIFS:        uiFS,
		OnReset: func() error {
			return nil
		},
		OnUpdateConfig: config.Update,
	})
	if err != nil {
		log.Fatalf("Failed to initialize API server: %v", err)
	}

	handler := server.Routes()

	log.Printf("====================================================")
	log.Printf("  CloudVault File Manager is running!               ")
	log.Printf("  Address:    http://%s                             ", config.FormatListenAddr(listenAddr))
	log.Printf("  Storage:    %s                                    ", rootDir)
	log.Printf("  Trash:      %s (%d-day TTL)                       ", trashDirPath, ttlDays)
	log.Printf("  Limit:      %s                                    ", store.DescribeLimit())
	log.Printf("  Reserve:    %s kept free on the disk              ", store.DescribeReserve())
	log.Printf("  Debug Mode: %v                                    ", diag.IsVerboseDebug())
	log.Printf("====================================================")

	diag.LogInfo("SYSTEM", "CloudVault server started on http://%s (Storage: %s, Debug: %v)", config.FormatListenAddr(listenAddr), rootDir, diag.IsVerboseDebug())

	if tsMgr != nil && cfg.TailscaleEnabled {
		if err := tsMgr.Start(handler, cfg, false); err != nil {
			diag.LogWarn("TSNET", "Could not start embedded Tailscale: %v", err)
		} else {
			diag.LogInfo("TSNET", "Embedded Tailscale initialized (Hostname: '%s', HTTPS: %v)", cfg.TailscaleHostname, cfg.TailscaleHTTPS)
		}
	}

	httpServer := &http.Server{
		Addr:              listenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: it would cut GET /api/fs/changes?wait=30 long-polls
		// and big downloads and uploads.
	}

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	var restarting atomic.Bool
	watchRestartRequests(sigChan, &restarting)
	done := make(chan struct{})
	go func() {
		<-sigChan
		diag.LogInfo("SYSTEM", "Shutting down CloudVault server...")
		close(stopCleaners)
		// Long-polls on /api/fs/changes would hold Shutdown for their whole wait:
		// answer them first (no events, same epoch and seq; clients ask again).
		store.WakeJournalWaiters()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(ctx); err != nil {
			diag.LogWarn("SYSTEM", "Requests still running after 5s were cut off: %v", err)
		}
		if err := server.CloseIdempotency(); err != nil {
			diag.LogWarn("SYSTEM", "Idempotency answers were not saved cleanly: %v", err)
		}
		// After the last request is done, before the journal closes: the index
		// is marked cleanly closed only if nothing wrote to it since.
		if err := store.CloseIndex(); err != nil {
			diag.LogWarn("SYSTEM", "Item index was not closed cleanly: %v", err)
		}
		if err := store.CloseJournal(); err != nil {
			diag.LogWarn("SYSTEM", "Change journal was not closed cleanly: %v", err)
		}
		if tsMgr != nil {
			tsMgr.Stop()
		}
		close(done)
	}()

	ln, err := listenTCPWithKeepAlive(listenAddr, 15*time.Second)
	if err != nil {
		log.Fatalf("Server failed to bind %s: %v", listenAddr, err)
	}
	if err := httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("Server terminated: %v", err)
	}
	<-done
	if restarting.Load() {
		diag.LogInfo("SYSTEM", "Restarting: systemd starts CloudVault again")
		os.Exit(restartExitCode)
	}
}

// A restart without sudo: the dashboard, which runs as the same user as the
// service, sends the server SIGUSR1. The server shuts down cleanly and exits
// with restartExitCode, and systemd (Restart=on-failure) starts it again.
const (
	restartExitCode = 75
	// restartMinUptime keeps restarts under systemd's start limit (5 in 60 s),
	// after which the unit would stay down.
	restartMinUptime = 15 * time.Second
)

// restartDelay says whether a restart request can be honoured and how long
// to wait first. Only a server that systemd runs (it sets INVOCATION_ID) is
// started again after it exits; one started by hand keeps running.
func restartDelay(invocationID string, uptime time.Duration) (time.Duration, bool) {
	if invocationID == "" {
		return 0, false
	}
	return max(restartMinUptime-uptime, 0), true
}

// watchRestartRequests turns SIGUSR1 into a clean shutdown (through
// shutdown, the channel the stop signals use) that ends in a restart.
func watchRestartRequests(shutdown chan os.Signal, restarting *atomic.Bool) {
	started := time.Now()
	requests := make(chan os.Signal, 1)
	signal.Notify(requests, syscall.SIGUSR1)
	go func() {
		for range requests {
			wait, ok := restartDelay(os.Getenv("INVOCATION_ID"), time.Since(started))
			if !ok {
				diag.LogWarn("SYSTEM", "A restart was requested, but CloudVault was not started by systemd, so it keeps running")
				continue
			}
			if wait > 0 {
				diag.LogInfo("SYSTEM", "Restart requested; waiting %s so systemd does not stop restarting the service", wait.Round(time.Second))
				time.Sleep(wait)
			}
			restarting.Store(true)
			select {
			case shutdown <- syscall.SIGUSR1:
			default:
				// A stop is already under way: let it stop, not restart.
				restarting.Store(false)
			}
			return
		}
	}()
}

func listenTCPWithKeepAlive(addr string, keepAlive time.Duration) (net.Listener, error) {
	lc := net.ListenConfig{
		KeepAlive: keepAlive,
	}
	ln, err := lc.Listen(context.Background(), "tcp", addr)
	if err != nil {
		return nil, err
	}
	return tailscale.NewKeepAliveListener(ln, keepAlive), nil
}

func openWebAppInBrowser(listenAddr string) error {
	opener := "xdg-open"
	if p, err := exec.LookPath(opener); err == nil {
		cmd := exec.Command(p, config.LocalWebURL(listenAddr))
		return tray.StartDetached(cmd)
	}
	return fmt.Errorf("no browser opener found")
}
