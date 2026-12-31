package addons

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/CeeSmag/dashygotui/dashtest"

	"cloudvault/internal/config"
	"cloudvault/internal/dashboard"
	"cloudvault/internal/dashboard/fakebackend"
	dashstore "cloudvault/internal/dashboard/store"
	"cloudvault/internal/system"
)

// requireCalls fails unless the backend saw exactly these calls.
func requireCalls(t *testing.T, b *fakebackend.Backend, want ...string) {
	t.Helper()
	if got := b.Calls(); !slices.Equal(got, want) {
		t.Fatalf("calls = %q, want %q", got, want)
	}
}

func stopped(s *dashboard.Snapshot) {
	s.Service.Online, s.Service.Unit.Active = false, false
}

func TestRestartNeedsNoSudo(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Press("r")
	if len(d.Execs()) != 0 {
		t.Fatalf("a restart asked for sudo: %q", d.Execs())
	}
	requireCalls(t, b, "restart")
	d.RequireContains("CloudVault restarted.")
}

func TestPrivilegedAsksForSudoFirst(t *testing.T) {
	b := fakebackend.New()
	b.Update(stopped)
	d := start(t, b)

	d.Press("s")
	if got := d.Execs(); len(got) != 1 || got[0] != "sudo -v" {
		t.Fatalf("Execs = %q, want sudo -v", got)
	}
	requireCalls(t, b)
	d.FinishExec(nil)
	requireCalls(t, b, "start")

	// Refused: nothing runs.
	d.Press("s")
	d.FinishExec(errors.New("exit status 1"))
	requireCalls(t, b, "start")
	d.RequireContains("Administrator rights (sudo) were not granted")

	// Credentials cached: no prompt.
	b.SudoOK = true
	d.Press("s")
	if len(d.Execs()) != 0 {
		t.Fatalf("cached credentials still asked: %q", d.Execs())
	}
	requireCalls(t, b, "start", "start")
}

func TestStartWhenRunningDoesNothing(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Press("s")
	requireCalls(t, b)
	d.RequireContains("CloudVault is already running")
}

func TestJournal(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Press("l")
	if got := d.Execs(); len(got) != 1 || got[0] != "journalctl -u cloudvault -f" {
		t.Fatalf("Execs = %q", got)
	}
	d.FinishExec(errors.New("signal: interrupt"))
	d.RequireContains("Back from the journal.")
	d.RequireAbsent("signal: interrupt")
}

func TestStopAndExit(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Press("ctrl+q")
	d.RequireContains("Stop CloudVault and Exit?")
	d.Press("enter")
	d.FinishExec(nil) // the sudo password
	requireCalls(t, b, "stop_for_exit")
	if !d.Quit() || d.Exit().Reason != "stop" || d.Exit().Message != "CloudVault is stopped." {
		t.Fatalf("quit=%v exit=%+v", d.Quit(), d.Exit())
	}
}

func TestStopAndExitCancelled(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Press("ctrl+q", "esc")
	requireCalls(t, b)
	d.RequireContains("Cancelled. CloudVault keeps running.")
}

// chooseFolder opens Choose Storage Folder on a folder that holds only
// "uploads" and selects that. It returns the folder it started in.
func chooseFolder(t *testing.T, b *fakebackend.Backend) (d *dashtest.Driver, old string) {
	t.Helper()
	old = t.TempDir()
	if err := os.Mkdir(filepath.Join(old, "uploads"), 0o755); err != nil {
		t.Fatal(err)
	}
	b.Update(func(s *dashboard.Snapshot) { s.Settings.StorageDir, s.Service.StorageDir = old, old })
	d = start(t, b)
	d.Type("2")
	d.Press("enter")
	d.RequireContains("uploads")
	d.Press("ctrl+enter")
	return d, old
}

func TestStorageFolderAsksFirst(t *testing.T) {
	b := fakebackend.New()
	d, old := chooseFolder(t, b)
	d.RequireContains("Use This Folder?", "uploads", "are not moved", "Use it")
	requireCalls(t, b)
	d.Press("enter")
	requireCalls(t, b, "set_storage_folder "+filepath.Join(old, "uploads"))
}

func TestStorageFolderCancelled(t *testing.T) {
	b := fakebackend.New()
	d, _ := chooseFolder(t, b)
	d.Press("esc")
	requireCalls(t, b)
	requireRow(t, d, 2, "Choose Storage Folder")
	d.RequireContains("The storage folder is unchanged.")
}

