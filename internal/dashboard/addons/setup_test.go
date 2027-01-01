package addons

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/CeeSmag/dashygotui/dashtest"
	"github.com/CeeSmag/dashygotui/store"

	"cloudvault/internal/dashboard"
	"cloudvault/internal/dashboard/fakebackend"
	"cloudvault/internal/release"
	"cloudvault/internal/system"
)

func todo(detail string) system.Step { return system.Step{State: system.StepTodo, Detail: detail} }
func done(detail string) system.Step { return system.Step{State: system.StepDone, Detail: detail} }

// newComputer is one where nothing is set up: a laptop in a LAN with ufw, a second disk and no
// FFmpeg. What is done to it can be seen at the next look.
func newComputer() *fakebackend.Backend {
	b := fakebackend.New()
	b.Places = []system.Place{{Name: "Disk photos", Path: "/mnt/photos/CloudVault", FreeBytes: 1800 << 30}, {Name: "Disk films", Path: "/mnt/films/CloudVault", FreeBytes: 900 << 30, AsksRoot: true},
		{Name: "Home directory", Path: "/home/user/VaultStorage", FreeBytes: 97 << 30}}
	b.Update(func(s *dashboard.Snapshot) {
		s.Service.Online, s.Service.Unit, s.Service.Installed, s.Service.Desktop = false, system.ServiceStatus{}, false, true
		s.Service.Firewall.Allowed, s.Service.StorageDir = nil, "/home/user/VaultStorage"
		s.Service.Tools = system.Tools{Missing: []string{"ffmpeg", "ffprobe", "pdftoppm"}, Packages: []string{"ffmpeg", "poppler-utils"}, Manager: "apt-get"}
		s.Setup.Password, s.Setup.Storage, s.Setup.Server = todo("Not set"), todo("Not selected"), todo("Not installed")
		s.Setup.Boot, s.Setup.Network, s.Setup.Tools = todo("Off"), todo("No firewall rule"), todo("Missing")
		s.Service.Web, s.Setup.Web = "", todo("Not installed")
	})
	b.During = func(call string) {
		b.Update(func(s *dashboard.Snapshot) {
			switch call {
			case "set_password":
				s.Setup.Password = done("Set")
			case "set_storage_folder", "make_storage_folder":
				s.Setup.Storage = done("/mnt/photos/CloudVault")
			case "start":
				s.Service.Online, s.Service.Unit.Active, s.Service.Installed, s.Setup.Server = true, true, true, done("On")
			case "boot_on":
				s.Service.Unit.Enabled, s.Setup.Boot = true, done("On")
			case "allow_port":
				s.Setup.Network = done("Open")
			case "install_webapp":
				s.Service.Web, s.Setup.Web = release.Web.Version, done("Installed")
			case "install_tools":
				s.Service.Tools, s.Setup.Tools = system.Tools{Manager: "apt-get"}, done("Installed")
			case "keep_awake":
				s.Setup.Awake = done("On")
			}
		})
	}
	return b
}

// requireSaid is RequireContains for words that may go on in the next line.
func requireSaid(t *testing.T, d *dashtest.Driver, want ...string) {
	t.Helper()
	for _, words := range want {
		if !strings.Contains(oneLine(d.Screen()), words) {
			t.Errorf("not said: %q", words)
		}
	}
	if t.Failed() {
		t.Fatal(d.Screen())
	}
}

// setupWindow is CloudVault as it starts on a new computer.
func setupWindow(t *testing.T, b *fakebackend.Backend, cols, rows int) *dashtest.Driver {
	t.Helper()
	d := dashtest.New(t, dashboard.Config(store.NewMemory(), b.Deps(), Map(), "setup"), cols, rows)
	d.Tick()
	return d
}

// answerQuestions reads what will happen, and answers the two questions of a new computer.
func answerQuestions(t *testing.T, d *dashtest.Driver) {
	t.Helper()
	for range 9 {
		d.Advance(3 * time.Second)
		if d.Press("enter"); !d.Contains("Before You Start") {
			break
		}
	}
	d.RequireContains("Master Password")
	for range 2 {
		d.Type("three blue boats")
		d.Press("enter")
	}
	d.Tick()
	d.Advance(3 * time.Second)
	d.RequireContains("Select the Storage Directory", "Browse...")
	d.Press("enter")
	d.Tick()
}

