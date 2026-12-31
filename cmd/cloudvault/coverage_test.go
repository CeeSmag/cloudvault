package main

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cloudvault/internal/api"
	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/diag"
)

func TestCmd_EnsureMasterPasswordFlows(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	origTerm := stdinIsTerminal
	stdinIsTerminal = func() bool { return false }
	t.Cleanup(func() { stdinIsTerminal = origTerm })

	// Already set -> immediate nil
	cfgSet := config.DefaultConfig()
	cfgSet.MasterPassword = "already-set"
	var out bytes.Buffer
	if err := ensureMasterPassword(cfgSet, bufio.NewReader(strings.NewReader("")), &out); err != nil {
		t.Fatalf("already-set err = %v", err)
	}

	// Empty line, mismatch, then valid match -> saves hashed password
	cfg := config.DefaultConfig()
	input := "\nshort\npassword1\npassword2\nsecret123\nsecret123\n"
	out.Reset()
	if err := ensureMasterPassword(cfg, bufio.NewReader(strings.NewReader(input)), &out); err != nil {
		t.Fatalf("ensureMasterPassword valid flow: %v", err)
	}
	if !config.VerifyPassword("secret123", cfg.MasterPassword) {
		t.Fatal("saved password failed verification")
	}

	// EOF aborts
	cfgEOF := config.DefaultConfig()
	if err := ensureMasterPassword(cfgEOF, bufio.NewReader(strings.NewReader("")), &out); err != errSetupAborted {
		t.Fatalf("EOF err = %v, want errSetupAborted", err)
	}

	// EOF on second prompt aborts
	cfgEOF2 := config.DefaultConfig()
	if err := ensureMasterPassword(cfgEOF2, bufio.NewReader(strings.NewReader("first-password\n")), &out); err != errSetupAborted {
		t.Fatalf("second EOF err = %v, want errSetupAborted", err)
	}

	// 5 mismatches exhaust attempts
	cfgFail := config.DefaultConfig()
	if err := ensureMasterPassword(cfgFail, bufio.NewReader(strings.NewReader(strings.Repeat("password1\npassword2\n", 5))), &out); err != errSetupAborted {
		t.Fatalf("exhausted attempts err = %v, want errSetupAborted", err)
	}

	// Unwritable config dir surfaces save error and clears password
	badHome := t.TempDir()
	t.Setenv("HOME", badHome)
	t.Setenv("XDG_CONFIG_HOME", "")
	_ = os.WriteFile(filepath.Join(badHome, ".config"), []byte("blocker"), 0o600)
	cfgSaveErr := config.DefaultConfig()
	if err := ensureMasterPassword(cfgSaveErr, bufio.NewReader(strings.NewReader("test-password\ntest-password\n")), &out); err == nil || cfgSaveErr.MasterPassword != "" {
		t.Fatalf("save error = (%v, pw=%q)", err, cfgSaveErr.MasterPassword)
	}
}

