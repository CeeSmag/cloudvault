package tailscale_test

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
	node := tailscale.NewLonelyManager(t)
	client := serverOf(t, node, config.Update)
	if _, err := client.UpdateTailscale(t.Context(), *config.LoadConfig(), localapi.TailscaleUpdate{AuthKey: new(savedKey)}); err != nil {
		t.Fatal(err)
	}
	return node, client
}

// serverOf has remote access off. It saves its settings with save.
func serverOf(t *testing.T, node *tailscale.Manager, save func(func(*config.Config)) error) *localapi.Client {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	st, err := storage.New(storage.Options{RootDir: filepath.Join(home, "files"), TrashDir: filepath.Join(home, "trash")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg, signer := config.DefaultConfig(), auth.NewManager()
	cfg.MasterPassword = "test-password"
	// Both sides sign with the same key and the same saved password.
	if err := errors.Join(signer.Init(), config.SaveConfig(cfg)); err != nil {
		t.Fatal(err)
	}
	api, err := api.NewServer(api.ServerOptions{Storage: st, AuthManager: signer, Tailscale: node, Config: cfg, OnUpdateConfig: save})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(api.CloseMedia)
	srv := httptest.NewServer(api.Routes())
	t.Cleanup(srv.Close)
	if err := config.Update(func(c *config.Config) { c.ListenAddr = strings.TrimPrefix(srv.URL, "http://") }); err != nil {
		t.Fatal(err)
	}
	return localapi.NewClient(localapi.WithHTTPClient(srv.Client()))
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
			if err := client.TailscaleLogin(t.Context(), time.Minute, *config.LoadConfig(), localapi.TailscaleLoginRequest{}); err != nil {
				t.Fatal(err)
			}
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

// Somebody logs in, and switches remote access off again.
func TestALoginFromBeginningToEnd(t *testing.T) {
	node, control := tailscale.NewTailnetManager(t, "example.ts.net")
	client := serverOf(t, node, config.Update)
	status := func(what string, is func(tailscale.Status) bool) tailscale.Status {
		tick, end := time.NewTicker(20*time.Millisecond), time.Now().Add(30*time.Second)
		defer tick.Stop()
		for {
			st := tailscale.ReadWith(t.Context(), *config.LoadConfig(), client)
			if is(st) {
				return st
			}
			if time.Now().After(end) {
				t.Fatalf("not %s: %+v", what, st)
			}
			<-tick.C
		}
	}
	if err := client.TailscaleLogin(t.Context(), time.Minute, *config.LoadConfig(), localapi.TailscaleLoginRequest{}); err != nil {
		t.Fatal(err)
	}
	link := status("waiting", func(st tailscale.Status) bool { return st.Service.AuthURL != "" })
	if link.Enabled || !control.CompleteAuth(link.Service.AuthURL) {
		t.Fatalf("before the approval: %+v", link)
	}
	st := status("logged in", func(st tailscale.Status) bool { return st.Enabled && !st.Service.LoginActive })
	if saved := config.LoadConfig(); !saved.TailscaleEnabled || st.Mesh.ServeURL != "https://cloudvault.example.ts.net" {
		t.Errorf("saved: %v, address %q", saved.TailscaleEnabled, st.Mesh.ServeURL)
	}
	if msg, err := (tailscale.Remote{API: client}).Toggle(t.Context()); err != nil || config.LoadConfig().TailscaleEnabled {
		t.Fatalf("%q %v", msg, err)
	}
	if st := status("off", func(st tailscale.Status) bool { return !st.Enabled }); st.Mesh.ServeURL != "" || node.IsRunning() {
		t.Errorf("off: %+v", st)
	}
}

// The login is approved, and writes "on" into the settings on a slow disk. Remote access is
// switched off meanwhile: that comes after it, and stays.
func TestOffWhileALoginIsBeingSaved(t *testing.T) {
	writes, write := make(chan struct{}), make(chan struct{})
	node := tailscale.NewLonelyManager(t)
	client := serverOf(t, node, func(change func(*config.Config)) error {
		var c config.Config
		if change(&c); c.TailscaleLoginMethod != "" {
			close(writes)
			<-write
		}
		return config.Update(change)
	})
	if err := client.TailscaleLogin(t.Context(), time.Minute, *config.LoadConfig(), localapi.TailscaleLoginRequest{}); err != nil {
		t.Fatal(err)
	}
	for saving := false; !saving; {
		node.SetBackendState(tailscale.StateRunning) // approved
		select {
		case <-writes:
			saving = true
		default:
		}
	}
	answer := make(chan error)
	go func() {
		_, err := client.UpdateTailscale(context.Background(), *config.LoadConfig(), localapi.TailscaleUpdate{Enabled: new(false)})
		answer <- err
	}()
	close(write)
	if err := <-answer; err != nil {
		t.Fatal(err)
	}
	if saved := config.LoadConfig(); saved.TailscaleEnabled || node.IsRunning() {
		t.Errorf("switched off, and saved as on: %v, a node runs: %v", saved.TailscaleEnabled, node.IsRunning())
	}
}

// Two settings of remote access at once, such as Safe Address in the dashboard and a command:
// both are answered and saved, and the server still stops.
func TestTwoSettingsOfRemoteAccessAtOnce(t *testing.T) {
	node, client := server(t)
	for round := range 25 {
		https, name := round%2 == 0, fmt.Sprintf("cloudvault-%d", round)
		answers := make(chan error, 2)
		for _, update := range []localapi.TailscaleUpdate{{HTTPS: &https}, {Hostname: &name}} {
			go func() {
				_, err := client.UpdateTailscale(context.Background(), *config.LoadConfig(), update)
				answers <- err
			}()
		}
		if err := errors.Join(<-answers, <-answers); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		if saved := config.LoadConfig(); saved.TailscaleHTTPS != https || saved.TailscaleHostname != name || !node.IsRunning() {
			t.Fatalf("round %d: https %v, name %q, a node runs: %v", round, saved.TailscaleHTTPS, saved.TailscaleHostname, node.IsRunning())
		}
	}
	node.Stop()
}

// Neither does one that cannot be saved: the node goes on as before, and the server says so.
func TestAnUpdateThatCannotBeSavedChangesNothing(t *testing.T) {
	var full atomic.Bool
	node := tailscale.NewLonelyManager(t)
	client := serverOf(t, node, func(change func(*config.Config)) error {
		if full.Load() {
			return errors.New("the disk is full")
		}
		return config.Update(change)
	})
	if _, err := client.UpdateTailscale(t.Context(), *config.LoadConfig(), localapi.TailscaleUpdate{Enabled: new(true)}); err != nil {
		t.Fatal(err)
	}
	full.Store(true)
	if _, err := client.UpdateTailscale(t.Context(), *config.LoadConfig(), localapi.TailscaleUpdate{Enabled: new(false)}); err == nil {
		t.Error("nobody says that it was not saved")
	}
	if st, err := client.GetTailscale(t.Context(), *config.LoadConfig()); err != nil || !st.Enabled || !node.IsRunning() {
		t.Errorf("it says on: %v (%v), a node runs: %v", st.Enabled, err, node.IsRunning())
	}
}

// A name that is refused changes nothing, and nobody sees half of it.
func TestARefusedUpdateChangesNothing(t *testing.T) {
	_, client := server(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			if _, err := client.UpdateTailscale(context.Background(), *config.LoadConfig(), localapi.TailscaleUpdate{Enabled: new(false), Hostname: new("!!!")}); err == nil {
				t.Error("the name is not refused")
			}
		}
	}()
	for range 100 {
		if st, err := client.GetTailscale(t.Context(), *config.LoadConfig()); err != nil || !st.Enabled {
			t.Fatalf("refused, and the server says on: %v (%v)", st.Enabled, err)
		}
	}
	<-done
}
