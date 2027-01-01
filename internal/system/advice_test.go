package system

import (
	"reflect"
	"strings"
	"testing"

	"cloudvault/internal/config"
	"cloudvault/internal/release"
)

const gb = int64(1) << 30

// machine is what was looked at. healthy is one where nothing is wrong.
type machine struct {
	cfg    config.Config
	svc    ServiceState
	set    SettingsState
	remote RemoteStatus
}

func healthy() machine {
	return machine{
		cfg: config.Config{MasterPassword: "x", TailscaleEnabled: true, WebappEnabled: true, StorageDir: "/home/user/CloudVault"},
		svc: ServiceState{Port: "8080", Web: release.Web.Version, Online: true, OnNetwork: true, Installed: true, LAN: []string{"http://192.0.2.10:8080"}, Unit: ServiceStatus{Active: true, Enabled: true, PID: 4242}, StorageDir: "/home/user/CloudVault",
			Firewall: FirewallState{Installed: true, Enabled: true, Allowed: []FirewallRule{{Proto: "tcp", Source: "192.0.2.0/24"}}}},
		set:    SettingsState{RoomBytes: 99 * gb, Vault: Vault{Ready: true, VaultBytes: 50 * gb, TrashBytes: gb}},
		remote: RemoteStatus{Connected: true, ServeActive: true},
	}
}

func stoppedMachine(m *machine) {
	m.svc.Online, m.svc.Unit.Active, m.svc.Unit.PID = false, false, 0
	m.remote = RemoteStatus{Err: "not running"}
}

func newVersion(m *machine) {
	m.svc.Update = Update{New: "2027.12.31.14", News: []string{"It is faster."}, On: true}
}

