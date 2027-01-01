package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"cloudvault/internal/api"
	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/media"
	"cloudvault/internal/rows"
	"cloudvault/internal/storage"
	"cloudvault/internal/system"
	"cloudvault/internal/tailscale"
)

const httpShutdownTimeout = 10 * time.Second

// shutdownLimit is what a shutdown may take, whatever hangs. systemd kills a service that it
// stops after 15 seconds, and waits for one that stops by itself, to start again.
func shutdownLimit(restarting bool) time.Duration {
	if restarting {
		return time.Minute
	}
	return 13 * time.Second
}

// listenServer opens the server's port (a variable so that no test opens the
// port of the real service).
var listenServer = listenTCPWithKeepAlive

// runServer starts the CloudVault HTTP server, blocks until shutdown or
// restart, tears down all owned resources deterministically, and returns the
// POSIX process exit code (0 on clean stop, 75 on systemd restart, 1 on error).
func runServer(cfg *config.Config) int {
	store, ttlDays, err := initServerStorage(cfg)
	if err != nil {
		log.Printf("CloudVault did not start: %s", rows.Plain(err.Error()))
		return 1
	}

	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	var (
		wg           sync.WaitGroup
		stopCleaners = make(chan struct{})
		cleanOnce    sync.Once
		server       *api.Server
		tsMgr        *tailscale.Manager
	)

	cleanupResources := func() {
		cleanOnce.Do(func() {
			teardownServerResources(store, server, tsMgr, stopCleaners, &wg)
		})
	}
	defer cleanupResources()

	startStorageWorkers(ctx, &wg, store, cfg, stopCleaners)

	server, tsMgr, err = buildServerRuntime(cfg, store)
	if err != nil {
		log.Printf("%v", err)
		return 1
	}

	handler := server.Routes()
	ln, err := listenServer(cfg.ListenAddr, 15*time.Second)
	if err != nil {
		log.Printf("Server failed to bind %s: %v", cfg.ListenAddr, err)
		return 1
	}

	logServerStartupBanner(cfg, store, ttlDays)
	startEmbeddedTailscale(tsMgr, handler, cfg)

	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	ctrlServer, ctrlCleanup := startControlServer(server)

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	var restarting atomic.Bool
	watchRestartRequests(runCtx, &wg, cancelRun, &restarting)
	watchReloadRequests(runCtx, &wg, server)
	startSDWatchdog(runCtx, &wg)
	limit := func() time.Duration { return shutdownLimit(restarting.Load()) }
	shutdownDone := watchServerShutdown(runCtx, httpServer, ctrlServer, limit, func() {
		store.WakeJournalWaiters()
		go tsMgr.Stop() // it may take some seconds, and cleanupResources waits for it
	}, func() {
		if ctrlCleanup != nil {
			ctrlCleanup()
		}
		cleanupResources()
	}, func() {
		log.Printf("CloudVault did not stop within %s: forcing the shutdown", limit())
		os.Exit(map[bool]int{false: 1, true: restartExitCode}[restarting.Load()])
	})

	wg.Go(func() {
		system.FinishUpdate(runCtx, system.CurrentExecutable())
		system.LookForUpdates(runCtx)
	})

	sdNotify(sdNotifyReady + "\n" + sdNotifyStatusLine("Serving "+config.FormatListenAddr(cfg.ListenAddr)))

	serveErr := httpServer.Serve(ln)
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		log.Printf("Server terminated: %v", serveErr)
		cancelRun()
		<-shutdownDone
		return 1
	}

	<-shutdownDone
	if restarting.Load() {
		diag.LogInfo("SYSTEM", "Restarting: systemd starts CloudVault again")
		return restartExitCode
	}
	return 0
}