func TestStorageLimitOutOfRangeOffersTheNearest(t *testing.T) {
	b := fakebackend.New()
	b.Check.OutOfRange, b.Check.Fits = true, true
	b.Check.MinMB, b.Check.MaxMB, b.Check.NearestMB = 500, 102400, 500
	d := start(t, b)
	d.Type("10")
	d.Press("enter")
	d.RequireContains("Storage Limits", "Max Storage", "Reserve Limit")
	d.Press("2", "enter")
	d.Type("100")
	d.Press("enter")
	d.RequireContains("Storage Limit Out of Range", "Use 500.0 MB")
	d.Press("enter")
	requireCalls(t, b, "set_storage_limit 500")
}

func TestStorageLimitBelowWhatIsStoredAsksFirst(t *testing.T) {
	b := fakebackend.New()
	b.Check.BelowUsed, b.Check.UsedBytes = true, 2<<30
	d := start(t, b)
	d.Type("10")
	d.Press("enter", "2", "enter")
	d.Type("1024")
	d.Press("enter")
	d.RequireContains("Storage Limit Below What Is Stored")
	requireCalls(t, b)
	d.Press("enter")
	requireCalls(t, b, "set_storage_limit 1024")
}

func TestStorageLimitBadge(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) {
		s.Settings.StorageLimitMB, s.Settings.RoomBytes = 2048, 0
		s.Service.Pending.StorageLimit = true
	})
	d := start(t, b)
	d.Press("tab")
	d.RequireContains("2.0 GB limit", "FULL", "[not applied]", "[restart to apply]")
}

// A saved setting that the running server does not use yet says so on its row,
// and on Restart Server.
func TestSettingsThatWaitForARestart(t *testing.T) {
	tests := map[string]struct {
		pending system.Pending
		window  []string // the keys that lead to the row
		row     string
	}{
		"trash days":     {system.Pending{TrashDays: true}, nil, `Keep Deleted Files\s+\[30 days\] \[not applied\]`},
		"storage folder": {system.Pending{StorageDir: true}, nil, `Choose Storage Folder\s+\[! not applied\]`},
		"listen address": {system.Pending{Listen: true}, []string{"5", "enter"}, `Who Can Connect \(listen address\)\s+\[0\.0\.0\.0:8080\] \[not applied\]`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			b := fakebackend.New()
			d := start(t, b)
			d.Press("tab")
			d.RequireAbsent("[not applied]", "[restart to apply]")
			b.Update(func(s *dashboard.Snapshot) { s.Service.Pending = tt.pending })
			d.Tick()
			d.RequireContains("[restart to apply]")
			d.Press(tt.window...)
			if !regexp.MustCompile(tt.row).MatchString(d.Screen()) {
				t.Fatalf("no row %s:\n%s", tt.row, d.Screen())
			}
			d.Resize(80, 24)
			d.RequireContains("not applied]")
		})
	}
}

// When the settings file is damaged while the dashboard is open, it says so and
// goes on showing what it knows.
func TestSettingsFileDamagedWhileOpen(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Press("tab")
	b.Fail["read"] = errors.New("the settings file cannot be used: line 3")
	d.Tick()
	d.RequireContains("the settings file cannot be used: line 3", "STALE", "[30 days]")
	delete(b.Fail, "read")
	d.Tick()
	d.RequireAbsent("STALE")
}

func TestKeepDeletedFiles(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Type("11")
	d.Press("enter")
	d.RequireContains("Current: 30 days", "More days also count")
	b.Fail["set_trash_days"] = errors.New("saved, but not in use yet: Enter tries again")
	d.Type("365")
	d.Press("enter")
	d.RequireContains("saved, but not in use yet: Enter tries again")
	delete(b.Fail, "set_trash_days")
	d.Press("enter")
	requireCalls(t, b, "set_trash_days 365", "set_trash_days 365")
	d.RequireAbsent("saved, but not in use yet")
}

func TestTailscaleWindowAndLogin(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Tailscale.Enabled = true })
	d := start(t, b)
	d.Press("t")
	d.RequireContains("Remote Access (Tailscale)", "Not logged in", "Turn Tailscale On / Off", "Forget This Device")

	d.Press("2", "enter")
	requireCalls(t, b, "ts_login")
	d.RequireContains("Getting a login link from Tailscale")

	b.Update(func(s *dashboard.Snapshot) {
		s.Tailscale.Service.AuthURL = "https://login.example.ts.net/a/123"
		s.Tailscale.QR = []string{"QRQRQRQR", "QRQRQRQR"}
	})
	d.Tick()
	d.RequireContains("https://login.example.ts.net/a/123", "QRQRQRQR", "then approve this server")

	b.Update(func(s *dashboard.Snapshot) {
		s.Tailscale.LoggedIn, s.Tailscale.Service.LoginName = true, "user@example.com"
		s.Tailscale.Service.AuthURL, s.Tailscale.QR = "", nil
	})
	d.Tick()
	d.RequireContains("Logged in as user@example.com")
	d.Press("esc")
	requireCalls(t, b, "ts_login") // a finished login is not cancelled
}

