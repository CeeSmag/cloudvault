package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"cloudvault/internal/api"
	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/media"
	"cloudvault/internal/storage"
	"cloudvault/internal/system"
	"cloudvault/internal/tailscale"
)

func runServer(cfg *config.Config) {
	store, ttlDays := initServerStorage(cfg)

	stopCleaners := make(chan struct{})
	startStorageWorkers(store, cfg, stopCleaners)

	authMgr := auth.NewManager()
	if err := authMgr.Init(); err != nil {
		log.Fatalf("Failed to initialize auth manager: %v", err)
	}

	tsMgr := newTailscaleManager()

	if config.NormalizeUploadWorkersMode(cfg.UploadWorkersMode) == config.UploadWorkersModeAuto {
		profile := system.EvaluateSystem(cfg.StorageDir)
		cfg.UploadWorkers = profile.OptimalWorkers
		diag.LogInfo("SYSTEM", "Upload workers auto-tuned to %d (%s, %s, %d threads)",
			profile.OptimalWorkers, profile.DriveDescription, profile.NetworkDesc, profile.CPUThreads)
	}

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
		Storage:        store,
		AuthManager:    authMgr,
		Tailscale:      tsMgr,
		HLS:            hlsMgr,
		Thumbs:         media.NewThumbnailer(0),
		Config:         cfg,
		UIFS:           uiFS,
		OnReset:        func() error { return nil },
		OnUpdateConfig: config.Update,
	})
	if err != nil {
		log.Fatalf("Failed to initialize API server: %v", err)
	}

	handler := server.Routes()
	logServerStartupBanner(store, ttlDays)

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
	done := watchServerShutdown(sigChan, stopCleaners, httpServer, server, store, tsMgr)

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

func initServerStorage(cfg *config.Config) (*storage.Storage, int) {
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

	if err := store.OpenJournal(storage.JournalOptions{}); err != nil {
		diag.LogWarn("SYSTEM", "Change journal is memory-only this run: %v", err)
	}

	if err := store.OpenIndex(storage.IndexOptions{
		Logf: func(format string, args ...any) { diag.LogInfo("SYSTEM", format, args...) },
	}); err != nil {
		diag.LogWarn("SYSTEM", "Item IDs are off this run: %v", err)
	}

	return store, ttlDays
}

func startStorageWorkers(store *storage.Storage, cfg *config.Config, stopCleaners chan struct{}) {
	store.StartTrashCleanerWorker(stopCleaners)
	store.StartUsageWorker(stopCleaners)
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
}

func newTailscaleManager() *tailscale.Manager {
	return tailscale.NewManager(tailscale.ManagerOptions{
		LogInfo:  func(f string, a ...any) { diag.LogInfo("TSNET", f, a...) },
		LogWarn:  func(f string, a ...any) { diag.LogWarn("TSNET", f, a...) },
		LogError: func(err error, f string, a ...any) { diag.LogError("TSNET", err, f, a...) },
		LogDebug: func(f string, a ...any) { diag.LogDebug("TSNET", f, a...) },
	})
}

func logServerStartupBanner(store *storage.Storage, ttlDays int) {
	log.Printf("====================================================")
	log.Printf("  CloudVault File Manager is running!               ")
	log.Printf("  Address:    http://%s                             ", config.FormatListenAddr(listenAddr))
	log.Printf("  Storage:    %s                                    ", rootDir)
	log.Printf("  Trash:      %s (%d-day TTL)                       ", trashDirPath, ttlDays)
	log.Printf("  Limit:      %s                                    ", store.DescribeLimit())
	log.Printf("  Reserve:    %s kept free on the disk              ", store.DescribeReserve())
	log.Printf("  Debug Mode: %v                                    ", diag.IsVerboseDebug())
	log.Printf("====================================================")

	diag.LogInfo("SYSTEM", "CloudVault server started on http://%s (Storage: %s, Debug: %v)",
		config.FormatListenAddr(listenAddr), rootDir, diag.IsVerboseDebug())
}

func watchServerShutdown(sigChan <-chan os.Signal, stopCleaners chan struct{}, httpServer *http.Server, server *api.Server, store *storage.Storage, tsMgr *tailscale.Manager) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		<-sigChan
		diag.LogInfo("SYSTEM", "Shutting down CloudVault server...")
		close(stopCleaners)
		store.WakeJournalWaiters()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(ctx); err != nil {
			diag.LogWarn("SYSTEM", "Requests still running after 5s were cut off: %v", err)
		}
		server.CloseMedia()
		if err := server.CloseIdempotency(); err != nil {
			diag.LogWarn("SYSTEM", "Idempotency answers were not saved cleanly: %v", err)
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
		if tsMgr != nil {
			tsMgr.Stop()
		}
		close(done)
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