// Each line of the list: when it is there, how urgent it is and where it leads.
// "" is a machine about which nothing is said.
func TestAdvice(t *testing.T) {
	tests := map[string]struct {
		change func(*machine)
		what   string // of all lines, joined
		row    string // of the first
		urgent bool   // the first
		why    string // in the first
	}{
		"all is well": {change: func(*machine) {}},

		"stopped": {stoppedMachine, "Your cloud is stopped", "start", true, "safe"},
		"silent":  {func(m *machine) { m.svc.Online = false; m.remote = RemoteStatus{Err: "x"} }, "It runs, but does not answer", "restart", true, "logs"},
		"no password: nothing to start yet": {func(m *machine) { stoppedMachine(m); m.cfg.MasterPassword = "" },
			"No master password", "password", true, "nobody in"},

		"disk gone: nothing to start yet": {func(m *machine) {
			stoppedMachine(m)
			m.svc.StorageGone, m.svc.StorageProblem = "gone", "no folder"
			m.set.RoomBytes = 0 // of the disk that the empty mount point is on
		}, "Files folder not found", "folder", true, "gone"},
		"disk gone under a running server": {func(m *machine) { m.svc.StorageGone, m.svc.StorageProblem = "gone", "no folder" },
			"Files folder not found", "folder", true, "gone"},
		"folder read-only":         {func(m *machine) { m.svc.StorageProblem = "not writable" }, "Files folder cannot be used", "folder", true, "/home/user/CloudVault: not writable"},
		"folder is a file":         {func(m *machine) { m.svc.StorageProblem = "not a folder" }, "Files folder cannot be used", "folder", true, "not a folder"},
		"folder made at the start": {func(m *machine) { stoppedMachine(m); m.svc.StorageProblem = "folder missing" }, "Your cloud is stopped", "start", true, ""},

		"full, with a full trash": {func(m *machine) { m.set.RoomBytes, m.set.Vault.TrashBytes = 0, 41*gb },
			"No room for new files", "trash", true, "The trash holds 41.0 GB"},
		"full, and the trash is no help": {func(m *machine) { m.set.RoomBytes = 0 }, "No room for new files", "trash", true, "a larger disk"},
		"full, as the limit says":        {func(m *machine) { m.set.RoomBytes, m.set.StorageLimitMB = 0, 51<<10 }, "No room for new files", "storagelimits", true, "refused"},
		"full before the limit":          {func(m *machine) { m.set.RoomBytes, m.set.StorageLimitMB = 0, 90<<10 }, "No room for new files", "trash", true, "a larger disk"},
		"nearly full":                    {func(m *machine) { m.set.RoomBytes = 4 * gb }, "Nearly full: 4.0 GB left", "trash", false, "a larger disk"},
		"nearly at the limit":            {func(m *machine) { m.set.RoomBytes, m.set.StorageLimitMB = 4*gb, 55<<10 }, "Nearly full: 4.0 GB left", "storagelimits", false, ""},
		"a small cloud has little room":  {change: func(m *machine) { m.set.RoomBytes, m.set.Vault.VaultBytes = 4*gb, 10*gb }},
		"a tenth of a big disk is a lot": {change: func(m *machine) { m.set.RoomBytes, m.set.Vault.VaultBytes = 300*gb, 3700*gb }},
		"room not measured yet":          {change: func(m *machine) { m.set.RoomBytes, m.set.Vault = -1, Vault{} }},

		"firewall shut":                                 {func(m *machine) { m.svc.Firewall.Allowed = nil }, "Closed to your home network", "network.firewall", true, "nobody else"},
		"firewall of the old home":                      {func(m *machine) { m.svc.Firewall.OtherNetwork = true }, "Closed to your home network", "network.firewall", true, "new router"},
		"firewall of the old home, or another firewall": {change: func(m *machine) { m.svc.Firewall.OtherNetwork, m.svc.Firewall.Other = true, "firewalld" }},
		"firewall not known":                            {change: func(m *machine) { m.svc.Firewall = FirewallState{Other: "firewalld"} }},
		"firewall shut, and nobody is at home":          {change: func(m *machine) { m.svc.Firewall.Allowed, m.svc.LAN = nil, nil }},
		"only for this computer":                        {change: func(m *machine) { m.svc.OnNetwork, m.svc.Firewall.Allowed = false, nil }},

		"old password": {func(m *machine) {
			m.svc.Pending, m.remote = Pending{Password: true, Junk: true}, RemoteStatus{Err: "refused"}
		}, "Old password still in use", "restart", false, "the old one opens it"},
		"settings wait": {func(m *machine) { m.svc.Pending = Pending{Junk: true, StorageDir: true} },
			"Changes wait for a restart", "restart", false, ": files folder, junk files."},

		"reset, and no password yet": {func(m *machine) { m.cfg.MasterPassword, m.svc.Pending.Locked = "", true }, "No master password", "password", true, "nobody in"},
		"reset":                      {func(m *machine) { m.svc.Pending.Locked = true }, "Changes wait for a restart", "restart", false, "as it was reset"},
		"settings wait, and the disk is gone": {func(m *machine) {
			m.svc.Pending.Listen, m.svc.StorageGone, m.svc.StorageProblem = true, "gone", "no folder"
		}, "Files folder not found", "folder", true, "gone"},

		"remote access without a login":    {func(m *machine) { m.remote = RemoteStatus{} }, "Remote access: not logged in", "tailscale.login", false, "every few months"},
		"the login has ended":              {func(m *machine) { m.cfg.TailscaleLoginMethod, m.remote = "interactive", RemoteStatus{} }, "Remote access: not logged in", "tailscale.login", false, "every few months"},
		"a login waits":                    {func(m *machine) { m.remote = RemoteStatus{LoginPending: true} }, "Remote access: not logged in", "tailscale.login", false, "approve"},
		"the server does not tell in time": {change: func(m *machine) { m.remote = RemoteStatus{Err: "did not answer in time"} }},
		"an account without certificates":  {func(m *machine) { m.cfg.TailscaleHTTPS, m.remote.ServeActive = true, false }, "No address from outside", "tailscale", false, "Switch on HTTPS in the account"},
		"remote access is off":             {change: func(m *machine) { m.cfg.TailscaleEnabled, m.remote = false, RemoteStatus{} }},

		"not started with the PC":            {func(m *machine) { m.svc.Unit.Enabled = false }, "Stays off after a power cut", "boot", false, ""},
		"started by hand, without a service": {change: func(m *machine) { m.svc.Unit = ServiceStatus{} }},

		"no web app":                      {func(m *machine) { m.svc.Web = "" }, "Web app not installed", "webapp", false, "VaultDrive"},
		"the web app of before":           {func(m *machine) { m.svc.Web = "0.1" }, "Web app of another version", "webapp", false, "goes on"},
		"no web app, and nobody wants it": {change: func(m *machine) { m.svc.Web, m.cfg.WebappEnabled = "", false }},
		"no web app, and it is stopped":   {func(m *machine) { stoppedMachine(m); m.svc.Web = "" }, "Your cloud is stopped", "start", true, ""},

		"a new version":                    {newVersion, "New version 2027.12.31.14", "update", false, "What is new: It is faster."},
		"a new version, and a power cut":   {func(m *machine) { newVersion(m); m.svc.Unit.Enabled = false }, "Stays off after a power cut; New version 2027.12.31.14", "boot", false, ""},
		"a new version, and it is stopped": {func(m *machine) { newVersion(m); stoppedMachine(m) }, "Your cloud is stopped; New version 2027.12.31.14", "start", true, ""},
		"a new version for nobody":         {change: func(m *machine) { newVersion(m); m.svc.Update.On = false }},
		"a new version from a package":     {func(m *machine) { newVersion(m); m.svc.Update.ByHand = "x" }, "New version 2027.12.31.14", "update", false, ""},

		"urgent before not urgent": {func(m *machine) { m.set.RoomBytes, m.svc.Firewall.Allowed = 4*gb, nil },
			"Closed to your home network; Nearly full: 4.0 GB left", "network.firewall", true, ""},
		"all at once": {func(m *machine) {
			m.svc.Unit.Enabled, m.svc.Firewall.Allowed, m.svc.Pending.Workers, m.set.RoomBytes = false, nil, true, 0
			m.remote = RemoteStatus{}
		}, "No room for new files; Closed to your home network; Changes wait for a restart; Remote access: not logged in; Stays off after a power cut", "trash", true, ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			m := healthy()
			tt.change(&m)
			got := ReadAdvice(m.svc, m.set, ReadSetup(m.cfg, m.svc, m.remote, false))
			var what []string
			rows := map[string]bool{}
			for _, a := range got {
				what = append(what, a.What)
				if a.Do == "" || a.Why == "" || a.Row == "" || rows[a.Row] {
					t.Errorf("a line that does not say everything, or a second one for its row: %+v", a)
				}
				rows[a.Row] = true
				// the first two columns at 80x24
				if len(a.What) > 28 || len(a.Do) > 20 {
					t.Errorf("too long for its column: %q, %q", a.What, a.Do)
				}
			}
			if strings.Join(what, "; ") != tt.what {
				t.Fatalf("got %q, want %q", strings.Join(what, "; "), tt.what)
			}
			if tt.what != "" && (got[0].Row != tt.row || got[0].Urgent != tt.urgent || !strings.Contains(got[0].Why, tt.why)) {
				t.Errorf("got %+v", got[0])
			}
		})
	}
}

