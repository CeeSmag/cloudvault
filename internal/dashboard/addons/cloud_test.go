package addons

import (
	"errors"
	"testing"

	"github.com/CeeSmag/dashygotui/dashtest"

	"cloudvault/internal/config"
	"cloudvault/internal/dashboard"
	"cloudvault/internal/dashboard/fakebackend"
	"cloudvault/internal/system"
)

// startWith drives the dashboard on a machine that change has made. The steps
// follow from it, as they do outside of tests.
func startWith(t *testing.T, change func(*config.Config, *dashboard.Snapshot, *system.RemoteStatus)) (*dashtest.Driver, *fakebackend.Backend) {
	t.Helper()
	b := fakebackend.New()
	b.SudoOK = true
	b.Update(func(s *dashboard.Snapshot) {
		cfg, remote := config.Config{MasterPassword: "x", StorageDir: s.Service.StorageDir}, system.RemoteStatus{}
		change(&cfg, s, &remote)
		cfg.TailscaleEnabled = cfg.TailscaleEnabled || remote.Connected // the server knows better
		s.Tailscale.Enabled, s.Tailscale.Err, s.Tailscale.LoggedIn = cfg.TailscaleEnabled, remote.Err, remote.Connected
		s.Setup = system.ReadSetup(cfg, s.Service, remote, false)
	})
	return start(t, b), b
}

func stop(s *dashboard.Snapshot, remote *system.RemoteStatus) {
	stopped(s)
	remote.Err = "not running"
}

// Every line of What To Do leads with its key to the row that puts it right.
func TestTodoLeadsToItsRow(t *testing.T) {
	type look = func(*config.Config, *dashboard.Snapshot, *system.RemoteStatus)
	tests := map[string]struct {
		change look
		call   string // what the backend is told then, or
		screen string // what is on the screen
	}{
		"Files folder not found": {func(_ *config.Config, s *dashboard.Snapshot, r *system.RemoteStatus) {
			stop(s, r)
			s.Service.StorageGone, s.Service.StorageProblem = "gone", "no folder"
		}, "", "Where Shall the Files Go?"},
		"No master password": {func(c *config.Config, s *dashboard.Snapshot, r *system.RemoteStatus) {
			stop(s, r)
			c.MasterPassword = ""
		}, "", "Master Password ┌"},
		"Your cloud is stopped":        {func(_ *config.Config, s *dashboard.Snapshot, r *system.RemoteStatus) { stop(s, r) }, "start", ""},
		"It runs, but does not answer": {func(_ *config.Config, s *dashboard.Snapshot, _ *system.RemoteStatus) { s.Service.Online = false }, "restart", ""},
		"No room for new files": {func(_ *config.Config, s *dashboard.Snapshot, _ *system.RemoteStatus) {
			s.Settings.RoomBytes, s.Settings.Vault.TrashBytes = 0, 1<<30
		}, "", "Empty the Trash? ┌"},
		"Nearly full: 1.0 GB left": {func(_ *config.Config, s *dashboard.Snapshot, _ *system.RemoteStatus) {
			s.Settings.RoomBytes, s.Settings.Vault.VaultBytes, s.Settings.StorageLimitMB = 1<<30, 50<<30, 51<<10
		}, "", "Storage Limits ┌"},
		"Closed to your home network": {func(_ *config.Config, s *dashboard.Snapshot, _ *system.RemoteStatus) {
			s.Service.Firewall.Allowed = nil
		}, "", "Firewall ┌"},
		"Old password still in use": {func(_ *config.Config, s *dashboard.Snapshot, r *system.RemoteStatus) {
			r.Err, s.Service.Pending.Password = "refused", true
		}, "restart", ""},
		"Remote access: not logged in": {func(c *config.Config, _ *dashboard.Snapshot, _ *system.RemoteStatus) { c.TailscaleEnabled = true }, "ts_login", ""},
		"No address from outside": {func(c *config.Config, _ *dashboard.Snapshot, r *system.RemoteStatus) {
			c.TailscaleEnabled, c.TailscaleHTTPS, r.Connected = true, true, true
		}, "", "Set It Up"},
		"Stays off after a power cut": {func(_ *config.Config, s *dashboard.Snapshot, _ *system.RemoteStatus) { s.Service.Unit.Enabled = false }, "boot_on", ""},
	}
	for what, tt := range tests {
		t.Run(what, func(t *testing.T) {
			d, b := startWith(t, tt.change)
			d.RequireContains(what, "1 to do")
			d.Press("enter")
			d.RequireContains("Why", "[f]")
			d.Press("f")
			if tt.call != "" {
				requireCalls(t, b, tt.call)
			} else {
				d.RequireContains(tt.screen)
			}
		})
	}
}

