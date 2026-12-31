package tailscale

import (
	"testing"

	"tailscale.com/envknob"
)

// NewLonelyManager is a Manager for tests: its node is a real one, and its Tailscale is a
// port of this computer where nothing answers. So it never logs in, and asks nobody else.
func NewLonelyManager(t *testing.T) *Manager {
	t.Helper()
	envknob.SetNoLogsNoSupport()
	envknob.Setenv("TS_DISABLE_PORTMAPPER", "true")
	m := NewManager(ManagerOptions{StateDir: t.TempDir()})
	m.controlURL = "http://127.0.0.1:1"
	t.Cleanup(m.Stop)
	return m
}