func teardownServerResources(store *storage.Storage, server *api.Server, tsMgr *tailscale.Manager, stopCleaners chan struct{}, wg *sync.WaitGroup) {
	store.WakeJournalWaiters()
	if served := system.ServedFolders(*config.LoadConfig()); served.Check(store.RootDir(), store.TrashDir()) == nil {
		if err := served.Remember(store.RootDir()); err != nil { // whether it holds files by now
			diag.LogWarn("SYSTEM", "Could not update the record of the storage directory: %v", err)
		}
	}
	if tsMgr != nil {
		tsMgr.Stop()
	}
	close(stopCleaners)
	wg.Wait()
	if server != nil {
		server.CloseMedia()
		if err := server.CloseIdempotency(); err != nil {
			diag.LogWarn("SYSTEM", "Idempotency answers were not saved cleanly: %v", err)
		}
	}
	if err := store.CloseIndex(); err != nil {
		diag.LogWarn("SYSTEM", "Item index was not closed cleanly: %v", err)
	}
	if err := store.CloseJournal(); err != nil {
		diag.LogWarn("SYSTEM", "Change journal was not closed cleanly: %v", err)
	}
	if err := store.Close(); err != nil {
		diag.LogWarn("SYSTEM", "Storage root handle was not closed cleanly: %v", err)
	}
}

func buildServerRuntime(cfg *config.Config, store *storage.Storage) (*api.Server, *tailscale.Manager, error) {
	authMgr := auth.NewManager()
	if err := authMgr.Init(); err != nil {
		return nil, nil, fmt.Errorf("failed to initialize auth manager: %w", err)
	}
	if err := authMgr.KeepRevoked(config.LoggedOutPath()); err != nil {
		diag.LogWarn("AUTH", "Could not read the list of revoked sessions: they are valid again until they expire. A new master password revokes all sessions: %v", err)
	}
	tsMgr := newTailscaleManager()
	tuneWorkers(cfg)

	hlsMgr := media.NewHLSManager(media.HLSOptions{
		Devices:        media.NewDeviceDetector(),
		RegisterStream: diag.GlobalStreamTracker.RegisterStream,
		LogWarn:        func(f string, a ...any) { diag.LogWarn("VIDEO", f, a...) },
		LogError:       func(err error, f string, a ...any) { diag.LogError("VIDEO", err, f, a...) },
		LogDebug: func(f string, a ...any) {
			if diag.IsVerboseDebug() {
				diag.LogDebug("VIDEO", f, a...)
			}
		},
	})

	server, err := api.NewServer(api.ServerOptions{
		Storage:     store,
		AuthManager: authMgr,
		Tailscale:   tsMgr,
		HLS:         hlsMgr,
		Thumbs:      media.NewThumbnailer(0),
		Config:      cfg,
		OnReset: func() error {
			return system.RemoveSettingsFiles(auth.SessionKeyPath(), tailscale.DefaultStateDir())
		},
		OnUpdateConfig: config.Update,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to initialize API server: %w", err)
	}
	return server, tsMgr, nil
}

// tuneWorkers puts the number that fits this computer into cfg, unless the user has chosen one.
func tuneWorkers(cfg *config.Config) {
	if config.NormalizeUploadWorkersMode(cfg.UploadWorkersMode) == config.UploadWorkersModeAuto {
		profile := system.Evaluate(cfg.StorageDir)
		cfg.UploadWorkers = profile.OptimalWorkers
		diag.LogInfo("SYSTEM", "Upload workers auto-tuned to %d (%s, %s, %d threads)",
			profile.OptimalWorkers, profile.DriveDescription, profile.NetworkDesc, profile.CPUThreads)
	}
}

func startEmbeddedTailscale(tsMgr *tailscale.Manager, handler http.Handler, cfg *config.Config) {
	if tsMgr == nil || !cfg.TailscaleEnabled {
		return
	}
	if err := tsMgr.Start(handler, cfg); err != nil {
		diag.LogWarn("TSNET", "Could not start embedded Tailscale: %v", err)
		return
	}
	diag.LogInfo("TSNET", "Embedded Tailscale initialized (Hostname: '%s', HTTPS: %v)", cfg.TailscaleHostname, cfg.TailscaleHTTPS)
}

func initServerStorage(cfg *config.Config) (*storage.Storage, int, error) {
	cfg.StorageDir = config.ResolveStorageDir(cfg.StorageDir)
	if cfg.TrashDir == "" {
		cfg.TrashDir = filepath.Join(cfg.StorageDir, ".trash")
	} else {
		cfg.TrashDir = config.ResolveStorageDir(cfg.TrashDir)
	}

	ttlDays := cfg.TrashTTLDays
	if ttlDays <= 0 {
		ttlDays = 30
	}

	served := system.ServedFolders(*config.LoadConfig())
	store, err := storage.New(storage.Options{
		Served:         served,
		RootDir:        cfg.StorageDir,
		TrashDir:       cfg.TrashDir,
		StorageLimitMB: cfg.StorageLimitMB,
		DiskReserveMB:  cfg.DiskReserveMB,
		TrashTTLDays:   ttlDays,
		IgnoreOSJunk:   cfg.IgnoreOSJunk,
		LogInfo:        func(f string, a ...any) { diag.LogInfo("STORAGE", f, a...) },
		LogWarn:        func(f string, a ...any) { diag.LogWarn("STORAGE", f, a...) },
		LogDebug: func(f string, a ...any) {
			if diag.IsVerboseDebug() {
				diag.LogDebug("STORAGE", f, a...)
			}
		},
	})
	if err != nil {
		return nil, 0, err
	}

	if err := store.OpenJournal(storage.JournalOptions{}); err != nil {
		diag.LogWarn("SYSTEM", "Change journal is memory-only this run: %v", err)
	}

	if err := store.OpenIndex(storage.IndexOptions{
		Logf: func(format string, args ...any) { diag.LogInfo("SYSTEM", format, args...) },
	}); err != nil {
		diag.LogWarn("SYSTEM", "Item IDs are disabled until the next start: %v", err)
	}
	if _, err := os.Stat(config.ConfigFilePath()); errors.Is(err, os.ErrNotExist) { // the note below says that there are settings
		if err := config.Update(func(*config.Config) {}); err != nil {
			diag.LogWarn("SYSTEM", "Could not save the configuration: %v", err)
		}
	}
	if err := errors.Join(served.Remember(cfg.StorageDir), served.Remember(cfg.TrashDir)); err != nil { // after the index: it gives the folder its vault ID
		diag.LogWarn("SYSTEM", "Could not save the record of the storage directory, so the next start does not detect a missing disk: %v", err)
	}

	return store, ttlDays, nil
}

func startStorageWorkers(ctx context.Context, wg *sync.WaitGroup, store *storage.Storage, cfg *config.Config, stopCleaners <-chan struct{}) {
	store.StartTrashCleanerWorker(stopCleaners)
	store.StartUsageWorker(stopCleaners)
	store.StartRescanWorker(stopCleaners, time.Duration(cfg.RescanMinutes)*time.Minute)
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				started := time.Now()
				store.ReapStaleUploadSpools()
				if diag.IsVerboseDebug() {
					diag.LogDebug("UPLOAD", "Stale upload spool sweep completed in %s", time.Since(started).Round(time.Millisecond))
				}
			case <-stopCleaners:
				return
			case <-ctx.Done():
				return
			}
		}
	}()
}