func TestANewComputerIsSetUp(t *testing.T) {
	b := newComputer()
	d := setupWindow(t, b, 80, 60)
	requireSaid(t, d, "Master Password", "asks you", "Installs the binary to ~/.local/lib/cloudvault", "the cloudvault command and its man page", "Adds a desktop entry and a system tray icon", "Checks the GitHub releases once every 24 hours", "Update Check in Settings turns this off",
		"Opens port 8080 in the firewall (ufw), only for your LAN subnet", "Installs ffmpeg and poppler-utils with apt-get", "Left out: Tailscale, Disable Sleep")
	requireCalls(t, b)
	answerQuestions(t, d)
	requireCalls(t, b, "set_password three blue boats", "set_storage_folder /mnt/photos/CloudVault")
	if got := d.Execs(); len(got) != 1 {
		t.Fatalf("Execs = %q, want the password of the computer, after the questions", got)
	}
	b.SudoOK = true
	d.FinishExec(nil)
	for range 12 {
		d.Tick()
	}
	requireCalls(t, b, "set_password three blue boats", "set_storage_folder /mnt/photos/CloudVault", "start", "boot_on", "allow_port", "install_webapp", "install_tools ffmpeg poppler-utils")
	if got := d.Execs(); len(got) != 0 {
		t.Fatalf("the password of the computer was asked for again: %q", got)
	}
	d.RequireContains("7/7 ready", "What Is Next", "From a device in your LAN, open http://192.0.2.10:8080", "\u2588")
}

// A firewall that CloudVault cannot change is left out, and not ticked as if it were open.
func TestTheWindowDoesNotTickWhatNobodyChecked(t *testing.T) {
	b := newComputer()
	b.Update(func(s *dashboard.Snapshot) {
		s.Service.Firewall, s.Setup.Network = system.FirewallState{Other: "nftables"}, system.Step{State: system.StepUnknown, Detail: "Not checked"}
	})
	d := setupWindow(t, b, 100, 40)
	requireSaid(t, d, "[ ] - Open LAN Firewall Port")
	d.Press("down", "down", "down", "down", "down")
	d.RequireContains("Open LAN Firewall Port", "? Not checked")
	d.RequireAbsent("Opens port")

	b.Update(func(s *dashboard.Snapshot) {
		s.Service.Firewall, s.Setup.Network = system.FirewallState{Other: "firewalld", Noted: true}, system.Step{State: system.StepUnknown, Detail: "Rule not verified"}
	})
	d.Tick()
	d.RequireContains("\u2713 Open LAN Firewall Port")
	d.RequireAbsent("? Rule") // one sign is enough
}

// While nobody knows how the computer is, no step is said to be done, missing or wrong.
func TestTheWindowClaimsNothingBeforeTheFirstLook(t *testing.T) {
	d := startUnknown(t, newComputer())
	d.Press("tab")
	d.RequireAbsent("ready")
	d.Press("u")
	d.RequireContains("Setup Wizard", "not known yet")
	d.RequireAbsent("Missing", "Not set", "Off", "\u2713")
}

