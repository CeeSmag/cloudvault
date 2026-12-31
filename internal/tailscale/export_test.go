package tailscale

import (
	"net/http/httptest"
	"testing"

	"tailscale.com/tailcfg"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

// NewLonelyManager is a Manager for tests: its node is a real one, and its Tailscale is a
// port of this computer where nothing answers. So it never logs in, and asks nobody else.
func NewLonelyManager(t *testing.T) *Manager {
	t.Helper()
	m := NewManager(ManagerOptions{StateDir: t.TempDir()})
	m.controlURL = "http://127.0.0.1:1"
	t.Cleanup(m.Stop)
	return m
}

// NewTailnetManager is one whose Tailscale is there, on this computer. A node logs in once
// CompleteAuth is called with its link. domain is that of the account, which gives
// certificates for it; "" is an account that gives none.
func NewTailnetManager(t *testing.T, domain string) (*Manager, *testcontrol.Server) {
	t.Helper()
	control := &testcontrol.Server{
		Logf: logger.Discard, RequireAuth: true, MagicDNSDomain: domain, DNSConfig: &tailcfg.DNSConfig{Proxied: true},
		DERPMap: &tailcfg.DERPMap{Regions: map[tailcfg.DERPRegionID]*tailcfg.DERPRegion{1: {
			RegionID: 1, RegionCode: "test", Nodes: []*tailcfg.DERPNode{{Name: "1", RegionID: 1, HostName: "127.0.0.1", IPv4: "127.0.0.1", IPv6: "none",
				STUNPort: -1, DERPPort: 1, InsecureForTests: true}}, // a relay that is not there will do
		}}},
	}
	control.HTTPTestServer = httptest.NewServer(control)
	t.Cleanup(func() { // after the node
		control.HTTPTestServer.CloseClientConnections()
		control.HTTPTestServer.Close()
	})
	m := NewLonelyManager(t)
	m.controlURL = control.HTTPTestServer.URL
	return m, control
}

// SetBackendState has the node say this until it is asked the next time.
func (m *Manager) SetBackendState(state string) {
	m.mu.Lock()
	m.status.BackendState = state
	m.mu.Unlock()
}

// LoginEnded waits for the login in the background.
func (m *Manager) LoginEnded() { m.login.wg.Wait() }