func TestTailscaleLoginCancelled(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Press("t", "2", "enter", "esc")
	requireCalls(t, b, "ts_login", "ts_cancel")
}

func TestTailscaleLoginAgainAsksFirst(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Tailscale.LoggedIn = true })
	d := start(t, b)
	d.Press("t", "2", "enter")
	d.RequireContains("Already logged in")
	d.Type("yes")
	d.Press("enter")
	requireCalls(t, b, "ts_login_again")
}

func loggedIn(s *dashboard.Snapshot) {
	s.Tailscale.Enabled, s.Tailscale.LoggedIn, s.Tailscale.Service.LoginName = true, true, "user@example.com"
}

// loginAgain replaces the login of a server that is logged in.
func loginAgain(t *testing.T, b *fakebackend.Backend) *dashtest.Driver {
	t.Helper()
	b.Update(loggedIn)
	d := start(t, b)
	d.Press("t", "2", "enter")
	d.Type("yes")
	d.Press("enter")
	requireCalls(t, b, "ts_login_again")
	return d
}

// The old login is there until the server has thrown it away: it is not the new
// one. Once that is there, r, which the pop-up no longer offers, throws nothing away.
func TestTailscaleLoginAgain(t *testing.T) {
	b := fakebackend.New()
	d := loginAgain(t, b)
	d.Tick()
	d.RequireContains("Getting a login link from Tailscale")
	d.RequireAbsent("Logged in as user@example.com\n", "✓ Logged in as")

	b.Update(func(s *dashboard.Snapshot) {
		s.Tailscale.LoggedIn, s.Tailscale.Service.LoginActive = false, true
		s.Tailscale.Service.AuthURL = "https://login.example.ts.net/a/123"
	})
	d.Tick()
	d.RequireContains("https://login.example.ts.net/a/123", "r New link")
	d.Press("r") // a new link, while there is no login yet
	requireCalls(t, b, "ts_login_again", "ts_login_again")

	b.Update(func(s *dashboard.Snapshot) {
		loggedIn(s)
		s.Tailscale.Service.LoginActive, s.Tailscale.Service.AuthURL = false, ""
	})
	d.Tick()
	d.RequireContains("✓ Logged in as user@example.com")
	d.RequireAbsent("New link")
	d.Press("r", "esc")
	requireCalls(t, b, "ts_login_again", "ts_login_again")
}

// While the server throws the old login away it may not answer. That it is not
// known for a moment does not make the old login the new one.
func TestTailscaleLoginAgainWhileTheServerDoesNotAnswer(t *testing.T) {
	b := fakebackend.New()
	d := loginAgain(t, b)
	b.Update(func(s *dashboard.Snapshot) {
		s.Tailscale.LoggedIn, s.Tailscale.Err = false, "the CloudVault service did not answer in time"
	})
	d.Tick()
	d.RequireContains("Checking the service")

	b.Update(func(s *dashboard.Snapshot) { loggedIn(s); s.Tailscale.Err = "" })
	d.Tick()
	d.RequireContains("Getting a login link from Tailscale")
	d.RequireAbsent("✓ Logged in as")
}

// Esc before the server has begun cancels, and a request that fails says so.
func TestTailscaleLoginAgainStoppedEarly(t *testing.T) {
	b := fakebackend.New()
	d := loginAgain(t, b)
	d.Press("esc")
	requireCalls(t, b, "ts_login_again", "ts_cancel")

	b = fakebackend.New()
	b.Fail["ts_login_again"] = errors.New("the server is still starting")
	d = loginAgain(t, b)
	d.Tick()
	d.RequireContains("✗ the server is still starting", "Press r to try again")
	delete(b.Fail, "ts_login_again")
	d.Press("r")
	d.RequireContains("Getting a login link from Tailscale")
}

func TestDiagnosticsWindow(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Press("d")
	if !b.Wanted {
		t.Fatal("opening Diagnostics turns its probes on")
	}
	d.RequireContains("Diagnostics & Logs", "System Health & Diagnostic Overview", "PASS (Healthy)", "Live Logs")
	d.Press("2", "enter")
	d.RequireContains("Live Activity & Event Stream", "CloudVault started", "something failed")
	if !b.Wanted {
		t.Fatal("the logs opened over the window keep the probes on")
	}
	d.Press("esc", "esc")
	if b.Wanted {
		t.Fatal("leaving Diagnostics turns its probes off")
	}
	d.Press("d", "5", "enter")
	if !b.Called("debug") {
		t.Fatalf("calls %q", b.Calls())
	}
}