func TestCmd_ApplyFlagOverridesServerHelpersAndDashboardDeps(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Cleanup(func() { diag.SetVerboseDebug(false) })

	cfg := config.DefaultConfig()
	opts := cliOptions{
		masterPassword:    "new-flag-password",
		listenAddr:        "127.0.0.1:0",
		rootDir:           filepath.Join(home, "vault"),
		trashDirPath:      filepath.Join(home, "trash"),
		storageLimitArg:   "2GB",
		diskReserveArg:    "600MB",
		forceDebug:        true,
		flagIgnoreOSJunk:  false,
		flagWebapp:        false,
		ignoreOSJunkGiven: true,
		webappGiven:       true,
	}

	provided, err := applyFlagOverrides(cfg, opts)
	if err != nil || !provided {
		t.Fatalf("applyFlagOverrides = (%v, %v), want (true, nil)", provided, err)
	}
	if cfg.ListenAddr != "127.0.0.1:0" || cfg.StorageLimitMB != 2048 || cfg.DiskReserveMB != 600 || !cfg.Debug || cfg.IgnoreOSJunk || cfg.WebappEnabled {
		t.Fatalf("applyFlagOverrides cfg = %+v", cfg)
	}

	// Invalid size flags return errors instead of calling os.Exit.
	if _, err := applyFlagOverrides(config.DefaultConfig(), cliOptions{storageLimitArg: "not-a-size"}); err == nil {
		t.Fatal("expected error for invalid --storage-limit")
	}
	if _, err := applyFlagOverrides(config.DefaultConfig(), cliOptions{diskReserveArg: "not-a-size"}); err == nil {
		t.Fatal("expected error for invalid --disk-reserve")
	}

	// initServerStorage + startStorageWorkers + logServerStartupBanner + watchServerShutdown
	store, ttlDays, err := initServerStorage(cfg)
	if err != nil {
		t.Fatalf("initServerStorage: %v", err)
	}
	if ttlDays != 30 {
		t.Fatalf("ttlDays = %d, want 30", ttlDays)
	}
	if err := store.WaitIndex(); err != nil {
		t.Fatalf("WaitIndex: %v", err)
	}
	logServerStartupBanner(cfg, store, ttlDays)

	runCtx, cancelRun := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	stopCleaners := make(chan struct{})
	startStorageWorkers(runCtx, &wg, store, cfg, stopCleaners)

	var restarting atomic.Bool
	watchRestartRequests(runCtx, &wg, cancelRun, &restarting)

	tsMgr := newTailscaleManager()
	srv, err := api.NewServer(api.ServerOptions{
		Storage:     store,
		AuthManager: auth.NewManager(),
		Config:      cfg,
		Tailscale:   tsMgr,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	httpSrv := &http.Server{Addr: "127.0.0.1:0", Handler: srv.Routes()}

	cleaned := false
	done := watchServerShutdown(runCtx, httpSrv, nil, nil, func() {
		close(stopCleaners)
		store.WakeJournalWaiters()
		srv.CloseMedia()
		_ = srv.CloseIdempotency()
		_ = store.CloseIndex()
		_ = store.CloseJournal()
		_ = store.Close()
		tsMgr.Stop()
		wg.Wait()
		cleaned = true
	}, func() { t.Error("cut off") })
	cancelRun()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("watchServerShutdown timed out")
	}
	if !cleaned || restarting.Load() {
		t.Fatalf("cleaned=%v restarting=%v", cleaned, restarting.Load())
	}

	// listenTCPWithKeepAlive on ephemeral loopback port
	ln, err := listenTCPWithKeepAlive("127.0.0.1:0", 30*time.Second)
	if err != nil {
		t.Fatalf("listenTCPWithKeepAlive: %v", err)
	}
	_ = ln.Close()

	// newDashboardDeps wires and reads cleanly against isolated temp HOME (service stopped)
	cfg.ListenAddr = "127.0.0.1:1"
	_ = config.SaveConfig(cfg)
	deps := newDashboardDeps()
	if deps.Service == nil || deps.Tailscale == nil || deps.Diag == nil || deps.Settings == nil || deps.Read == nil {
		t.Fatalf("newDashboardDeps incomplete: %+v", deps)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = deps.Read(ctx)
}

func TestCmd_RunServerBindFailureCleansUp(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	cfg := config.DefaultConfig()
	cfg.MasterPassword = "pw"
	cfg.StorageDir = filepath.Join(home, "vault")
	cfg.TrashDir = filepath.Join(cfg.StorageDir, ".trash")
	cfg.ListenAddr = "256.256.256.256:0" // guaranteed bind failure

	if code := runServer(cfg); code != 1 {
		t.Fatalf("runServer bind failure exit code = %d, want 1", code)
	}
}

func TestCmd_StoredPasswordAndKeepAliveErrors(t *testing.T) {
	if got, err := storedPasswordForFlag("", "saved"); err != nil || got != "saved" {
		t.Fatalf("empty flag = (%q, %v)", got, err)
	}
	hashed, err := config.HashPassword("pw1")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := storedPasswordForFlag("pw1", hashed); err != nil || got != hashed {
		t.Fatalf("matching password should preserve existing hash: (%q, %v)", got, err)
	}
	if got, err := storedPasswordForFlag("pw2", hashed); err != nil || !config.VerifyPassword("pw2", got) {
		t.Fatalf("different password should hash to verifiable pw2: (%q, %v)", got, err)
	}
	if _, err := listenTCPWithKeepAlive("256.256.256.256:0", time.Second); err == nil {
		t.Fatal("expected error for invalid listen address")
	}
}

// Whatever hangs, a shutdown comes to its end.
func TestAShutdownThatHangsIsCutOff(t *testing.T) {
	prev := shutdownLimit
	shutdownLimit = time.Millisecond
	t.Cleanup(func() { shutdownLimit = prev })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	hangs := make(chan struct{})
	<-watchServerShutdown(ctx, &http.Server{}, nil, func() { <-hangs }, nil, func() { close(hangs) })
}
