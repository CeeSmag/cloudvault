package main

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/api"
	"cloudvault/internal/api/localapi"
	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/storage"
	"cloudvault/internal/system"
)

// Reset Configuration while the server runs. The server locks itself until it is started again
// with the new settings: the setup, which asks for them, has to see that it still has to be.
func TestAResetServerWaitsForItsRestart(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	for k, v := range map[string]string{"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config"), "XDG_STATE_HOME": filepath.Join(home, ".local", "state"),
		"XDG_RUNTIME_DIR": filepath.Join(home, "run"), "PATH": work} {
		t.Setenv(k, v)
	}
	show := fmt.Sprintf("#!/bin/sh\ncase \"$1\" in show) echo ActiveState=active; echo UnitFileState=enabled; echo MainPID=%d ;; esac\n", os.Getpid())
	if err := os.WriteFile(filepath.Join(work, "systemctl"), []byte(show), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(nil)
	listen := func(c *config.Config) { c.ListenAddr = srv.Listener.Addr().String() }
	cfg, signer := config.DefaultConfig(), auth.NewManager()
	cfg.MasterPassword, cfg.StorageDir, cfg.TrashDir = "test-password", filepath.Join(home, "files"), filepath.Join(home, "files", ".trash")
	listen(cfg)
	if err := errors.Join(signer.Init(), config.SaveConfig(cfg)); err != nil {
		t.Fatal(err)
	}
	st, err := storage.New(storage.Options{RootDir: cfg.StorageDir, TrashDir: cfg.TrashDir, TrashTTLDays: cfg.TrashTTLDays,
		StorageLimitMB: cfg.StorageLimitMB, DiskReserveMB: cfg.DiskReserveMB, IgnoreOSJunk: cfg.IgnoreOSJunk})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	server, err := api.NewServer(api.ServerOptions{Storage: st, AuthManager: signer, Config: config.LoadConfig(), OnUpdateConfig: config.Update,
		OnReset: func() error { return system.RemoveSettingsFiles(auth.SessionKeyPath()) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.CloseMedia)
	srv.Config.Handler = server.Routes()
	srv.Start()
	t.Cleanup(srv.Close)
	client := localapi.NewClient(localapi.WithHTTPClient(srv.Client()))
	read := func() (system.ServiceState, system.Setup) {
		cfg := *config.LoadConfig()
		svc := system.ReadServiceStateWith(t.Context(), cfg, client)
		return svc, system.ReadSetup(cfg, svc, system.RemoteStatus{}, true)
	}
	if svc, setup := read(); !setup.Server.IsDone() || !svc.Unit.Active || svc.Pending.Any() {
		t.Fatalf("before: %+v, waits %+v", setup.Server, svc.Pending)
	}
	if _, err := (system.Settings{API: client}).ResetAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The two answers of the setup.
	settings := system.Settings{API: client}
	if err := config.Update(listen); err != nil { // the test's own address, for no other is allowed
		t.Fatal(err)
	}
	if _, err := settings.SetPassword(t.Context(), "three blue boats"); err != nil {
		t.Fatal(err)
	}
	if _, err := settings.SetStorageFolder(t.Context(), filepath.Join(home, "new")); err != nil {
		t.Fatal(err)
	}
	svc, setup := read()
	_, answer := client.GetSettings(t.Context(), *config.LoadConfig())
	if setup.Server != (system.Step{State: system.StepWrong, Detail: "Restart"}) {
		t.Errorf("the step of the server is done (%q), waits: %+v. It answers: %v", setup.Server.Detail, svc.Pending, answer)
	}
	if advice := system.ReadAdvice(svc, system.SettingsState{RoomBytes: -1}, setup); len(advice) == 0 || advice[0].Row != "restart" || !strings.Contains(advice[0].Why, "reset") {
		t.Errorf("nobody gets in, and the Overview page says %+v", advice)
	}
}

// With sudo the settings and the program would be in the home of root, and the service would
// look for them in that of the user.
func TestWithSudoItDoesNotOpen(t *testing.T) {
	prev := geteuid
	t.Cleanup(func() { geteuid = prev })
	geteuid = func() int { return 0 }

	t.Setenv("SUDO_USER", "user")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	var out strings.Builder
	if code := run(cliOptions{forceDashboard: true}, &out); code != 1 || !strings.Contains(out.String(), "without sudo") {
		t.Errorf("code %d, %q", code, out.String())
	}
}
