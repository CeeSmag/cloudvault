package system

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/config"
	"cloudvault/internal/rows"
)

// othersCloud is a computer where the CloudVault of another account has the port, and where
// ours was never installed.
func othersCloud(t *testing.T) config.Config {
	t.Helper()
	savedConfig(t)
	noUnit(t)
	_ = os.Remove(UserServiceUnitPath())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/ping" {
			w.WriteHeader(http.StatusUnauthorized) // it has a password of its own
		}
		_, _ = io.WriteString(w, `{"app":"cloudvault"}`)
	}))
	t.Cleanup(srv.Close)
	if err := config.Update(func(c *config.Config) { c.ListenAddr = srv.Listener.Addr().String() }); err != nil {
		t.Fatal(err)
	}
	prevOnline, prevNet := serviceOnline, procNet
	t.Cleanup(func() { serviceOnline, procNet = prevOnline, prevNet })
	serviceOnline = func(addr string) bool { online, _ := CloudVaultOnline(addr); return online }
	if !serviceOnline(srv.Listener.Addr().String()) {
		t.Fatal("this test is the account that runs it")
	}
	procNet = t.TempDir()
	var port int
	_, _ = fmt.Sscan(ListenPort(srv.Listener.Addr().String()), &port)
	const head = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	line := fmt.Sprintf("   0: 0100007F:%04X 00000000:0000 0A 00000000:00000000 00:00000000 00000000 %d        0 4242 1\n", port, os.Getuid()+1)
	if err := os.WriteFile(filepath.Join(procNet, "tcp"), []byte(head+line), 0o600); err != nil {
		t.Fatal(err)
	}
	return loadConfig()
}

// Two people have an account each on one computer, and the CloudVault of the first one runs.
func TestTheCloudOfAnotherAccountIsNotOurs(t *testing.T) {
	cfg := othersCloud(t)
	sys := installFakeSystem(t)
	if svc := ReadServiceState(t.Context(), cfg); svc.Online || ReadSetup(cfg, svc, RemoteStatus{}, true).Server != (Step{StepTodo, "Not installed"}) {
		t.Errorf("nothing of ours is installed, and it says %+v", ReadSetup(cfg, svc, RemoteStatus{}, true).Server)
	}
	for name, act := range map[string]func() error{
		"start":   func() error { _, err := (Service{}).Start(t.Context()); return err },
		"address": func() error { return CheckListenAddr(cfg.ListenAddr) },
	} {
		if err := act(); err == nil || !strings.Contains(err.Error(), "port "+ListenPort(cfg.ListenAddr)+" is already in use by the CloudVault of another user") || !strings.Contains(err.Error(), rows.Listen) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(sys.cmds) > 0 {
		t.Errorf("ran %q", sys.cmds)
	}
}

// The one service of the whole computer is theirs. It is neither ours in what we say, nor
// changed by what we do; a service for one account can be had beside it.
func TestTheServiceOfAnotherAccountStaysAsItIs(t *testing.T) {
	cfg := savedConfig(t)
	noUnit(t)
	_ = os.Remove(UserServiceUnitPath())
	theirs := ServiceUnit(ServiceUnitParams{User: "anna", Group: "anna", WorkDir: "/home/anna", Home: "/home/anna", Executable: "/home/anna/.local/lib/cloudvault/cloudvault"})
	if err := errors.Join(os.MkdirAll(filepath.Dir(serviceUnitPath), 0o755), os.WriteFile(serviceUnitPath, []byte(theirs), 0o600)); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\necho ActiveState=active; echo UnitFileState=enabled; echo MainPID=4242\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if st := CloudVaultServiceStatus(); st.Active || st.Enabled || st.PID != 0 {
		t.Errorf("their service counts as ours: %+v", st)
	}
	if !NotSetUp(cfg) || ReadServiceState(t.Context(), cfg).Installed {
		t.Error("nothing of ours is installed here")
	}
	sys := installFakeSystem(t)
	for name, act := range map[string]func() error{
		"start":   func() error { _, err := (Service{}).Start(t.Context()); return err },
		"stop":    func() error { _, err := (Service{}).Stop(t.Context()); return err },
		"restart": func() error { _, err := (Service{}).Restart(t.Context()); return err },
		"boot on": func() error { _, err := (Service{}).SetBoot(t.Context(), true); return err }, "boot off": func() error { _, err := (Service{}).SetBoot(t.Context(), false); return err },
		"service boot": func() error { _, err := SetBootEnabled(ScopeSystem, false); return err },
		"install":      func() error { return InstallService(cfg, io.Discard) }, "uninstall": func() error { return UninstallSystemService(io.Discard) },
	} {
		if err := act(); err == nil || !strings.Contains(err.Error(), "user anna") || !strings.Contains(err.Error(), "cloudvault service install --user") {
			t.Errorf("%s: %v", name, err)
		}
	}
	ran := commands(t)
	Uninstall(cfg, "", nil, io.Discard)
	for _, c := range append(ran.take(), sys.cmds...) {
		if strings.Contains(c, "systemctl") || strings.Contains(c, serviceUnitPath) || strings.HasPrefix(c, "rm ") { // their command, menu entry and "Disable Sleep" too
			t.Errorf("ran %q", c)
		}
	}
	if data, err := os.ReadFile(serviceUnitPath); err != nil || string(data) != theirs {
		t.Errorf("%v, their service file is now\n%s", err, data)
	}
	if fileExists(config.ConfigFilePath()) {
		t.Error("what is ours is not removed")
	}
	writeUserUnit(t) // which removes theirs
	if err := errors.Join(os.MkdirAll(filepath.Dir(serviceUnitPath), 0o755), os.WriteFile(serviceUnitPath, []byte(theirs), 0o600)); err != nil {
		t.Fatal(err)
	}
	if DetectServiceScope() != ScopeUser {
		t.Error("ours is the one of this account, also while it is stopped")
	}
}
