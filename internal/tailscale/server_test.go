package tailscale_test

import (
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/api"
	"cloudvault/internal/api/localapi"
	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/storage"
	"cloudvault/internal/tailscale"
)

const savedKey = "tskey-auth-example"

// server is the real server with a real node that runs and has a saved key, and what the
// dashboard and the command line reach it with.
func server(t *testing.T) (*tailscale.Manager, *localapi.Client) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	st, err := storage.New(storage.Options{RootDir: filepath.Join(home, "files"), TrashDir: filepath.Join(home, "trash")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg, signer, node := config.DefaultConfig(), auth.NewManager(), tailscale.NewLonelyManager(t)
	cfg.MasterPassword, cfg.TailscaleEnabled, cfg.TailscaleAuthKey = "test-password", true, savedKey
	// Both sides sign with the same key and the same saved password.
	if err := errors.Join(signer.Init(), config.SaveConfig(cfg)); err != nil {
		t.Fatal(err)
	}
	api, err := api.NewServer(api.ServerOptions{Storage: st, AuthManager: signer, Tailscale: node, Config: cfg, OnUpdateConfig: config.Update})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(api.CloseMedia)
	handler := api.Routes()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	if err := errors.Join(node.Start(handler, cfg, false),
		config.Update(func(c *config.Config) { c.ListenAddr = strings.TrimPrefix(srv.URL, "http://") })); err != nil {
		t.Fatal(err)
	}
	return node, localapi.NewClient(localapi.WithHTTPClient(srv.Client()))
}

// Off is off, at once and in the running server, whatever else is saved.
func TestRemoteAccessThatIsSwitchedOff(t *testing.T) {
	key, name, https, off := savedKey, "cloudvault", true, false
	for who, update := range map[string]localapi.TailscaleUpdate{
		"the command line": {Enabled: &off},
		"the dashboard":    {AuthKey: &key, Enabled: &off, Hostname: &name, HTTPS: &https},
		"config set":       {Enabled: &off, Hostname: &name, HTTPS: &https},
	} {
		t.Run(who, func(t *testing.T) {
			node, client := server(t)
			node.BeginLogin(false, func(string, bool) error { t.Error("switched on again"); return nil })
			for _, update := range []localapi.TailscaleUpdate{update, {HTTPS: &off}} { // and another setting leaves it off
				if _, err := client.UpdateTailscale(t.Context(), *config.LoadConfig(), update); err != nil {
					t.Fatal(err)
				}
				if waits, _ := node.LoginProgress(); waits || node.IsRunning() {
					t.Errorf("a login waits: %v, the node runs: %v", waits, node.IsRunning())
				}
			}
			if saved := config.LoadConfig(); saved.TailscaleEnabled || saved.TailscaleAuthKey != savedKey {
				t.Errorf("saved: %v, key %q", saved.TailscaleEnabled, saved.TailscaleAuthKey)
			}
		})
	}
}

// A key that stays would log in again by itself. Remote access stays on, and waits for a login.
func TestLoggingOutForgetsTheKey(t *testing.T) {
	node, client := server(t)
	if msg, err := (tailscale.Remote{API: client}).Forget(t.Context()); err != nil {
		t.Fatalf("%q %v", msg, err)
	}
	if saved := config.LoadConfig(); saved.TailscaleAuthKey != "" || !saved.TailscaleEnabled || !node.IsRunning() {
		t.Errorf("key %q, on: %v, the node runs: %v", saved.TailscaleAuthKey, saved.TailscaleEnabled, node.IsRunning())
	}
	if st, err := client.GetTailscale(t.Context(), *config.LoadConfig()); err != nil || st.HasAuthKey {
		t.Errorf("the server still has the key: %v %v", st.HasAuthKey, err)
	}
}
