package addons

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CeeSmag/dashygotui/dashtest"

	"cloudvault/internal/config"
	"cloudvault/internal/dashboard"
	"cloudvault/internal/dashboard/fakebackend"
	"cloudvault/internal/release"
	"cloudvault/internal/release/fakegithub"
	"cloudvault/internal/system"
	"cloudvault/internal/tailscale"
)

// savedSettings and savedService save for real. The disks, root, and everything else that
// belongs to the computer are made up.
type savedSettings struct {
	system.Settings
	places []system.Place
}

func (s savedSettings) StoragePlaces() []system.Place { return s.places }
func (s savedSettings) MakeStorageFolder(ctx context.Context, path string) (string, error) {
	return s.SetStorageFolder(ctx, path)
}

type savedService struct{ *fakebackend.Backend }

func (savedService) SetListen(ctx context.Context, address string) (string, error) {
	return system.Service{}.SetListen(ctx, address)
}

// savedDashboard is the dashboard at 80 columns over a settings file of its own, which change
// has made. No server answers, and there is no command to call.
func savedDashboard(t *testing.T, change func(*config.Config)) (*dashtest.Driver, *fakebackend.Backend) {
	t.Helper()
	home := t.TempDir()
	for k, dir := range map[string]string{"HOME": "", "PATH": "", "XDG_RUNTIME_DIR": "", "XDG_CONFIG_HOME": ".config", "XDG_DATA_HOME": ".local/share", "XDG_STATE_HOME": ".local/state"} {
		t.Setenv(k, filepath.Join(home, dir))
	}
	b, places := fakebackend.New(), []system.Place{}
	for _, disk := range []string{"one", "two", "three"} {
		places = append(places, system.Place{Name: "Disk " + disk, Path: filepath.Join(home, disk, "CloudVault"), AsksRoot: disk == "three"})
	}
	fakegithub.New(t).OfferWeb(t, "1.0.0", map[string]string{"index.html": "x"})
	if err := release.InstallWeb(t.Context(), io.Discard); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.MasterPassword, cfg.ListenAddr, cfg.StorageDir, cfg.TrashDir = "test-password", "0.0.0.0:1", places[0].Path, filepath.Join(places[0].Path, ".trash")
	if change != nil {
		change(cfg)
	}
	_, err := system.UseStorageFolder(cfg.StorageDir, func(func(*config.Config)) error { return config.SaveConfig(cfg) })
	if err != nil {
		t.Fatal(err)
	}
	b.SudoOK = true
	b.Update(func(s *dashboard.Snapshot) {
		s.Service.Tools = system.Tools{Manager: "pacman", Packages: []string{"ffmpeg"}, Missing: []string{"ffmpeg"}}
	})
	conf, deps := testConfig(b), b.Deps()
	deps.Settings, deps.Service, deps.Tailscale = savedSettings{places: places}, savedService{b}, tailscale.Remote{}
	deps.Read = func(ctx context.Context) (dashboard.Snapshot, error) {
		snap, err := b.Read(ctx)
		now, lerr := config.Load()
		if err := errors.Join(err, lerr); err != nil {
			return snap, err
		}
		snap.Settings, snap.Tailscale = system.Settings{}.ReadSettings(*now), tailscale.Read(ctx, *now)
		snap.Service.Listen, snap.Service.OnNetwork, snap.Service.StorageDir, snap.Service.Web = now.ListenAddr, system.ListensOnNetwork(now.ListenAddr), now.StorageDir, release.InstalledWeb()
		snap.Service.Update = system.ReadUpdate(*now)
		snap.Setup = system.ReadSetup(*now, snap.Service, system.RemoteStatus{Connected: true, ServeActive: true}, false)
		return snap, nil
	}
	whole := dashboard.Config(nil, deps, Map())
	conf.Initial, conf.Poll = whole.Initial, whole.Poll
	d := dashtest.New(t, conf, 80, 50)
	d.Tick()
	return d, b
}

