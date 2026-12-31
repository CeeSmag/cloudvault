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
	s.Setup.Server = system.Step{State: system.StepTodo, Detail: "Stopped"}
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
	requireSaid(t, d, "Nothing was changed: the password of this computer was not given, or this account may not use sudo")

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
	d.RequireContains("Your cloud is on already")
}

func TestJournal(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Press("l")
	if got := d.Execs(); len(got) != 1 || got[0] != "journalctl -u cloudvault -f" {
		t.Fatalf("Execs = %q", got)
	}
	d.FinishExec(errors.New("signal: interrupt"))
	d.RequireContains("Back from the log.")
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
	d.RequireAbsent("Stop CloudVault and Exit?")
	if d.Quit() {
		t.Fatal("a no closes the dashboard")
	}
}

// chooseFolder opens Files Folder on a folder that holds only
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
	d.RequireContains("Where Shall the Files Go?")
	d.Press("enter") // Another folder..., as no disk is the one of now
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
	d.RequireAbsent("Use This Folder?")
	d.RequireContains("uploads") // the folders again, to choose another one
	d.Press("q")
	requireCalls(t, b)
	requireRow(t, d, 2, "Files Folder")
}

// openLimits chooses an entry of Storage Limits.
func openLimits(t *testing.T, b *fakebackend.Backend, entry string) *dashtest.Driver {
	t.Helper()
	d := start(t, b)
	d.Press("1", "0", "enter")
	d.RequireContains("No limit", "Set a limit...", "Keep free for the computer...", "now 1 GB")
	d.Press(entry, "enter")
	return d
}

// A size that does not fit is refused beside what was typed, to be corrected there.
func TestStorageLimitOutOfRange(t *testing.T) {
	b := fakebackend.New()
	b.Fail["set_storage_limit"] = errors.New("the storage limit cannot be lower than 500 MB")
	d := openLimits(t, b, "2")
	d.Type("100MB")
	d.Press("enter")
	d.RequireContains("cannot be lower than 500 MB", "100MB")
	delete(b.Fail, "set_storage_limit")
	d.Press("ctrl+u")
	d.Type("20GB")
	d.Press("enter")
	requireCalls(t, b, "set_storage_limit 100MB", "set_storage_limit 20GB")
	d.RequireAbsent("Set a limit...")
}

func TestStorageLimitThatStopsUploadsAsksFirst(t *testing.T) {
	for entry, tt := range map[string]struct{ size, says, call string }{
		"2": {"500MB", "The folder already holds 1.0 GB", "set_storage_limit 500MB"},
		"3": {"99GB", "less than its 50 GB limit", "set_disk_reserve 99GB"},
	} {
		b := fakebackend.New()
		b.Update(func(s *dashboard.Snapshot) { s.Settings.StorageLimitMB = 50 << 10 })
		d := openLimits(t, b, entry)
		d.Type(tt.size)
		d.Press("enter")
		d.RequireContains(tt.says, "Save it")
		requireCalls(t, b)
		d.Press("esc")
		d.RequireContains(tt.size) // still there to be changed
		d.Press("enter", "enter")
		requireCalls(t, b, tt.call)
	}
}

func TestNoStorageLimit(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Settings.StorageLimitMB = 2048 })
	openLimits(t, b, "1")
	requireCalls(t, b, "set_storage_limit 0")
}

// With a limit the highlight is on that: Enter twice must not take it away.
func TestStorageLimitsOpenOnWhatIsSet(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Settings.StorageLimitMB = 2048 })
	d := start(t, b)
	d.Press("1", "0", "enter", "enter")
	d.RequireContains("A size such as 20GB")
	requireCalls(t, b)
}

func TestLittleRoomIsSaid(t *testing.T) {
	for left, says := range map[int64]string{1 << 30: "[! 1.0 GB left]", 50 << 30: "[1 GB kept free]", -1: "[1 GB kept free]"} {
		b := fakebackend.New()
		b.Update(func(s *dashboard.Snapshot) { s.Settings.RoomBytes = left })
		d := start(t, b)
		d.Press("tab")
		d.RequireContains(says)
	}
}

// A server that was started without the service runs all the same.
func TestTheSystemPanelOfAServerWithoutTheService(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Service.Unit = system.ServiceStatus{} })
	d := start(t, b)
	d.Press("tab", "tab")
	d.RequireContains("[✓ Running]", "Service   Port 0.0.0.0:8080")
	d.RequireAbsent("PID")
	b.Update(stopped)
	d.Tick()
	d.RequireContains("[✗ Stopped]", "Service   stopped")
}