func newTailscaleManager() *tailscale.Manager {
	return tailscale.NewManager(tailscale.ManagerOptions{
		LogInfo:  func(f string, a ...any) { diag.LogInfo("TSNET", f, a...) },
		LogWarn:  func(f string, a ...any) { diag.LogWarn("TSNET", f, a...) },
		LogError: func(err error, f string, a ...any) { diag.LogError("TSNET", err, f, a...) },
		LogDebug: func(f string, a ...any) {
			if diag.IsVerboseDebug() {
				diag.LogDebug("TSNET", f, a...)
			}
		},
	})
}

func logServerStartupBanner(cfg *config.Config, store *storage.Storage, ttlDays int) {
	log.Printf("====================================================")
	log.Printf("  CloudVault File Manager is running!               ")
	log.Printf("  Address:    http://%s                             ", config.FormatListenAddr(cfg.ListenAddr))
	log.Printf("  Storage:    %s                                    ", cfg.StorageDir)
	log.Printf("  Trash:      %s (%d-day TTL)                       ", cfg.TrashDir, ttlDays)
	log.Printf("  Limit:      %s                                    ", store.DescribeLimit())
	log.Printf("  Reserve:    %s of disk space                      ", store.DescribeReserve())
	log.Printf("  Debug Mode: %v                                    ", diag.IsVerboseDebug())
	log.Printf("====================================================")

	diag.LogInfo("SYSTEM", "CloudVault server started on http://%s (Storage: %s, Debug: %v)",
		config.FormatListenAddr(cfg.ListenAddr), cfg.StorageDir, diag.IsVerboseDebug())
}