// Whoever changes something sees it at once in its row, also at 80 columns; what nobody may
// read there is said to be saved.
func TestEveryChangeShowsInItsRow(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0") // a port that is free afterwards
	if err != nil {
		t.Fatal(err)
	}
	free := ln.Addr().String()
	_, port, _ := net.SplitHostPort(free)
	_ = ln.Close()

	const settings, home, away, health, look = "tab", "5 enter", "t", "d", "shift+tab"
	limit := func(c *config.Config) { c.StorageLimitMB = 600 }
	key := func(c *config.Config) { c.TailscaleAuthKey = "tskey-auth-another" }
	type change struct {
		page   string // the keys that open it
		row    int
		keys   string                    // that change it
		does   func(*dashboard.Snapshot) // what it does to the computer
		before func(*config.Config)      // the settings to begin with
		says   string                    // the message, where the row cannot show it
	}
	list := map[string]change{
		"SetPassword":         {page: settings, keys: "1 enter another-password enter another-password enter", says: "Saved."},
		"SetStorageFolder":    {page: settings, row: 2, keys: "2 enter 2 enter enter"},
		"MakeStorageFolder":   {page: settings, row: 2, keys: "2 enter 3 enter enter"},
		"SetBoot":             {page: settings, row: 4, keys: "4 enter", does: func(s *dashboard.Snapshot) { s.Service.Unit.Enabled = false }},
		"SetStorageLimit":     {page: settings, row: 10, keys: "1 0 enter 2 enter 600MB enter"},
		"SetDiskReserve":      {page: settings, row: 10, keys: "1 0 enter 3 enter 600MB enter"},
		"a reserve and limit": {page: settings, row: 10, keys: "1 0 enter 3 enter 700MB enter", before: limit},
		"SetTrashDays":        {page: settings, row: 11, keys: "1 1 enter backspace backspace 3 6 5 enter"},
		"SetTranscode":        {page: settings, row: 13, keys: "1 3 enter end enter"},
		"SetJunk":             {page: settings, row: 14, keys: "1 4 enter 2 enter"},
		"SetWebapp":           {page: settings, row: 15, keys: "1 5 enter 2 enter"},
		"InstallWebapp":       {page: settings, row: 15, keys: "1 5 enter enter", before: func(*config.Config) { _ = os.RemoveAll(release.WebDir("")) }},
		"RemoveWebapp":        {page: settings, row: 15, keys: "1 5 enter 3 enter"},
		"SetUpdateCheck":      {page: settings, row: 28, keys: "2 8 enter 2 enter"},
		"SetWorkers":          {page: settings, row: 18, keys: "1 8 enter 2 enter"},
		"InstallTools":        {page: settings, row: 25, keys: "2 5 enter enter", does: func(s *dashboard.Snapshot) { s.Service.Tools.Missing = nil }},
		"KeepAwake":           {page: settings, row: 26, keys: "2 6 enter enter", does: func(s *dashboard.Snapshot) { s.Service.Awake = true }},
		"SetListen":           {page: home, row: 1, keys: "1 enter 3 enter " + free + " enter"},
		"another port":        {page: home, row: 1, keys: "1 enter 3 enter 0.0.0.0:" + port + " enter"},
		"BlockPort":           {page: home, row: 2, keys: "2 enter 2 enter enter", does: func(s *dashboard.Snapshot) { s.Service.Firewall.Allowed = nil }},
		"Toggle":              {page: away, row: 1, keys: "1 enter"},
		"SetAuthKey":          {page: away, row: 3, keys: "3 enter tskey-auth-example enter"},
		"another key":         {page: away, keys: "3 enter tskey-auth-example enter", before: key, says: "saved"},
		"SetName":             {page: away, row: 4, keys: "4 enter -office enter"},
		"ToggleHTTPS":         {page: away, row: 5, keys: "5 enter"},
		"ToggleDebug":         {page: health, row: 5, keys: "5 enter", does: func(s *dashboard.Snapshot) { s.Diag.Debug = true }},
		"the gap":             {page: look, row: 19, keys: "1 9 enter enter up enter"},
		"the colours":         {page: look, row: 20, keys: "2 0 enter 2 enter"},
		"how often to look":   {page: look, row: 21, keys: "2 1 enter end enter"},
		"the symbols":         {page: look, row: 22, keys: "2 2 enter 3 enter"},
		"the background":      {page: look, row: 23, keys: "2 3 enter 2 enter"},
		"transparent":         {page: look, row: 24, keys: "2 4 enter"},
	}
	for name, c := range list {
		t.Run(name, func(t *testing.T) {
			d, b := savedDashboard(t, c.before)
			d.Press(strings.Fields(c.page)...)
			b.During = func(string) {
				if c.does != nil {
					b.Update(c.does)
				}
			}
			change := func() { d.Press(strings.Fields(c.keys)...) }
			if c.says != "" {
				change()
				d.RequireContains(c.says)
				return
			}
			requireShown(t, d, c.row, change)
		})
	}

	// These save nothing: they do something once, or another test has them.
	for _, name := range []string{"Start", "Stop", "StopForExit", "Restart", "OpenWeb", "AllowPort", "EmptyTrash", "ResetAll",
		"LookForUpdate", "InstallUpdate", "Login", "LoginAgain", "OpenLoginLink", "Forget", "ReplaceAuthKey", "ExportReport"} {
		list[name] = change{}
	}
	requireListed[dashboard.Settings](t, list)
	requireListed[dashboard.Service](t, list)
	requireListed[dashboard.Tailscale](t, list)
	requireListed[dashboard.Diag](t, list)
}