// After Reset Configuration the service is there, and its server runs with what it has read.
// The setup asks for a password and a folder, and then has the server use them.
func TestARunningServerIsRestartedForTheAnswers(t *testing.T) {
	b := newComputer()
	b.SudoOK = true
	b.Update(func(s *dashboard.Snapshot) {
		s.Service.Online, s.Service.Installed, s.Service.Unit = true, true, system.ServiceStatus{Active: true, Enabled: true, PID: 7}
		s.Setup.Server, s.Setup.Boot, s.Setup.Tools, s.Setup.Network, s.Setup.Web = done("On"), done("On"), done("Installed"), done("Open"), done("Installed")
	})
	after := b.During
	b.During = func(call string) {
		after(call)
		b.Update(func(s *dashboard.Snapshot) {
			if s.Service.Pending = (system.Pending{StorageDir: true}); call == "restart" {
				s.Service.Pending, s.Setup.Server = system.Pending{}, done("On")
			} else {
				s.Setup.Server = system.Step{State: system.StepWrong, Detail: "Restart"}
			}
		})
	}
	d := setupWindow(t, b, 100, 50)
	for range 9 {
		d.Advance(3 * time.Second)
		if d.Press("enter"); !d.Contains("Before You Start") {
			break
		}
	}
	d.Type("three blue boats")
	d.Press("enter")
	d.Type("three blue boats")
	d.Press("enter")
	d.RequireAbsent("Restart Now?") // a step of the window does it
	d.Tick()
	d.Advance(3 * time.Second)
	d.Press("enter") // the first disk
	for range 6 {
		d.Tick()
	}
	if calls := b.Calls(); len(calls) != 3 || calls[2] != "restart" {
		t.Errorf("calls %q: the server does not use the answers", calls)
	}
	d.RequireContains("What Is Next")
}

// Before the server listens to the whole internet, and not only at the end.
func TestARentedServerIsToldBefore(t *testing.T) {
	b := newComputer()
	b.Update(func(s *dashboard.Snapshot) {
		s.Service.LAN, s.Setup.Network = nil, system.Step{State: system.StepOptional, Detail: "No LAN"}
	})
	requireSaid(t, setupWindow(t, b, 80, 60), "Creates a systemd service that listens on port 8080 on all network interfaces.",
		"the HTTP port is exposed to the internet, protected only by the master password", "set Listen Address to 127.0.0.1:8080", "and use Tailscale")
	b.Update(func(s *dashboard.Snapshot) { s.Service.OnNetwork, s.Service.Desktop = false, false })
	d := setupWindow(t, b, 80, 60)
	requireSaid(t, d, "listens on port 8080 on localhost only.", "Adds a desktop entry and a system tray icon") // both are, also without one
	d.RequireAbsent("internet")
}

// Root is told what that means, and no password is announced or asked for.
func TestRootIsTold(t *testing.T) {
	b := newComputer()
	const password, warning = "administrator password", "the service will also run as root"
	d := setupWindow(t, b, 80, 60)
	requireSaid(t, d, password)
	d.RequireAbsent(warning)

	prev := dashboard.IsRoot
	t.Cleanup(func() { dashboard.IsRoot = prev })
	dashboard.IsRoot = func() bool { return true }
	setupWindow(t, b, 80, 60).RequireAbsent(password, warning) // with sudo, for a user
	b.Update(func(s *dashboard.Snapshot) { s.Service.AsRoot = true })
	d = setupWindow(t, b, 80, 60)
	requireSaid(t, d, warning)
	d.RequireAbsent(password)
}

// The question names what then happens, whatever the last look says by that time.
func TestTheDiskOfRootIsAskedFor(t *testing.T) {
	b := newComputer()
	b.SudoOK = true
	d := start(t, b)
	d.Press("2", "enter", "2", "enter")
	requireSaid(t, d, "Use This Directory?", "/mnt/films/CloudVault", "No write permission on this disk")
	d.RequireAbsent("service restarts", "are not moved") // nothing runs yet
	requireCalls(t, b)
	b.Places = nil
	b.Update(func(s *dashboard.Snapshot) { s.Setup.Storage = done("elsewhere") })
	d.Tick()
	d.Press("enter")
	requireCalls(t, b, "make_storage_folder /mnt/films/CloudVault")
}

// On a computer that runs, Enter twice must not move the cloud to another disk.
func TestAnotherDiskIsAskedForOnceThereIsOne(t *testing.T) {
	b := newComputer()
	b.Update(func(s *dashboard.Snapshot) {
		s.Setup.Storage, s.Service.StorageDir = done("~/VaultStorage"), "/home/user/VaultStorage"
	})
	d := start(t, b)
	d.Press("2", "enter")
	d.RequireContains("\u276f [3] Home directory")
	d.Press("1", "enter")
	d.RequireContains("Use This Directory?", "are not moved:", "/home/user/VaultStorage")
	requireCalls(t, b)
}

