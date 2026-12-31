package tailscale

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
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
			if err := m.Start(nil, &config.Config{TailscaleHTTPS: tt.https}); err != nil {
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
	m.keep(new(tsnet.Server), ln, "http")
	if ln.Close() == nil || len(m.listeners) != 0 || m.scheme != "" {
		t.Error("it is still open")
	}
}

// A login that is given up leaves remote access as it is saved: off, also with a saved key.
func TestALoginThatIsGivenUpSwitchesNothingOn(t *testing.T) {
	for name, on := range map[string]bool{"off": false, "on": true} {
		t.Run(name, func(t *testing.T) {
			m := NewLonelyManager(t)
			saved := &config.Config{TailscaleEnabled: on, TailscaleAuthKey: "tskey-auth-example"}
			if err := m.Start(http.NotFoundHandler(), &config.Config{TailscaleEnabled: true}); err != nil {
				t.Fatal(err)
			}
			m.beginLogin(func(string) error { return nil })
			m.CancelLogin(http.NotFoundHandler(), func() *config.Config { return saved })
			if m.IsRunning() != on {
				t.Errorf("a node runs: %v", m.IsRunning())
			}
		})
	}
}

// Whoever starts or stops the node waits for whoever does so already. None of them hangs, and
// afterwards the node stops, as it has to when the server does.
func TestTwoThatChangeTheNodeAtOnce(t *testing.T) {
	cfg := &config.Config{TailscaleEnabled: true, TailscaleHTTPS: true}
	update := func(m *Manager) func() {
		return func() {
			_ = m.Update(http.NotFoundHandler(), false, func() (*config.Config, error) { return cfg, nil })
		}
	}
	stop := func(m *Manager) func() { return m.Stop }
	login := func(m *Manager) func() {
		l := currentLogin{m, m.login.gen}
		return func() { _ = l.RestartForceLogin() }
	}
	for name, tt := range map[string]struct {
		two  [2]func(*Manager) func()
		runs bool // afterwards
	}{
		"two settings":                                {[2]func(*Manager) func(){update, update}, true},
		"a login without a link, and a setting":       {[2]func(*Manager) func(){login, update}, true},
		"a login without a link, and the server ends": {[2]func(*Manager) func(){login, stop}, false},
		"a setting, and the server ends":              {[2]func(*Manager) func(){update, stop}, false},
	} {
		t.Run(name, func(t *testing.T) {
			m := NewLonelyManager(t)
			for round := range 50 {
				if err := m.Start(http.NotFoundHandler(), cfg); err != nil {
					t.Fatal(err)
				}
				one, other := tt.two[0](m), tt.two[1](m)
				var both sync.WaitGroup
				both.Go(one)
				both.Go(other)
				ends(t, round, both.Wait)
				if tt.runs && !m.IsRunning() {
					t.Fatalf("round %d: no node runs", round)
				}
				ends(t, round, m.Stop)
				if m.IsRunning() {
					t.Fatalf("round %d: a node runs", round)
				}
			}
		})
	}
}

// ends fails when do takes longer than systemd gives a server to stop.
func ends(t *testing.T, round int, do func()) {
	t.Helper()
	ended := make(chan struct{})
	go func() { do(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(15 * time.Second):
		t.Fatalf("round %d: it does not end", round)
	}
}

// Somebody approves a login and somebody else gives it up, or switches remote access off, in
// the same moment. Whatever comes first: the node runs if the settings say so, and off is off.
func TestALoginThatIsApprovedJustThen(t *testing.T) {
	prev := DefaultLoginTimings
	DefaultLoginTimings.Poll = 100 * time.Microsecond
	t.Cleanup(func() { DefaultLoginTimings = prev })
	for name, off := range map[string]bool{"given up": false, "switched off": true} {
		t.Run(name, func(t *testing.T) {
			m, approved := NewLonelyManager(t), 0
			for round := range 100 {
				settings := &config.Config{} // like the file: whoever changes it holds the lock of the node
				saved, now, ended := false, make(chan struct{}), make(chan struct{})
				begin := sync.OnceFunc(func() { close(now) })
				save := func(string) error {
					if round%2 == 0 { // the other one comes while it is being saved
						begin()
					}
					saved, settings = true, &config.Config{TailscaleEnabled: true}
					return nil
				}
				if err := m.Login(http.NotFoundHandler(), func() *config.Config { return settings }, false, save); err != nil {
					t.Fatal(err)
				}
				go func() { m.LoginEnded(); close(ended) }()
				var both sync.WaitGroup
				both.Go(func() {
					defer begin()
					for i := 0; ; i++ {
						if round%2 == 1 && i == round*500 { // or a little later each time
							begin()
						}
						select {
						case <-ended:
							return
						default:
							m.SetBackendState(StateRunning) // approved
						}
					}
				})
				both.Go(func() {
					<-now
					if !off {
						m.CancelLogin(http.NotFoundHandler(), func() *config.Config { return settings })
						return
					}
					_ = m.Update(http.NotFoundHandler(), false, func() (*config.Config, error) {
						settings = &config.Config{}
						return settings, nil
					})
				})
				ends(t, round, both.Wait)
				if saved {
					approved++
				}
				if m.IsRunning() != settings.TailscaleEnabled || off && settings.TailscaleEnabled {
					t.Fatalf("round %d: the settings say on: %v, a node runs: %v", round, settings.TailscaleEnabled, m.IsRunning())
				}
			}
			t.Logf("%d of 100 were approved before", approved)
		})
	}
}

// A login starts with the settings as they are when its turn comes, and without a saved key.
func TestALoginUsesTheSettingsOfNow(t *testing.T) {
	m := NewLonelyManager(t)
	saved := &config.Config{TailscaleHostname: "cloudvault-home", TailscaleAuthKey: "tskey-auth-example"}
	err := m.Login(http.NotFoundHandler(), func() *config.Config {
		if m.op.TryLock() {
			m.op.Unlock()
			t.Error("somebody else may change them now")
		}
		return saved
	}, false, func(string) error { return nil })
	if err != nil || m.Status().MagicDNS != "cloudvault-home" || m.server.AuthKey != "" || saved.TailscaleAuthKey == "" || saved.TailscaleEnabled {
		t.Errorf("%v, name %q, key %q, saved %+v", err, m.Status().MagicDNS, m.server.AuthKey, saved)
	}
}

// Somebody approves the login, and it cannot be saved: the settings go on saying off.
func TestAnApprovalThatCannotBeSavedStopsTheNode(t *testing.T) {
	m := NewLonelyManager(t)
	if err := m.Login(http.NotFoundHandler(), func() *config.Config { return &config.Config{} }, false, func(string) error { return errors.New("the disk is full") }); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { m.LoginEnded(); close(ended) }()
	for waits := true; waits; {
		select {
		case <-ended:
			waits = false
		default:
			m.SetBackendState(StateRunning)
		}
	}
	if _, says := m.LoginProgress(); m.IsRunning() || !strings.Contains(says, "the disk is full") {
		t.Errorf("a node runs: %v, and it says %q", m.IsRunning(), says)
	}
}

// A node that has been stopped still says its link.
func TestTheLinkOfAStoppedNode(t *testing.T) {
	m := NewLonelyManager(t)
	if err := m.Start(http.NotFoundHandler(), &config.Config{}); err != nil {
		t.Fatal(err)
	}
	old := m.server
	m.Stop()
	old.UserLogf("To start this tsnet server, go to: %s", "https://login.tailscale.com/a/example")
	if st := m.Status(); st.AuthURL != "" {
		t.Errorf("stopped, it says %s", st.AuthURL)
	}
}
