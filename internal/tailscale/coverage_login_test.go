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
	nilMgr.Stop()

	// beginLogin, MarkLoginLinkOpened, CancelLogin
	mgr := NewManager(ManagerOptions{StateDir: t.TempDir()})
	defer mgr.Stop()

	mgr.beginLogin(func(string) error { return nil })
	mgr.MarkLoginLinkOpened()
	if active, _ := mgr.LoginProgress(); !active {
		t.Fatal("expected LoginProgress active=true right after beginLogin")
	}
	mgr.CancelLogin(nil, func() *config.Config { return config.DefaultConfig() })
	if active, errStr := mgr.LoginProgress(); active || errStr != "" {
		t.Fatalf("after CancelLogin = (%v, %q)", active, errStr)
	}
	// Second CancelLogin when inactive is a clean no-op
	mgr.CancelLogin(nil, nil)
	mgr.login.wg.Wait()
}