func watchServerShutdown(ctx context.Context, httpServer, ctrlServer *http.Server, limit func() time.Duration, beforeDrain, cleanup, cutOff func()) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		defer time.AfterFunc(limit(), cutOff).Stop()
		sdNotify(sdNotifyStopping)
		diag.LogInfo("SYSTEM", "Shutting down CloudVault server...")
		if beforeDrain != nil {
			beforeDrain()
		}
		drainCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), httpShutdownTimeout)
		defer cancel()
		if ctrlServer != nil {
			if err := ctrlServer.Shutdown(drainCtx); err != nil {
				diag.LogWarn("SYSTEM", "Control socket shutdown timed out: %v", err)
			}
		}
		if err := httpServer.Shutdown(drainCtx); err != nil {
			diag.LogWarn("SYSTEM", "Requests still running after %s were aborted: %v", httpShutdownTimeout, err)
		}
		if cleanup != nil {
			cleanup()
		}
	}()
	return done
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

// watchRestartRequests turns SIGUSR1 into a clean shutdown (via cancel) that
// ends in a restart. Exits cleanly when ctx is cancelled (e.g. SIGTERM).
func watchRestartRequests(ctx context.Context, wg *sync.WaitGroup, cancel context.CancelFunc, restarting *atomic.Bool) {
	started := time.Now()
	requests := make(chan os.Signal, 1)
	signal.Notify(requests, syscall.SIGUSR1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer signal.Stop(requests)
		for {
			select {
			case <-ctx.Done():
				return
			case <-requests:
				wait, ok := restartDelay(os.Getenv("INVOCATION_ID"), time.Since(started))
				if !ok {
					diag.LogWarn("SYSTEM", "A restart was requested, but CloudVault was not started by systemd, so it keeps running")
					continue
				}
				if wait > 0 {
					diag.LogInfo("SYSTEM", "Restart requested; waiting %s so systemd does not stop restarting the service", wait.Round(time.Second))
					timer := time.NewTimer(wait)
					select {
					case <-ctx.Done():
						timer.Stop()
						return
					case <-timer.C:
					}
				}
				if ctx.Err() != nil {
					// A stop is already under way: let it stop, not restart.
					return
				}
				restarting.Store(true)
				cancel()
				return
			}
		}
	}()
}

// watchReloadRequests turns SIGHUP into a live configuration reload without
// dropping active HTTP requests, uploads, or media streams.
func watchReloadRequests(ctx context.Context, wg *sync.WaitGroup, server *api.Server) {
	reloads := make(chan os.Signal, 1)
	signal.Notify(reloads, syscall.SIGHUP)
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer signal.Stop(reloads)
		for {
			select {
			case <-ctx.Done():
				return
			case <-reloads:
				sdNotify(sdNotifyReloading)
				reloadSettings(server)
				sdNotify(sdNotifyReady)
			}
		}
	}()
}

// reloadSettings has the server take the saved settings. With a file that cannot
// be used it goes on with those it has.
func reloadSettings(server *api.Server) {
	fresh, err := config.Reload()
	if err != nil {
		diag.LogError("SYSTEM", err, "Configuration not reloaded; the server keeps its current configuration")
		return
	}
	tuneWorkers(fresh)
	if restartNeeded := server.ReloadConfig(fresh); len(restartNeeded) > 0 {
		diag.LogWarn("SYSTEM", "Config reloaded via SIGHUP (restart required for: %v)", restartNeeded)
	} else {
		diag.LogInfo("SYSTEM", "Configuration reloaded via SIGHUP")
	}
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
