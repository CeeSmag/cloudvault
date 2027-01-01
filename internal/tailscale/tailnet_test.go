package tailscale

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"tailscale.com/tailcfg"
	"tailscale.com/tstest/integration/testcontrol"

	"cloudvault/internal/config"
)

// until looks at the node until it is as wanted.
func until(t *testing.T, m *Manager, what string, is func(LiveInfo) bool) LiveInfo {
	t.Helper()
	tick, end := time.NewTicker(20*time.Millisecond), time.Now().Add(30*time.Second)
	defer tick.Stop()
	for ; !is(m.Status()); <-tick.C {
		if time.Now().After(end) {
			t.Fatalf("not %s: %+v", what, m.Status())
		}
	}
	return m.Status()
}

// connected starts the node and approves its login.
func connected(t *testing.T, m *Manager, control *testcontrol.Server, https bool) LiveInfo {
	t.Helper()
	if err := m.Start(http.NotFoundHandler(), &config.Config{TailscaleHTTPS: https}); err != nil {
		t.Fatal(err)
	}
	if link := until(t, m, "waiting for its login", func(s LiveInfo) bool { return s.AuthURL != "" }).AuthURL; !control.CompleteAuth(link) {
		t.Fatalf("%s approves nothing", link)
	}
	return until(t, m, "connected", func(s LiveInfo) bool { return s.Connected })
}

// The address is the one that is served, as it is served. An account that gives no
// certificates has none, and the cloud is not served without one unless somebody says so.
func TestTheAddressIsTheOneThatIsServed(t *testing.T) {
	for name, tt := range map[string]struct {
		https  bool
		domain string
		url    string
	}{
		"https":                 {true, "example.ts.net", "https://cloudvault.example.ts.net"},
		"http":                  {false, "example.ts.net", "http://cloudvault.example.ts.net"},
		"https, no certificate": {true, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel() // each of them looks for a relay for 5 seconds
			m, control := NewTailnetManager(t, tt.domain)
			if st := connected(t, m, control, tt.https); st.ServeURL != tt.url || st.ServeActive != (tt.url != "") {
				t.Errorf("%q, served: %v", st.ServeURL, st.ServeActive)
			}
		})
	}
}

// Somebody switches HTTPS on in the account, as Action Required says: that is enough.
func TestTheAddressComesWithTheCertificate(t *testing.T) {
	t.Parallel()
	m, control := NewTailnetManager(t, "example.ts.net")
	switched := make(chan struct{})
	switchOn := sync.OnceFunc(func() { close(switched) })
	t.Cleanup(switchOn)
	control.ModifyFirstMapResponse = func(res *tailcfg.MapResponse, _ *tailcfg.MapRequest) {
		if res.DNSConfig != nil {
			res.DNSConfig.CertDomains = nil // it is not switched on yet
		}
	}
	control.HoldMapRequest = func(req *tailcfg.MapRequest) func() {
		if !req.Stream { // what the node tells of itself would bring the next answer
			<-switched
		}
		return nil
	}
	if st := connected(t, m, control, true); st.ServeURL != "" {
		t.Fatalf("without a certificate it is at %q", st.ServeURL)
	}
	switchOn()
	until(t, m, "served", func(s LiveInfo) bool { return s.ServeURL == "https://cloudvault.example.ts.net" })
}
