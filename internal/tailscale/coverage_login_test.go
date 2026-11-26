package tailscale

import (
	"testing"

	"cloudvault/internal/config"
)

func TestLoginController_NilAndCancelFlows(t *testing.T) {
	// Nil manager safety across all login controller methods
	var nilMgr *Manager
	if active, errStr := nilMgr.LoginProgress(); active || errStr != "" {
		t.Fatalf("nil LoginProgress = (%v, %q)", active, errStr)
	}
	nilMgr.MarkLoginLinkOpened()
	nilMgr.CancelLogin(true, nil, nil)

	// BeginLogin, MarkLoginLinkOpened, CancelLogin with restore=false and restore=true
	mgr := NewManager(ManagerOptions{StateDir: t.TempDir()})
	defer mgr.Stop()

	mgr.BeginLogin(true, func(string, bool) error { return nil })
	mgr.MarkLoginLinkOpened()
	if active, _ := mgr.LoginProgress(); !active {
		t.Fatal("expected LoginProgress active=true right after BeginLogin")
	}
	mgr.CancelLogin(true, nil, func() *config.Config { return config.DefaultConfig() })
	if active, errStr := mgr.LoginProgress(); active || errStr != "" {
		t.Fatalf("after CancelLogin = (%v, %q)", active, errStr)
	}
	// Second CancelLogin when inactive is a clean no-op
	mgr.CancelLogin(true, nil, nil)
	mgr.login.wg.Wait()
}