func TestStartsInTheLogs(t *testing.T) {
	b := fakebackend.New()
	d := dashtest.New(t, dashboard.Config(nil, b.Deps(), Map(), "diagnostics", "logs"), 140, 45)
	if !b.Wanted {
		t.Fatal("the Diagnostics window opened at start probes")
	}
	d.Tick()
	d.RequireContains("Live Activity & Event Stream", "CloudVault started")
}

func TestResetAllThenNewPasswordAndRestart(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Type("17")
	d.Press("enter")
	d.Type("reset")
	d.Press("enter")
	requireCalls(t, b, "reset_all")
	d.RequireContains("Set a New Master Password")
	d.Type("new-password")
	d.Press("enter")
	requireCalls(t, b, "reset_all", "set_password new-password")
	d.RequireContains("Restart CloudVault?")
	d.Press("enter")
	requireCalls(t, b, "reset_all", "set_password new-password", "restart")
}

func TestUninstall(t *testing.T) {
	tests := map[string]string{"": "uninstall", "delete-storage": "uninstall-delete-storage"}
	for typed, reason := range tests {
		t.Run(reason, func(t *testing.T) {
			d := start(t, fakebackend.New())
			d.Type("99")
			d.Press("enter")
			d.Type("uninstall")
			d.Press("enter")
			d.RequireContains("Keep your files?")
			if typed != "" {
				d.Type(typed)
			}
			d.Press("enter")
			if !d.Quit() || d.Exit().Reason != reason {
				t.Fatalf("quit=%v exit=%+v", d.Quit(), d.Exit())
			}
		})
	}
}

func TestTrashAsksForTheWord(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Type("12")
	d.Press("enter", "enter")
	d.RequireContains("Delete the Trash", "2 items")
	d.Type("nope")
	d.Press("enter")
	requireCalls(t, b)
	d.Type("delete")
	d.Press("enter")
	requireCalls(t, b, "empty_trash")
}

func TestFirewallBlockAsksFirst(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Type("5")
	d.Press("enter", "2", "enter")
	d.RequireContains("Block port 8080?", "192.0.2.0/24")
	d.Press("enter")
	d.FinishExec(nil)
	requireCalls(t, b, "block_port")
}

func TestJunkAndWebappChoices(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Type("14")
	d.Press("enter", "2", "enter")
	d.Type("15")
	d.Press("enter", "1", "enter")
	requireCalls(t, b, "set_junk off", "set_webapp on")
}

func TestSettingsLiveInTheConfigFile(t *testing.T) {
	b := fakebackend.New()
	d := dashtest.New(t, dashboard.Config(dashstore.Store{}, b.Deps(), Map()), 140, 45)
	d.Tick()
	d.Type("11")
	d.Press("enter")
	d.Type("14")
	d.Press("enter")
	requireCalls(t, b, "set_trash_days 14") // the service saves it, and tells the running server
	d.Press("+")
	if config.LoadConfig().DashboardIntervalMS <= 0 {
		t.Fatal("the refresh interval is saved")
	}
	d.RequireAbsent("setting not saved")
	d.Type("20")
	d.Press("enter", "down", "enter")
	if p := config.LoadConfig().ColorPalette; p == "" {
		t.Fatal("the colour theme is saved")
	}
	d.Type("21") // Refresh Rate: the slowest
	d.Press("enter", "end", "enter")
	d.Type("22") // Display Mode: TTY
	d.Press("enter", "3", "enter")
	d.Type("23") // Background: Paint
	d.Press("enter", "2", "enter")
	d.Type("24") // Transparent Background: on, remembering Paint
	d.Press("enter")
	cfg := config.LoadConfig()
	if cfg.DashboardGlyphs != "tty" || cfg.DashboardBackground != "off" || cfg.DashboardBackgroundBeforeTransparent != "paint" {
		t.Fatalf("display %q, background %q, before transparent %q", cfg.DashboardGlyphs, cfg.DashboardBackground, cfg.DashboardBackgroundBeforeTransparent)
	}
	d.Type("24") // off again: Paint comes back
	d.Press("enter")
	if got := config.LoadConfig().DashboardBackground; got != "paint" {
		t.Fatalf("transparency off restored %q, want paint", got)
	}
	if strings.Contains(d.Screen(), "not saved") {
		t.Fatalf("a setting was not saved:\n%s", d.Screen())
	}
}