// An address is there only when it works. Otherwise the line says why not.
func TestCloudAddresses(t *testing.T) {
	const home, away, here = "http://192.0.2.10:8080", "https://cloudvault.example.ts.net", "http://127.0.0.1:8080"
	tests := map[string]struct {
		change      func(*config.Config, *dashboard.Snapshot, *system.RemoteStatus)
		has, hasNot []string
	}{
		"all on": {func(c *config.Config, s *dashboard.Snapshot, r *system.RemoteStatus) {
			c.TailscaleEnabled, r.Connected, s.Tailscale.Mesh.ServeURL = true, true, away
		}, []string{home, away, here, "[✓ Running]", "99.0 GB left", "1.0 GB in 120 files", "Nothing that CloudVault knows of"}, []string{"to do"}},
		"stopped": {func(c *config.Config, s *dashboard.Snapshot, r *system.RemoteStatus) {
			stop(s, r)
			c.TailscaleEnabled, s.Tailscale.Mesh.ServeURL = true, away // what is saved
		}, []string{"[✗ Stopped]"}, []string{home, away, here, "for "}},
		"firewall shut": {func(_ *config.Config, s *dashboard.Snapshot, _ *system.RemoteStatus) {
			s.Service.Firewall.Allowed = nil
		},
			[]string{"closed by the firewall", here}, []string{home}},
		"firewall not known": {func(_ *config.Config, s *dashboard.Snapshot, _ *system.RemoteStatus) {
			s.Service.Firewall = system.FirewallState{Other: "firewalld"}
		},
			[]string{home + "  (firewall not checked)"}, []string{"to do"}},
		"this computer only": {func(_ *config.Config, s *dashboard.Snapshot, _ *system.RemoteStatus) {
			s.Service.OnNetwork, s.Service.LAN = false, nil
		},
			[]string{"only this computer, as you chose", here}, []string{home}},
		"in no network": {func(_ *config.Config, s *dashboard.Snapshot, _ *system.RemoteStatus) { s.Service.LAN = nil }, []string{"in no home network"}, []string{home}},
		"a new address waits": {func(_ *config.Config, s *dashboard.Snapshot, _ *system.RemoteStatus) { s.Service.Pending.Listen = true },
			[]string{"[✓ Running]", "after the restart", "Changes wait for a restart"}, []string{home, here}},
		"no web app": {func(_ *config.Config, s *dashboard.Snapshot, _ *system.RemoteStatus) { s.Settings.Webapp = false },
			[]string{home + "  (VaultDrive only)", "browsers are switched off"}, []string{here}},
		"the host's own Tailscale": {func(_ *config.Config, s *dashboard.Snapshot, _ *system.RemoteStatus) {
			s.Tailscale.Mesh.Connected, s.Tailscale.Mesh.ServeURL = true, away
		}, []string{"Away     off"}, []string{away}},
		"the server refuses the password": {func(c *config.Config, s *dashboard.Snapshot, r *system.RemoteStatus) {
			c.TailscaleEnabled, r.Err, s.Service.Pending.Password, s.Tailscale.Mesh.ServeURL = true, "refused", true, away
		}, []string{"Away     not known"}, []string{away, "not logged in"}},
		"the server refuses the password, and off is saved": {func(_ *config.Config, s *dashboard.Snapshot, r *system.RemoteStatus) {
			r.Err, s.Service.Pending.Password = "refused", true
		}, []string{"Away     not known"}, nil},
		"the server is on, and off is saved": {func(_ *config.Config, s *dashboard.Snapshot, r *system.RemoteStatus) {
			r.Connected, s.Tailscale.Mesh.Connected, s.Tailscale.Mesh.ServeURL = true, true, away
		}, []string{away}, nil},
		"the account gives no certificate": {func(c *config.Config, _ *dashboard.Snapshot, r *system.RemoteStatus) {
			c.TailscaleEnabled, c.TailscaleHTTPS, r.Connected = true, true, true
		}, []string{"Away     no address yet", "No address from outside"}, []string{"https://"}},
		"nobody is at home, and the firewall is shut": {func(_ *config.Config, s *dashboard.Snapshot, _ *system.RemoteStatus) {
			s.Service.Firewall.Allowed, s.Service.LAN = nil, nil
		}, []string{"in no home network"}, []string{"to do", "closed"}},
		"opened for another network, and nobody may read what else": {func(_ *config.Config, s *dashboard.Snapshot, _ *system.RemoteStatus) {
			s.Service.Firewall = system.FirewallState{Other: "firewalld", Noted: true, OtherNetwork: true}
		}, []string{home + "  (firewall not checked)"}, []string{"to do", "closed"}},
		"the disk is not there": {func(_ *config.Config, s *dashboard.Snapshot, r *system.RemoteStatus) {
			stop(s, r)
			s.Service.StorageGone, s.Service.StorageProblem = "gone", "no folder"
		}, []string{"Room     not known", "Files    not known"}, []string{" left", " files"}},
		"not measured": {func(_ *config.Config, s *dashboard.Snapshot, _ *system.RemoteStatus) {
			s.Settings.Vault, s.Settings.RoomBytes = system.Vault{}, -1
		}, []string{"Room     not known", "Files    not known"}, []string{" left"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			d, _ := startWith(t, tt.change)
			d.RequireContains(tt.has...)
			d.RequireAbsent(tt.hasNot...)
		})
	}
}

// With a settings file that cannot be used nothing on the page is known any more.
func TestCloudWithoutSettings(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	b.Fail["read"] = errors.New("the settings file cannot be used: line 3")
	d.Tick()
	d.RequireContains("State    the settings file cannot be used: line 3", "CloudVault │ cloudvault-host")
	d.RequireAbsent("Running", "http://")
}