// What was not measured or cannot be read is not 0.
func TestTheSystemPanelClaimsNothing(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) {
		s.Settings.Vault, s.Settings.Disk, s.Settings.RoomBytes = system.Vault{}, system.Disk{}, -1
	})
	d := start(t, b)
	d.Press("tab")
	d.RequireContains("[- Not known]")
	d.Press("1", "2", "enter")
	d.RequireContains("This deletes everything in the trash for good")
	d.Press(letters("delete")...)
	requireCalls(t, b, "empty_trash")
	d.Press("tab")
	d.RequireContains("Cloud     not known", "Disk      not readable")
	d.RequireAbsent("0 B free")
}

func TestStorageLimitBadge(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) {
		s.Settings.StorageLimitMB, s.Settings.RoomBytes = 2048, 0
		s.Service.Pending.StorageLimit = true
	})
	d := start(t, b)
	d.RequireContains("[! Needed for your changes]")
	d.Press("tab")
	d.RequireContains("[✗ Full]")
	b.Update(func(s *dashboard.Snapshot) { s.Settings.RoomBytes = 1 << 30 })
	d.Tick()
	d.RequireContains("[! Restart, then 2 GB, 1 GB kept free]")
	b.Update(func(s *dashboard.Snapshot) { s.Service.Pending.StorageLimit = false })
	d.Tick()
	d.RequireContains("[2 GB, 1 GB kept free]")
}

// A saved setting that the running server does not use yet says so on its row, with what
// was chosen, and on Restart CloudVault.
func TestSettingsThatWaitForARestart(t *testing.T) {
	tests := map[string]struct {
		pending system.Pending
		window  []string // the keys that lead to the row
		row     string
	}{
		"trash days":     {system.Pending{TrashDays: true}, nil, `Keep Deleted Files\s+\[! Restart, then 30 days\]`},
		"junk files":     {system.Pending{Junk: true}, nil, `Hide Junk Files\s+\[! Restart, then On\]`},
		"listen address": {system.Pending{Listen: true}, []string{"5", "enter"}, `Who Can Connect\s+\[! Restart, then Home network\]`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			b := fakebackend.New()
			d := start(t, b)
			d.RequireAbsent("Needed for your changes")
			b.Update(func(s *dashboard.Snapshot) { s.Service.Pending = tt.pending })
			d.Tick()
			d.RequireContains("[! Needed for your changes]")
			d.Press("tab")
			d.Press(tt.window...)
			if !regexp.MustCompile(tt.row).MatchString(d.Screen()) {
				t.Fatalf("no row %s:\n%s", tt.row, d.Screen())
			}
			d.Resize(80, 24)
			d.RequireContains("[! Restart")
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
	d.RequireContains("Current: 30 days", "also count for what is in the trash already")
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
	d.RequireContains("Away From Home", "Not logged in", "Remote Access", "Log Out")

	d.Press("2", "enter")
	requireCalls(t, b, "ts_login")
	d.RequireContains("Getting a login link from Tailscale")

	b.Update(func(s *dashboard.Snapshot) {
		s.Tailscale.Service.AuthURL = "https://login.example.ts.net/a/123"
	})
	d.Tick()
	d.RequireContains("https://login.example.ts.net/a/123", "then approve this server", "█", "Copy the link")

	b.Update(func(s *dashboard.Snapshot) {
		s.Tailscale.LoggedIn, s.Tailscale.Service.LoginName = true, "user@example.com"
		s.Tailscale.Service.AuthURL = ""
	})
	d.Tick()
	d.RequireContains("Logged in as user@example.com")
	d.Press("esc")
	requireCalls(t, b, "ts_login") // a finished login is not cancelled
}

// Who closes the pop-up may be approving on the phone just then: the login goes on.
func TestTailscaleLoginGoesOnWhenClosed(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Press("t", "2", "enter", "esc")
	b.Update(func(s *dashboard.Snapshot) { s.Tailscale.Service.AuthURL = "https://login.example.ts.net/a/123" })
	d.Tick()
	d.RequireContains("[! Waits for you]")
	d.RequireAbsent("login.example.ts.net")
	d.Press("2", "enter") // the same link again, and no new one
	d.RequireContains("https://login.example.ts.net/a/123", "New link")
	requireCalls(t, b, "ts_login")
}

func TestTailscaleLoginLinkOpensInTheBrowserOfADesktop(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Tailscale.Service.AuthURL = "https://login.example.ts.net/a/123" })
	d := start(t, b)
	d.Press("t", "2", "enter")
	d.RequireAbsent("Open in browser")
	b.Update(func(s *dashboard.Snapshot) { s.Service.Desktop = true })
	d.Tick()
	d.RequireContains("Open in browser")
	d.Press("o")
	requireCalls(t, b, "open_login_link")
}