// What the check of the folder says is told as it is: nothing puts the names of
// rows into this text, so it must be one that everybody can read.
func TestAdviceOnAMissingFolderCanBeRead(t *testing.T) {
	cfg := gone(t)
	svc := ReadServiceState(t.Context(), cfg)
	got := ReadAdvice(svc, SettingsState{RoomBytes: -1}, ReadSetup(cfg, svc, RemoteStatus{}, false))
	if len(got) == 0 || got[0].Row != "folder" || !strings.Contains(got[0].Why, "disk") || strings.Contains(got[0].Why, "{") {
		t.Fatalf("%+v", got)
	}
}

// A setting that waits is always named: a new field of Pending needs a name.
func TestEverySettingThatWaitsHasAName(t *testing.T) {
	fields := reflect.TypeFor[Pending]()
	words := map[string]string{"StorageLimit": "limits", "DiskReserve": "limits", "Junk": "junk", "Webapp": "browser", "Transcode": "videos",
		"Workers": "atonce", "Password": "password", "Locked": "reset", "TrashDays": "deleted", "StorageDir": "folder", "Listen": "connect"}
	for i := range fields.NumField() {
		var p Pending
		reflect.ValueOf(&p).Elem().Field(i).SetBool(true)
		got := p.names()
		if len(got) != 1 || !strings.Contains(strings.ReplaceAll(got[0], " ", ""), words[fields.Field(i).Name]) {
			t.Errorf("%s waits, and what it says is %q", fields.Field(i).Name, got)
		}
	}
}
