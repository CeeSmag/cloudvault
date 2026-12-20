package api

import (
	"path/filepath"
	"testing"

	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
)

func TestReloadConfigAppliesLiveFieldsAndFlagsRestartFields(t *testing.T) {
	dir := t.TempDir()
	st, err := storage.New(storage.Options{
		RootDir:        filepath.Join(dir, "vault"),
		TrashDir:       filepath.Join(dir, "trash"),
		StorageLimitMB: 100,
		DiskReserveMB:  10,
		IgnoreOSJunk:   true,
	})
	if err != nil {
		t.Fatalf("storage.New: %v", err)
	}

	authMgr := auth.NewManager()

	origCfg := config.DefaultConfig()
	origCfg.StorageDir = filepath.Join(dir, "vault")
	origCfg.ListenAddr = "0.0.0.0:8080"
	origCfg.MasterPassword = "initial-password-123"
	origCfg.Debug = false
	origCfg.StorageLimitMB = 100
	origCfg.DiskReserveMB = 10
	origCfg.IgnoreOSJunk = true
	origCfg.WebappEnabled = true

	srv, err := NewServer(ServerOptions{
		Storage:     st,
		AuthManager: authMgr,
		Config:      origCfg,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// Nil config must be a safe no-op.
	if got := srv.ReloadConfig(nil); len(got) != 0 {
		t.Fatalf("ReloadConfig(nil) = %v, want empty", got)
	}

	prevDebug := diag.IsVerboseDebug()
	t.Cleanup(func() { diag.SetVerboseDebug(prevDebug) })

	fresh := *origCfg
	fresh.ListenAddr = "127.0.0.1:9090"
	fresh.StorageDir = t.TempDir()
	fresh.MasterPassword = "rotated-password-456"
	fresh.Debug = true
	fresh.StorageLimitMB = 512
	fresh.DiskReserveMB = 64
	fresh.IgnoreOSJunk = false
	fresh.WebappEnabled = false
	fresh.TrashTTLDays = 14
	fresh.UploadWorkers = 6
	fresh.UploadWorkersMode = "manual"
	fresh.RescanMinutes = 15

	restartNeeded := srv.ReloadConfig(&fresh)
	if len(restartNeeded) != 2 || restartNeeded[0] != "listen_addr" || restartNeeded[1] != "storage_dir" {
		t.Fatalf("restartNeeded = %v, want [listen_addr storage_dir]", restartNeeded)
	}

	snap := srv.configSnapshot()
	if snap.MasterPassword != "rotated-password-456" {
		t.Errorf("MasterPassword = %q, want rotated", snap.MasterPassword)
	}
	if !snap.Debug || !diag.IsVerboseDebug() {
		t.Errorf("Debug = %v (diag=%v), want true", snap.Debug, diag.IsVerboseDebug())
	}
	if snap.StorageLimitMB != 512 || snap.DiskReserveMB != 64 {
		t.Errorf("quota snapshot = (%d, %d), want (512, 64)", snap.StorageLimitMB, snap.DiskReserveMB)
	}
	if snap.IgnoreOSJunk {
		t.Errorf("IgnoreOSJunk = true, want false")
	}
	if snap.WebappEnabled {
		t.Errorf("WebappEnabled = true, want false")
	}
	if snap.ListenAddr != origCfg.ListenAddr {
		t.Errorf("ListenAddr changed to %q during live reload; should stay %q until restart", snap.ListenAddr, origCfg.ListenAddr)
	}
	if snap.StorageDir != origCfg.StorageDir {
		t.Errorf("StorageDir changed to %q during live reload; should stay %q until restart", snap.StorageDir, origCfg.StorageDir)
	}

	// Verify live quota limits propagated into Storage.
	if st.LimitBytes() != 512<<20 || st.ReserveBytes() != 64<<20 {
		t.Errorf("Storage quota = (limit=%d, reserve=%d), want (%d, %d)", st.LimitBytes(), st.ReserveBytes(), 512<<20, 64<<20)
	}
}