func TestTailscaleLoginAgainAsksFirst(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Tailscale.LoggedIn = true })
	d := start(t, b)
	d.Press("t", "2", "enter")
	d.RequireContains("Already Logged In")
	d.Type("yes")
	d.Press("enter")
	requireCalls(t, b, "ts_login_again")
}

func TestTailscaleLoginOfAServerThatIsAway(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Tailscale.Err = "it does not answer" })
	d := start(t, b)
	d.Press("t", "2", "enter")
	requireCalls(t, b)
	d.RequireContains("✗ it does not answer")
	d.RequireAbsent("Getting a login link")
}

func TestTailscaleLoginThatTheServerGaveUp(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Press("t", "2", "enter")
	b.Update(func(s *dashboard.Snapshot) { s.Tailscale.Service.LoginError = "nobody approved it" })
	d.Tick()
	d.RequireContains("✗ nobody approved it. Press r to try again.")
	d.Press("esc", "2", "enter") // and the row starts a new one
	requireCalls(t, b, "ts_login", "ts_login")
}

// A certificate is there only with https.
func TestMonitorClaimsNoCertificateWithoutHTTPS(t *testing.T) {
	for url, says := range map[string]string{"http://cloudvault.example.ts.net": "HTTPS    off", "https://cloudvault.example.ts.net": "with a certificate"} {
		b := fakebackend.New()
		b.Update(func(s *dashboard.Snapshot) {
			s.Tailscale.Mesh.Connected, s.Tailscale.Mesh.ServeActive, s.Tailscale.Mesh.ServeURL = true, true, url
		})
		d := start(t, b)
		d.Press("tab", "tab")
		d.RequireContains(url, says)
	}
}

// Beside the number of those that are connected stand their names, and not everybody's.
func TestThePeersThatAreConnected(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) {
		m := &s.Tailscale.Mesh
		m.PeersCount, m.PeersList, m.ActivePeersCount, m.ActivePeersList = 2, []string{"phone", "laptop"}, 1, []string{"phone"}
	})
	d := start(t, b)
	d.Press("tab", "tab")
	d.RequireContains("1 connected │ 2 known phone")
	d.RequireAbsent("laptop")
}

func TestTheNetworkWindowOfThisComputerOnly(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Service.OnNetwork, s.Service.LAN = false, nil })
	d := start(t, b)
	d.Press("5", "enter")
	d.RequireContains("this computer only")
	d.RequireAbsent("in no home network")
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
	d.RequireContains("https://login.example.ts.net/a/123", "New link")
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
	d.RequireContains("Waiting for your cloud")

	b.Update(func(s *dashboard.Snapshot) { loggedIn(s); s.Tailscale.Err = "" })
	d.Tick()
	d.RequireContains("Getting a login link from Tailscale")
	d.RequireAbsent("✓ Logged in as")
}

// A request that fails says so.
func TestTailscaleLoginAgainFails(t *testing.T) {
	b := fakebackend.New()
	b.Fail["ts_login_again"] = errors.New("the server is still starting")
	d := loginAgain(t, b)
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
	d.RequireContains("Health and Logs", "Find the Fault", "[✓ Healthy]", "What Happens Now")
	d.Press("2", "enter")
	d.RequireContains("What Happens Now", "CloudVault started", "something failed")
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
	d.RequireContains("What Happens Now", "CloudVault started")
}

func TestResetAllThenNewPasswordAndRestart(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Type("98")
	d.Press("enter")
	d.Type("reset")
	d.Press("enter")
	requireCalls(t, b, "reset_all")
	waitsAfter(b, "set_password")
	d.RequireContains("Master Password ┌", "Without one your cloud lets")
	d.Press("enter") // on nothing
	d.RequireContains("needs at least 8 characters")
	d.RequireAbsent("Nothing was changed")
	for range 2 {
		d.Type("new-password")
		d.Press("enter")
	}
	requireCalls(t, b, "reset_all", "set_password new-password")
	d.RequireContains("Restart Now?")
	d.Press("enter")
	requireCalls(t, b, "reset_all", "set_password new-password", "restart")
}

