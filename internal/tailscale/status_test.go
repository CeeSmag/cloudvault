package tailscale

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"tailscale.com/envknob"
	"tailscale.com/net/netns"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
	"cloudvault/internal/rows"
)

// TestMain points HOME and the XDG folders at a temporary directory (the
// client writes a session key there) and never runs the host's tailscale.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "cloudvault-tailscale-test-home-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "TestMain:", err)
		os.Exit(1)
	}
	for k, v := range map[string]string{
		"HOME":            dir,
		"XDG_CONFIG_HOME": filepath.Join(dir, ".config"),
		"XDG_DATA_HOME":   filepath.Join(dir, ".local", "share"),
		"XDG_CACHE_HOME":  filepath.Join(dir, ".cache"),
		"XDG_STATE_HOME":  filepath.Join(dir, ".local", "state"),
		"TMPDIR":          dir,
		"SUDO_USER":       "",
		"DISPLAY":         "",
		"WAYLAND_DISPLAY": "",
	} {
		if err := os.Setenv(k, v); err != nil {
			fmt.Fprintln(os.Stderr, "TestMain:", err)
			os.Exit(1)
		}
	}
	// The nodes of the tests send no logs, ask no router for a port and stay on this computer.
	envknob.SetNoLogsNoSupport()
	envknob.Setenv("TS_DISABLE_PORTMAPPER", "true")
	netns.SetEnabled(false)
	code := m.Run()
	_ = os.RemoveAll(dir) // best effort: a leftover temp dir is harmless
	os.Exit(code)
}

// fakeServer stands in for the local CloudVault server's Tailscale API.
type fakeServer struct {
	mu     sync.Mutex
	status int
	body   string
	posted []string
	sent   localapi.TailscaleUpdate // the last one
}

func startFake(t *testing.T, tailscaleEnabled bool) (*fakeServer, config.Config) {
	t.Helper()
	fs := &fakeServer{status: http.StatusOK,
		body: `{"enabled":true,"connected":true,"ip":"192.0.2.5","hostname":"cloudvault","serve_active":true,"peers_count":1,"peers_list":["cloudvault [Embedded]"],"backend_state":"Running","login_method":"auth_key"}`}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		if r.Method == http.MethodPost && fs.status == http.StatusOK {
			fs.posted, fs.sent = append(fs.posted, r.URL.Path), localapi.TailscaleUpdate{}
			_ = json.NewDecoder(r.Body).Decode(&fs.sent)
			_, _ = w.Write([]byte(`{"hostname":"cloudvault-office"}`))
			return
		}
		w.WriteHeader(fs.status)
		_, _ = w.Write([]byte(fs.body))
	}))
	t.Cleanup(srv.Close)
	cfg := *config.DefaultConfig()
	cfg.MasterPassword = "test-password"
	cfg.ListenAddr = strings.TrimPrefix(srv.URL, "http://")
	cfg.TailscaleEnabled = tailscaleEnabled
	if err := config.SaveConfig(&cfg); err != nil {
		t.Fatal(err)
	}
	return fs, cfg
}

func TestReadFromTheServer(t *testing.T) {
	_, cfg := startFake(t, true)
	st := Read(t.Context(), cfg)
	if st.Err != "" || !st.LoggedIn || st.LoginMethod != "Auth key" {
		t.Fatalf("status: %+v", st)
	}
	if !st.Mesh.Connected || st.Service.IP != "192.0.2.5" || !st.Mesh.ServeActive || st.Mesh.PeersCount != 1 {
		t.Fatalf("mesh: %+v", st.Mesh)
	}
}

func TestReadFallsBackWhenTheServerRefuses(t *testing.T) {
	fs, cfg := startFake(t, true)
	fs.mu.Lock()
	fs.status = http.StatusUnauthorized
	fs.mu.Unlock()
	st := Read(t.Context(), cfg)
	if !strings.Contains(st.Err, "still uses the old password") || st.LoggedIn || st.Mesh.Connected || st.Mesh.ServeURL != "" {
		t.Fatalf("a refused request says nothing about the node: %+v", st)
	}
}

func TestSetNameSendsItToTheServer(t *testing.T) {
	fs, _ := startFake(t, true)
	msg, err := (Remote{}).SetName(t.Context(), "Office")
	if err != nil || !strings.Contains(msg, "cloudvault-office") || !strings.Contains(msg, "in use now") {
		t.Fatalf("SetName: %q %v", msg, err)
	}
	if got := config.LoadConfig().TailscaleHostname; got != "cloudvault-office" {
		t.Fatalf("saved %q", got)
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.posted) != 1 || fs.posted[0] != "/api/system/tailscale" {
		t.Fatalf("posted %v", fs.posted)
	}
}

// While the node is off, or the server away, no address is said to lead to the cloud,
// whatever is saved: neither that of the last time nor the computer's own.
func TestNoAddressWhileRemoteAccessIsOff(t *testing.T) {
	fs, cfg := startFake(t, false)
	cfg.TailscaleAuthKey = "tskey-auth-example"
	fs.mu.Lock()
	fs.body = `{"enabled":false,"has_auth_key":true,"serve_url":"https://cloudvault.example.ts.net","peers_count":1,"backend_state":"Stopped"}`
	fs.mu.Unlock()
	if st := Read(t.Context(), cfg); !reflect.DeepEqual(st.Mesh, Mesh{}) || st.LoggedIn {
		t.Errorf("off: %+v", st.Mesh)
	}
	cfg.TailscaleEnabled, cfg.ListenAddr = true, "127.0.0.1:1"
	if st := Read(t.Context(), cfg); !reflect.DeepEqual(st.Mesh, Mesh{}) || st.Err == "" {
		t.Errorf("away: %+v", st.Mesh)
	}
}

