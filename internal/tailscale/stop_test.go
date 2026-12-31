package tailscale

import (
	"net"
	"net/http"
	"testing"
	"time"

	"tailscale.com/tsnet"

	"cloudvault/internal/config"
)

// A node that waits for its login stops when it is told to, also while it is still
// starting.
func TestANodeThatIsNotLoggedInStops(t *testing.T) {
	for name, tt := range map[string]struct {
		https bool
		ready func(*Manager) bool
	}{
		"at once":       {true, func(*Manager) bool { return true }},
		"with https":    {true, func(m *Manager) bool { return m.Status().BackendState != StateStarting }},
		"without https": {false, func(m *Manager) bool { return m.Status().BackendState != StateStarting }},
	} {
		t.Run(name, func(t *testing.T) {
			m := NewLonelyManager(t)
			if err := m.Start(nil, &config.Config{TailscaleHTTPS: tt.https}, false); err != nil {
				t.Fatal(err)
			}
			for tick, end := time.NewTicker(50*time.Millisecond), time.Now().Add(20*time.Second); !tt.ready(m); <-tick.C {
				if time.Now().After(end) {
					t.Fatal("it never waits for its login")
				}
			}
			ended := make(chan struct{})
			go func() { m.Stop(); close(ended) }()
			select {
			case <-ended:
			case <-time.After(20 * time.Second):
				t.Fatal("it does not stop")
			}
			if st := m.Status(); st.BackendState != StateStopped || st.Connected || st.ServeURL != "" {
				t.Errorf("stopped, it says %+v", st)
			}
		})
	}
}

// A listener that is there only after the stop does not stay.
func TestAListenerThatComesLateIsClosed(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	m := NewLonelyManager(t)
	m.keep(new(tsnet.Server), ln)
	if ln.Close() == nil || len(m.listeners) != 0 {
		t.Error("it is still open")
	}
}

// A login that is given up leaves remote access as it is saved: off, also with a saved key.
func TestALoginThatIsGivenUpSwitchesNothingOn(t *testing.T) {
	for name, on := range map[string]bool{"off": false, "on": true} {
		t.Run(name, func(t *testing.T) {
			m := NewLonelyManager(t)
			saved := &config.Config{TailscaleEnabled: on, TailscaleAuthKey: "tskey-auth-example"}
			if err := m.Start(http.NotFoundHandler(), &config.Config{TailscaleEnabled: true}, false); err != nil {
				t.Fatal(err)
			}
			m.BeginLogin(false, func(string, bool) error { return nil })
			m.CancelLogin(true, http.NotFoundHandler(), func() *config.Config { return saved })
			if m.IsRunning() != on {
				t.Errorf("a node runs: %v", m.IsRunning())
			}
		})
	}
}