func TestUninstall(t *testing.T) {
	// What was typed, and the folder that goes: the one that the question has named.
	tests := map[string]string{"": "", "delete-storage": "/home/user/CloudVault"}
	for typed, folder := range tests {
		t.Run("typed "+typed, func(t *testing.T) {
			d := start(t, fakebackend.New())
			d.Type("99")
			d.Press("enter")
			d.Type("uninstall")
			d.Press("enter")
			d.RequireContains("Keep Your Files?")
			if typed != "" {
				d.Type(typed)
			}
			d.Press("enter")
			if !d.Quit() || d.Exit().Reason != "uninstall" || d.Exit().Message != folder {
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
	d.RequireContains("Empty the Trash?", "2 items")
	d.Type("nope")
	d.Press("enter")
	requireCalls(t, b)
	d.Type("delete")
	d.Press("enter")
	requireCalls(t, b, "empty_trash")
}

// The count is up to half a minute old. What came since then is deleted by nobody who was
// not asked.
func TestAnEmptyTrashIsLeftAlone(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Settings.Vault.TrashBytes, s.Settings.Vault.TrashCount = 0, 0 })
	d := start(t, b)
	d.Press("tab")
	d.RequireContains("[- Empty]")
	d.Press("1", "2", "enter")
	d.RequireAbsent("Empty the Trash?")
	d.RequireContains("The trash was empty")
	requireCalls(t, b)
}

// openFirewall opens the row, ready to block the port.
func openFirewall(t *testing.T, b *fakebackend.Backend) *dashtest.Driver {
	t.Helper()
	d := start(t, b)
	d.Press("5", "enter", "2", "enter")
	d.RequireContains("Open for your home [current]", "Closed")
	d.Press("2", "enter")
	d.RequireContains("Close Port 8080?", "192.0.2.0/24")
	requireCalls(t, b)
	return d
}

func TestFirewallBlockAsksFirst(t *testing.T) {
	b := fakebackend.New()
	d := openFirewall(t, b)
	d.Press("enter")
	d.FinishExec(nil) // and sudo need not remember it
	requireCalls(t, b, "block_port")
	d.RequireContains("Port blocked.")
}

// Whatever happens while the question is open, a yes to "Close Port?" opens nothing.
func TestFirewallBlockNeverAllows(t *testing.T) {
	for name, change := range map[string]func(*system.FirewallState){
		"in another network by now": func(fw *system.FirewallState) { fw.OtherNetwork = true },
		"the rules are gone":        func(fw *system.FirewallState) { fw.Allowed = nil },
		"not readable any more":     func(fw *system.FirewallState) { fw.Allowed, fw.ReadErr = nil, errFake },
	} {
		t.Run(name, func(t *testing.T) {
			b := fakebackend.New()
			b.SudoOK = true
			d := openFirewall(t, b)
			b.Update(func(s *dashboard.Snapshot) { change(&s.Service.Firewall) })
			d.Tick()
			d.Press("enter")
			requireCalls(t, b, "block_port")
		})
	}
}

// Blocking fails while a rule of somebody else is there, and says to remove that with ufw.
// Who does so and tries again must not open the port, and sees how it stands.
func TestFirewallBlockAgain(t *testing.T) {
	for name, again := range map[string][]string{"there": {"enter", "enter"}, "with the row": {"esc", "2", "enter"}} {
		t.Run(name, func(t *testing.T) {
			b := fakebackend.New()
			b.SudoOK = true
			b.Fail["block_port"] = errors.New("port 8080 is still open: CloudVault did not make this rule. Remove it yourself with sudo ufw")
			d := openFirewall(t, b)
			d.Press("enter")
			d.RequireContains("port 8080 is still open", "Closed")
			b.Update(portShut)
			d.Tick()
			d.Press(again...)
			if b.Called("allow_port") {
				t.Errorf("nobody asked to open it: %v", b.Calls())
			}
			d.Press("esc", "esc")
			d.Tick()
			d.Press("5", "enter")
			d.RequireContains("[✗ Closed]")
		})
	}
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