func TestSleepIsSaidAndNotTurnedRound(t *testing.T) {
	b := newComputer()
	b.SudoOK = true
	d := start(t, b)
	d.Press("2", "6", "enter")
	d.RequireContains("This will happen:", "override (sleep.conf.d) that disables suspend")
	b.Fail["keep_awake"] = errors.New("no luck")
	b.During = nil
	d.Press("enter")
	d.RequireContains("It failed: no luck")
	b.Update(func(s *dashboard.Snapshot) { s.Setup.Awake = done("On") }) // by somebody else
	delete(b.Fail, "keep_awake")
	d.Tick()
	d.Press("r", "enter")
	requireCalls(t, b, "keep_awake true", "keep_awake true")
	d.Press("esc", "2", "6", "enter")
	d.RequireContains("Enable Sleep?")
	d.Press("enter")
	requireCalls(t, b, "keep_awake true", "keep_awake true", "keep_awake false")
}

// What there is to do at the end is true for the computer it is said of.
func TestWhatIsNext(t *testing.T) {
	for name, tc := range map[string]struct {
		change      func(*dashboard.Snapshot)
		says, hides []string
	}{
		"at home":            {func(*dashboard.Snapshot) {}, []string{"in your LAN, open http://192.0.2.10:8080"}, []string{"If it does not respond", "tailnet"}},
		"nftables":           {func(s *dashboard.Snapshot) { s.Service.Firewall = system.FirewallState{Other: "nftables"} }, []string{"allow port 8080 in the firewall nftables"}, nil},
		"firewalld":          {func(s *dashboard.Snapshot) { s.Service.Firewall = system.FirewallState{Other: "firewalld"} }, []string{"in your LAN"}, []string{"If it does not respond"}},
		"a rented server":    {func(s *dashboard.Snapshot) { s.Service.LAN = nil }, []string{"No private LAN address", "include the step Tailscale", "Listen Address to 127.0.0.1:8080"}, []string{"in your LAN", "http://"}},
		"this computer only": {func(s *dashboard.Snapshot) { s.Service.OnNetwork, s.Service.LAN = false, nil }, []string{"localhost only: 127.0.0.1:8080", "include the step Tailscale"}, []string{"http://", "VPS"}},
		"rented, with Tailscale": {func(s *dashboard.Snapshot) {
			s.Service.LAN, s.Tailscale.Mesh.Connected, s.Tailscale.Mesh.ServeURL = nil, true, "https://cloudvault.example.ts.net"
		}, []string{"open https://cloudvault.example.ts.net", "Listen Address"}, []string{"include the step Tailscale"}},
		"without the web app": {func(s *dashboard.Snapshot) {
			s.Service.Web, s.Tailscale.Mesh.Connected, s.Tailscale.Mesh.ServeURL = "", true, "https://cloudvault.example.ts.net"
		}, []string{"API only (VaultDrive)", "Web App"}, []string{"http", "in your LAN"}},
		"browsers are off": {func(s *dashboard.Snapshot) { s.Settings.Webapp = false }, []string{"API only (VaultDrive)", "Web App"}, []string{"http"}},
		"with Tailscale": {func(s *dashboard.Snapshot) {
			s.Tailscale.Mesh.Connected, s.Tailscale.Mesh.ServeURL = true, "https://cloudvault.example.ts.net"
		}, []string{"in your LAN", "From a device in your tailnet, open https://cloudvault.example.ts.net"}, nil},
	} {
		s := dashboard.State{Snap: fakebackend.Typical()}
		tc.change(&s.Snap)
		said := strings.Join(setupNext(s), "\n")
		for _, want := range tc.says {
			if !strings.Contains(said, want) {
				t.Errorf("%s: no %q in\n%s", name, want, said)
			}
		}
		for _, not := range tc.hides {
			if strings.Contains(said, not) {
				t.Errorf("%s: %q in\n%s", name, not, said)
			}
		}
	}
}