// A server that answers says whether remote access is on, whatever was saved without it, and
// the switch changes what is shown.
func TestTheServerKnowsWhetherRemoteAccessIsOn(t *testing.T) {
	for name, on := range map[string]bool{"on, and off is saved": true, "off, and on is saved": false} {
		t.Run(name, func(t *testing.T) {
			fs, cfg := startFake(t, !on)
			fs.mu.Lock()
			fs.body = fmt.Sprintf(`{"enabled":%v}`, on)
			fs.mu.Unlock()
			if st := Read(t.Context(), cfg); st.Enabled != on {
				t.Errorf("it says %v", st.Enabled)
			}
			if _, err := (Remote{}).Toggle(t.Context()); err != nil {
				t.Fatal(err)
			}
			fs.mu.Lock()
			defer fs.mu.Unlock()
			if fs.sent.Enabled == nil || *fs.sent.Enabled == on || config.LoadConfig().TailscaleEnabled == on {
				t.Errorf("switched to %+v, saved %v", fs.sent.Enabled, config.LoadConfig().TailscaleEnabled)
			}
		})
	}
}

// Logging out takes a saved key along, and a login with a new key does not.
func TestWhatBecomesOfTheSavedKey(t *testing.T) {
	const key, other = "tskey-auth-example", "tskey-auth-other"
	fs, cfg := startFake(t, true)
	cfg.TailscaleAuthKey = key
	if err := config.SaveConfig(&cfg); err != nil {
		t.Fatal(err)
	}
	sent := func() (string, bool) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		if fs.sent.AuthKey == nil {
			t.Fatal("no key was sent, so the server keeps its own")
		}
		return *fs.sent.AuthKey, fs.sent.ResetNode
	}
	if _, err := (Remote{}).Forget(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, reset := sent(); got != "" || !reset {
		t.Errorf("logged out: key %q, reset %v", got, reset)
	}
	if _, err := (Remote{}).ReplaceAuthKey(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	if got, reset := sent(); got != other || !reset || config.LoadConfig().TailscaleAuthKey != other {
		t.Errorf("another key: sent %q, reset %v, saved %q", got, reset, config.LoadConfig().TailscaleAuthKey)
	}

	fs.mu.Lock()
	fs.status = http.StatusInternalServerError
	fs.mu.Unlock()
	if _, err := (Remote{}).Forget(t.Context()); err == nil || config.LoadConfig().TailscaleAuthKey != other {
		t.Errorf("not logged out: %v, saved %q", err, config.LoadConfig().TailscaleAuthKey)
	}
	if err := config.Update(func(c *config.Config) { c.ListenAddr = "127.0.0.1:1" }); err != nil {
		t.Fatal(err)
	}
	if _, err := (Remote{}).Forget(t.Context()); err != nil || config.LoadConfig().TailscaleAuthKey != "" {
		t.Errorf("without a server: %v, saved %q", err, config.LoadConfig().TailscaleAuthKey)
	}
}

// What a running server refused is saved, and no success.
func TestASettingThatTheServerRefuses(t *testing.T) {
	fs, _ := startFake(t, false)
	fs.mu.Lock()
	fs.status = http.StatusUnauthorized
	fs.mu.Unlock()
	msg, err := (Remote{}).Toggle(t.Context())
	if err == nil || !strings.Contains(err.Error(), "not in use yet") || !strings.Contains(err.Error(), rows.Restart) {
		t.Fatalf("%q %v", msg, err)
	}
	if !config.LoadConfig().TailscaleEnabled {
		t.Fatal("it is not saved")
	}
}

func TestActionsWhileTheServiceIsDown(t *testing.T) {
	cfg := *config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:1"
	if err := config.SaveConfig(&cfg); err != nil {
		t.Fatal(err)
	}
	msg, err := (Remote{}).ToggleHTTPS(t.Context())
	if err != nil || !strings.Contains(msg, "from the next start") {
		t.Fatalf("%q %v", msg, err)
	}
	if config.LoadConfig().TailscaleHTTPS == cfg.TailscaleHTTPS {
		t.Fatal("the toggle is saved")
	}
	if _, err := (Remote{}).Login(t.Context()); err == nil {
		t.Fatal("login needs the service")
	}
	if _, err := (Remote{}).SetAuthKey(t.Context(), ""); err == nil {
		t.Fatal("an empty key is refused")
	}
	if msg, _ := (Remote{}).SetAuthKey(t.Context(), "tskey-auth-example"); !strings.Contains(msg, "The key is saved") || !config.LoadConfig().TailscaleEnabled {
		t.Fatalf("key: %q", msg)
	}
	if msg, _ := (Remote{}).SetAuthKey(t.Context(), "clear"); !strings.Contains(msg, "is removed") || config.LoadConfig().TailscaleAuthKey != "" {
		t.Fatalf("clear: %q", msg)
	}
	if _, err := (Remote{}).SetName(t.Context(), "!!!"); err == nil {
		t.Fatal("a bad name is refused")
	}
}

func TestLoginMethodAndLegacyStatus(t *testing.T) {
	t.Parallel()
	if !(ServiceStatus{Connected: true}).LoggedIn() {
		t.Fatal("a connected node from an older service counts as logged in")
	}
	if (ServiceStatus{Connected: true, BackendState: StateNeedsLogin}).LoggedIn() {
		t.Fatal("NeedsLogin is not logged in")
	}
	for method, want := range map[string]string{
		"auth_key": "Auth key", "interactive": "QR code / web link", "web_link": "Web link", "": "Not recorded",
	} {
		if got := loginMethodText(method, false); !strings.Contains(got, want) {
			t.Errorf("%q -> %q", method, got)
		}
	}
}
