package tailscale

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"cloudvault/internal/config"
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
	hostTailscale = func(context.Context, ...string) ([]byte, error) { return nil, errors.New("tailscale blocked in tests") }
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
}

func startFake(t *testing.T, tailscaleEnabled bool) (*fakeServer, config.Config) {
	t.Helper()
	fs := &fakeServer{status: http.StatusOK,
		body: `{"enabled":true,"connected":true,"ip":"192.0.2.5","hostname":"cloudvault","serve_active":true,"peers_count":1,"peers_list":["cloudvault [Embedded]"],"backend_state":"Running","login_method":"auth_key"}`}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		if r.Method == http.MethodPost {
			fs.posted = append(fs.posted, r.URL.Path)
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
	if !st.Mesh.Connected || st.Mesh.IP != "192.0.2.5" || !st.Mesh.ServeActive || st.Mesh.PeersCount != 1 {
		t.Fatalf("mesh: %+v", st.Mesh)
	}
}

func TestReadFallsBackWhenTheServerRefuses(t *testing.T) {
	fs, cfg := startFake(t, true)
	fs.mu.Lock()
	fs.status = http.StatusUnauthorized
	fs.mu.Unlock()
	st := Read(t.Context(), cfg)
	if !st.StalePassword || st.LoggedIn || st.Mesh.Connected || st.Mesh.IP != "Daemon stopped" {
		t.Fatalf("a refused request falls back to the saved settings: %+v", st)
	}
}

func TestSetNameSendsItToTheServer(t *testing.T) {
	fs, _ := startFake(t, true)
	msg, err := (Remote{}).SetName(t.Context(), "Office")
	if err != nil || !strings.Contains(msg, "cloudvault-office") || !strings.Contains(msg, "The node restarted") {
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

func TestActionsWhileTheServiceIsDown(t *testing.T) {
	cfg := *config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:1"
	if err := config.SaveConfig(&cfg); err != nil {
		t.Fatal(err)
	}
	msg, err := (Remote{}).ToggleHTTPS(t.Context())
	if err != nil || !strings.Contains(msg, "applies when the service starts") {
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
	if msg, _ := (Remote{}).SetAuthKey(t.Context(), "tskey-auth-example"); !strings.Contains(msg, "Auth key saved") || !config.LoadConfig().TailscaleEnabled {
		t.Fatalf("key: %q", msg)
	}
	if msg, _ := (Remote{}).SetAuthKey(t.Context(), "clear"); !strings.Contains(msg, "cleared") || config.LoadConfig().TailscaleAuthKey != "" {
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

func TestMaskKey(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"": "", "short": "*****", "tskey-auth-abcdefgh1234": "tskey-au******1234"} {
		if got := maskKey(in); got != want {
			t.Errorf("maskKey(%q) = %q, want %q", in, got, want)
		}
	}
}
