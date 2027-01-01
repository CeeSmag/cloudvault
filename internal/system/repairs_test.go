package system

import (
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/rows"
)

// runningWhenStarted makes the service answer once systemd has started it.
func runningWhenStarted(t *testing.T, sys *fakeSystem) {
	t.Helper()
	prev := serviceOnline
	serviceOnline = func(string) bool { return sys.ran("systemctl start cloudvault") }
	t.Cleanup(func() { serviceOnline = prev })
}

func noUnit(t *testing.T) {
	t.Helper()
	remove := func() {
		if err := os.RemoveAll(filepath.Dir(serviceUnitPath)); err != nil {
			t.Error(err)
		}
	}
	remove()
	t.Cleanup(remove)
}

// noCommand is a computer without the command cloudvault. It returns where that would be.
func noCommand(t *testing.T) string {
	t.Helper()
	link := filepath.Join(testHome, ".local", "bin", "cloudvault")
	remove := func() { _, _ = os.Remove(link), os.Remove(systemCommandLink) }
	remove()
	t.Cleanup(remove)
	return link
}

func TestStartInstallsAMissingService(t *testing.T) {
	savedConfig(t)
	noUnit(t)
	link, out := noCommand(t), taskOutput(t)
	sys := installFakeSystem(t)
	runningWhenStarted(t, sys)

	msg, err := (Service{}).Start(t.Context())
	if err != nil || !strings.Contains(msg, "Service started: http") || !strings.Contains(msg, rows.Boot) {
		t.Fatalf("Start on a new machine: %q %v", msg, err)
	}
	unit, err := os.ReadFile(serviceUnitPath)
	if err != nil || UnitExecStart(string(unit)) != InstalledBinaryPath() {
		t.Fatalf("the service was not installed: %v\n%s", err, unit)
	}
	if sys.ran("enable") {
		t.Fatalf("nobody asked for the start at boot: %v", sys.cmds)
	}
	if to, err := os.Readlink(link); err != nil || to != InstalledBinaryPath() || !strings.Contains(out.String(), "Configuring systemd service") {
		t.Fatalf("the command cloudvault leads to %q %v; the user has read %q", to, err, out)
	}
	if entry, err := os.ReadFile(filepath.Join(config.DesktopDir(false), "cloudvault.desktop")); err != nil || !strings.Contains(string(entry), link) {
		t.Fatalf("the menu of the desktop: %s %v", entry, err)
	}

	sys.cmds = nil
	msg, err = (Service{}).Start(t.Context())
	if err != nil || strings.Contains(msg, rows.Boot) || sys.ran("install") {
		t.Fatalf("the second start installs nothing: %q %v %v", msg, err, sys.cmds)
	}
}

// Start at boot may come before the first start. Whoever installs the service adds the command
// and the menu entry with it: the download may be deleted then.
func TestStartAtBootAddsTheCommand(t *testing.T) {
	savedConfig(t)
	noUnit(t)
	link := noCommand(t)
	installFakeSystem(t)
	if _, err := (Service{}).SetBoot(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if to, err := os.Readlink(link); err != nil || to != InstalledBinaryPath() || !fileExists(filepath.Join(config.DesktopDir(false), "cloudvault.desktop")) {
		t.Errorf("there is no way back in: the command leads to %q %v", to, err)
	}
}

// The command that is there already stays, whatever it is.
func TestStartLeavesACommandThatIsThere(t *testing.T) {
	savedConfig(t)
	noUnit(t)
	link := noCommand(t)
	writeExe(t, link, "made by hand", time.Now())
	runningWhenStarted(t, installFakeSystem(t))
	if msg, err := (Service{}).Start(t.Context()); err != nil || strings.Contains(msg, "Note: ") {
		t.Fatalf("%q %v", msg, err)
	}
	if data, err := os.ReadFile(link); err != nil || string(data) != "made by hand" {
		t.Fatalf("%s %v", data, err)
	}
}

// Nothing is installed for a server that could not start.
func TestStartWithoutAPasswordInstallsNothing(t *testing.T) {
	savedConfig(t)
	noUnit(t)
	sys := installFakeSystem(t)
	if err := config.Update(func(c *config.Config) { c.MasterPassword = "" }); err != nil {
		t.Fatal(err)
	}
	if _, err := (Service{}).Start(t.Context()); err == nil || !strings.Contains(err.Error(), rows.Password) || len(sys.cmds) > 0 {
		t.Fatalf("%v, commands %v", err, sys.cmds)
	}
}

// Nothing is installed for a port that another program has. One that belongs to CloudVault is
// no reason, also when its server takes its time to answer.
func TestStartWithATakenPort(t *testing.T) {
	savedConfig(t)
	noUnit(t)
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := config.Update(func(c *config.Config) { c.ListenAddr = other.Addr().String() }); err != nil {
		t.Fatal(err)
	}
	sys := installFakeSystem(t)
	runningWhenStarted(t, sys)
	prevAddr := runningListenAddr
	t.Cleanup(func() { runningListenAddr = prevAddr })
	runningListenAddr = func() string { return "" } // it would wait for the answer
	port := ListenPort(other.Addr().String())
	if _, err := (Service{}).Start(t.Context()); err == nil || !strings.Contains(err.Error(), "port "+port+" is already in use by another process") || !strings.Contains(err.Error(), rows.Listen) || len(sys.cmds) > 0 || fileExists(serviceUnitPath) {
		t.Fatalf("%v, commands %v", err, sys.cmds)
	}
	prevPIDs := serverPIDs
	t.Cleanup(func() { serverPIDs = prevPIDs })
	serverPIDs = func() []int { return []int{4242} }
	if _, err := (Service{}).Start(t.Context()); err != nil {
		t.Errorf("a server of our own that does not answer: %v", err)
	}
}

// The same for the two other ways to a service.
func TestNoWayInstallsForATakenPort(t *testing.T) {
	for name, install := range map[string]func() error{
		"service install":        func() error { return InstallService(loadConfig(), io.Discard) },
		"service install --user": func() error { return InstallUserService(loadConfig(), io.Discard) },
		"start with the PC":      func() error { _, err := (Service{}).SetBoot(t.Context(), true); return err },
	} {
		t.Run(name, func(t *testing.T) {
			savedConfig(t)
			noUnit(t)
			_ = os.Remove(UserServiceUnitPath())
			other, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			if err := config.Update(func(c *config.Config) { c.ListenAddr = other.Addr().String() }); err != nil {
				t.Fatal(err)
			}
			sys := installFakeSystem(t)
			prevAddr := runningListenAddr
			t.Cleanup(func() { runningListenAddr = prevAddr })
			runningListenAddr = func() string { return "" } // it would wait for the answer
			if err := install(); err == nil || !strings.Contains(err.Error(), "in use by another process") || len(sys.cmds) > 0 || fileExists(UserServiceUnitPath()) {
				t.Errorf("%v, commands %v", err, sys.cmds)
			}
		})
	}
}

// The service file of an older version cannot be run where SELinux watches (Fedora). Start has
// the rights to renew it; opening the dashboard asks for no password because of that.
func TestStartRenewsAServiceFileWithoutEnv(t *testing.T) {
	cfg := savedConfig(t)
	noUnit(t)
	sys := installFakeSystem(t)
	runningWhenStarted(t, sys)
	if _, err := (Service{}).Start(t.Context()); err != nil { // installs it
		t.Fatal(err)
	}
	now, err := os.ReadFile(serviceUnitPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(serviceUnitPath, []byte(strings.ReplaceAll(string(now), "ExecStart="+viaEnv, "ExecStart=")), 0o600); err != nil {
		t.Fatal(err)
	}
	sys.cmds = nil
	if LaunchChecks(cfg, io.Discard); len(sys.cmds) > 0 {
		t.Errorf("opening the dashboard ran %v", sys.cmds)
	}
	msg, err := (Service{}).Start(t.Context())
	if data, rerr := os.ReadFile(serviceUnitPath); err != nil || rerr != nil || string(data) != string(now) || strings.Contains(msg, rows.Boot) {
		t.Errorf("%q %v, and the file is\n%s", msg, err, data)
	}
}

func TestStartReportsAFailedInstallation(t *testing.T) {
	savedConfig(t)
	noUnit(t)
	sys := installFakeSystem(t)
	sys.failOn = "install -m"
	if _, err := (Service{}).Start(t.Context()); err == nil || !strings.Contains(err.Error(), "installing the service") || sys.ran("systemctl start") {
		t.Fatalf("Start = %v, commands %v", err, sys.cmds)
	}
}

// Somebody who uses the service of their own account keeps it: a second one
// for the whole computer would fight over the port.
func TestStartUsesTheUserService(t *testing.T) {
	savedConfig(t)
	noUnit(t)
	sys := installFakeSystem(t)
	if err := os.MkdirAll(filepath.Dir(UserServiceUnitPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(UserServiceUnitPath(), []byte("[Service]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prev, online := runUserSystemctl, serviceOnline
	var user []string
	serviceOnline = func(string) bool { return len(user) > 0 }
	runUserSystemctl = func(args ...string) error { user = append(user, strings.Join(args, " ")); return nil }
	t.Cleanup(func() { runUserSystemctl, serviceOnline = prev, online; _ = os.Remove(UserServiceUnitPath()) })
	if _, err := (Service{}).Start(t.Context()); err != nil || !slices.Contains(user, "start cloudvault") || len(sys.cmds) > 0 {
		t.Fatalf("Start = %v, user %v, system %v", err, user, sys.cmds)
	}
}

func TestInstallServiceWaitsForThePassword(t *testing.T) {
	cfg := freshConfig(t)
	cfg.MasterPassword, cfg.ListenAddr = "", "127.0.0.1:1"
	noUnit(t)
	sys := installFakeSystem(t)
	var out strings.Builder
	if err := InstallService(cfg, &out); err != nil {
		t.Fatal(err)
	}
	if !sys.ran("systemctl enable cloudvault") || sys.ran("--now") || sys.ran("systemctl start") {
		t.Fatalf("without a password the service must not start: %v", sys.cmds)
	}
	if !strings.Contains(out.String(), "password") {
		t.Fatalf("nothing says why it does not run: %s", out.String())
	}

	// The dashboard asks for the password next, and then starts what waits.
	cfg.MasterPassword = "test-password"
	runningWhenStarted(t, sys)
	LaunchChecks(cfg, io.Discard)
	if !sys.ran("systemctl start cloudvault") {
		t.Fatalf("the service was not started once there was a password: %v", sys.cmds)
	}
	if hasResumeMarker() {
		t.Fatal("it would be started at every launch")
	}

	sys.cmds = nil
	if err := InstallService(cfg, io.Discard); err != nil || !sys.ran("systemctl enable --now cloudvault") {
		t.Fatalf("with a password: %v %v", err, sys.cmds)
	}
}

// gone is a config whose folder was served and is no longer there.
func gone(t *testing.T) config.Config {
	t.Helper()
	cfg := savedConfig(t)
	dir := filepath.Join(t.TempDir(), "vault")
	if _, err := (Settings{}).SetStorageFolder(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	cfg.StorageDir, cfg.TrashDir = dir, filepath.Join(dir, ".trash")
	return cfg
}

func TestMissingDisk_DashboardAndStart(t *testing.T) {
	cfg := gone(t)
	noUnit(t)
	sys := installFakeSystem(t)
	st := ReadServiceState(t.Context(), cfg)
	step := ReadSetup(cfg, st, RemoteStatus{}, false).Storage
	if !step.IsWrong() || step.Detail != "Not found" {
		t.Fatalf("row [2] = %+v", step)
	}
	st.Unit.Active = true // systemd is trying
	if server := ReadSetup(cfg, st, RemoteStatus{}, false).Server; !server.IsWrong() || server.Detail != "Not found" {
		t.Fatalf("row [3] = %+v", server)
	}
	if st.NeedsSudo[ActStart] {
		t.Fatal("no password for a start that cannot work")
	}
	_, err := (Service{}).Start(t.Context())
	if err == nil || !strings.Contains(err.Error(), "Mount its disk") || !strings.Contains(err.Error(), "reboot the host if the disk is connected") || !strings.Contains(err.Error(), rows.Folder) || !strings.Contains(err.Error(), "not lost") {
		t.Fatalf("Start = %v", err)
	}
	if sys.ran("systemctl start") {
		t.Fatalf("started without the disk: %v", sys.cmds)
	}
	// Before the dashboard opens there is no row to name.
	if err := markResume(); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	LaunchChecks(cfg, &out)
	if !strings.Contains(out.String(), rows.Plain("select a directory ("+rows.Folder+")")) {
		t.Errorf("a launch says %q", out.String())
	}
	if _, err := measureVault(cfg); err == nil {
		t.Fatal("there is nothing to measure")
	}
	if _, err := os.Stat(cfg.StorageDir); !os.IsNotExist(err) {
		t.Fatalf("the dashboard made the folder: %v", err)
	}
}

// A server that refuses to start ends with an error, and systemd tries again
// only until the start limit.
func TestUnitsGiveUpOnAServerThatCannotStart(t *testing.T) {
	number := func(unit, key string) int {
		m := regexp.MustCompile(`(?m)^` + key + `=(\d+)s?$`).FindStringSubmatch(unit)
		if m == nil {
			t.Fatalf("no %s in\n%s", key, unit)
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, unit := range []string{ServiceUnit(ServiceUnitParams{}), UserServiceUnit(ServiceUnitParams{})} {
		if number(unit, "StartLimitBurst")*number(unit, "RestartSec") >= number(unit, "StartLimitIntervalSec") {
			t.Fatalf("systemd never reaches its start limit:\n%s", unit)
		}
		if number(unit, "StartLimitBurst")*number(unit, "RestartSec") < 180 {
			t.Fatalf("a disk that comes some minutes after the start of the computer comes too late:\n%s", unit)
		}
	}
}

func TestFirewallSaysOnlyWhatIsKnown(t *testing.T) {
	const (
		conf  = "ENABLED=yes\n"
		home  = "### tuple ### allow tcp 8080 0.0.0.0/0 any 192.0.2.0/24 in\n"
		phone = "### tuple ### allow tcp 8080 0.0.0.0/0 any 192.0.2.7 in\n"
		any   = "### tuple ### allow tcp 8080 0.0.0.0/0 any 0.0.0.0/0 in\n"
		old   = "### tuple ### allow tcp 8080 0.0.0.0/0 any 198.51.100.0/24 in\n"
	)
	tests := map[string]struct {
		conf, rules, other string
		unreadable         bool
		lan                []string
		state              StepState
		detail             string
	}{
		"no firewall":                {state: StepDone, detail: "Open"},
		"another firewall":           {other: "firewalld", state: StepUnknown, detail: "Not checked"},
		"ufw blocks":                 {conf: conf, state: StepWrong, detail: "Port blocked"},
		"ufw blocks beside another":  {conf: conf, other: "nftables", state: StepWrong, detail: "Port blocked"},
		"open at home":               {conf: conf, rules: home, state: StepDone, detail: "Open"},
		"open for a few at a time":   {conf: conf, rules: strings.Replace(home, "allow", "limit", 1), state: StepDone, detail: "Open"},
		"open for one phone":         {conf: conf, rules: phone, state: StepDone, detail: "Open"},
		"open for everybody":         {conf: conf, rules: any, state: StepDone, detail: "Open"},
		"open, and another firewall": {conf: conf, rules: home, other: "firewalld", state: StepUnknown, detail: "Not checked"},
		"a new router":               {conf: conf, rules: old, state: StepWrong, detail: "Other subnet"},
		"a new router, both rules":   {conf: conf, rules: old + home, state: StepDone, detail: "Open"},
		"no network today":           {conf: conf, rules: old, lan: []string{}, state: StepDone, detail: "Open"},
		"off, rules nobody may read": {conf: "ENABLED=no\n", rules: home, unreadable: true, state: StepDone, detail: "Open"},
		"rules nobody may read":      {conf: conf, rules: home, unreadable: true, state: StepUnknown, detail: "Not checked"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			prevOther, prevLAN, prevUFW := otherFirewall, lanSubnets, UFWBinary
			UFWBinary = "no-such-ufw" // only its files say that it is there
			t.Cleanup(func() {
				otherFirewall, lanSubnets, UFWBinary = prevOther, prevLAN, prevUFW
				_ = os.RemoveAll(filepath.Dir(UFWConfPath))
				invalidateFirewallCache()
			})
			otherFirewall = func() string { return tc.other }
			lanSubnets = func() []string { return []string{"192.0.2.0/24"} }
			if tc.lan != nil {
				lanSubnets = func() []string { return tc.lan }
			}
			if tc.conf != "" {
				if err := os.MkdirAll(filepath.Dir(UFWConfPath), 0o755); err != nil {
					t.Fatal(err)
				}
				mode := os.FileMode(0o644)
				if tc.unreadable {
					mode = 0
				}
				for path, data := range map[string]string{UFWConfPath: tc.conf, UFWRulesPaths[0]: tc.rules} {
					if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Chmod(UFWRulesPaths[0], mode); err != nil {
					t.Fatal(err)
				}
			}
			invalidateFirewallCache()
			setup := ReadSetup(config.Config{MasterPassword: "x"}, ServiceState{Online: true, OnNetwork: true, Port: "8080", LAN: []string{"http://192.0.2.10:8080"},
				Unit: ServiceStatus{Active: true, Enabled: true}, Firewall: ReadFirewall("8080")}, RemoteStatus{}, false)
			if setup.Network.State != tc.state || setup.Network.Detail != tc.detail {
				t.Fatalf("row [5] = %+v, want %v %q", setup.Network, tc.state, tc.detail)
			}
		})
	}
}

// rulesFile makes the file with the rules of ufw be there. What is in it, only root can say.
func rulesFile(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir()) // for the note of what was opened
	folder := filepath.Dir(UFWRulesPaths[0])
	t.Cleanup(func() { _ = os.RemoveAll(folder) })
	if err := errors.Join(os.MkdirAll(folder, 0o755), os.WriteFile(UFWRulesPaths[0], nil, 0o600)); err != nil {
		t.Fatal(err)
	}
}

// ufwRules is a ufw that is on and has rules; root may read and change it. It returns what
// was changed.
func ufwRules(t *testing.T, rules ...string) (changes *[]string) {
	t.Helper()
	prev, prevBlock := runPrivilegedOutput, firewallBlock
	t.Cleanup(func() { runPrivilegedOutput, firewallBlock = prev, prevBlock })
	firewallBlock, changes = FirewallBlockPort, &[]string{}
	rulesFile(t)
	runPrivilegedOutput = func(args ...string) (string, error) {
		switch {
		case args[0] == "cat":
			return "### tuple ### " + strings.Join(rules, "\n### tuple ### ") + "\n", nil
		case args[1] == "delete":
			rules = slices.DeleteFunc(rules, func(r string) bool {
				return strings.HasPrefix(r, "allow tcp "+args[8]+" ") && strings.HasSuffix(r, " "+args[4]+" in comment="+ownComment)
			})
		}
		*changes = append(*changes, strings.Join(args, " "))
		return "", nil
	}
	return changes
}

var ownComment = hex.EncodeToString([]byte(FirewallRuleComment))

func TestBlockPortSaysWhatStillOpensIt(t *testing.T) {
	const own = "allow tcp 8080 0.0.0.0/0 any 192.0.2.0/24 in comment=636c6f75647661756c74"
	tests := map[string]struct {
		others []string
		named  string // "" when the port is closed
	}{
		"only our rule":              {others: []string{"allow tcp 22 0.0.0.0/0 any 0.0.0.0/0 in", "allow udp 8080 0.0.0.0/0 any 0.0.0.0/0 in"}},
		"a rule made by hand":        {others: []string{"allow tcp 8080 0.0.0.0/0 any 0.0.0.0/0 in comment=" + hex.EncodeToString([]byte("my rule"))}, named: "my rule"},
		"a range":                    {others: []string{"allow tcp 8000:9000 0.0.0.0/0 any 192.0.2.7 in"}, named: "192.0.2.7"},
		"a limit":                    {others: []string{"limit tcp 8080 0.0.0.0/0 any 0.0.0.0/0 in"}, named: "0.0.0.0/0"},
		"every port for one address": {others: []string{"allow any any 0.0.0.0/0 any 192.0.2.7 in"}, named: "192.0.2.7"},
		"on one network card":        {others: []string{"allow tcp 8080 0.0.0.0/0 any 0.0.0.0/0 in_eth0"}, named: "eth0"},
		"on a card, for IPv6":        {others: []string{"allow tcp 8080 ::/0 any ::/0 in_eth0"}, named: "::/0 eth0"},
		"outgoing":                   {others: []string{"allow tcp 8080 0.0.0.0/0 any 0.0.0.0/0 out"}},
		"a rule that shuts it":       {others: []string{"deny tcp 8080 0.0.0.0/0 any 0.0.0.0/0 in"}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			savedConfig(t)
			changes := ufwRules(t, append([]string{own}, tc.others...)...)
			if err := config.Update(func(c *config.Config) { c.ListenAddr = "0.0.0.0:8080" }); err != nil {
				t.Fatal(err)
			}
			msg, err := (Service{}).BlockPort(t.Context())
			if want := []string{UFWBinary + " delete allow from 192.0.2.0/24 to any port 8080 proto tcp comment cloudvault"}; !slices.Equal(*changes, want) {
				t.Fatalf("changed %q, want only our own rule gone", *changes)
			}
			if tc.named == "" {
				if err != nil || !strings.Contains(msg, "removed for port 8080") {
					t.Fatalf("closed: %q %v", msg, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "still allowed") || !strings.Contains(err.Error(), tc.named) {
				t.Fatalf("still open: %q %v", msg, err)
			}
		})
	}
}

func TestSetListenChecksTheAddress(t *testing.T) {
	savedConfig(t)
	// 192.0.2.1 is no address of this computer; the others are no addresses.
	for _, bad := range []string{"my computer:8080", "cloudvault-host:8080", "999.1.1.1:8080", "192.0.2.1:18080", "0.0.0.0", "0.0.0.0:http", "0.0.0.0:-1"} {
		if msg, err := (Service{}).SetListen(t.Context(), bad); err == nil {
			t.Errorf("%q was saved: %s", bad, msg)
		}
	}
	if got := config.LoadConfig().ListenAddr; got != "127.0.0.1:1" {
		t.Fatalf("a refused address was saved: %q", got)
	}
	for _, good := range []string{":18080", "0.0.0.0:18080", "[::1]:18080", "localhost:18080"} {
		if _, err := (Service{}).SetListen(t.Context(), good); err != nil && !strings.Contains(good, "::1") { // no IPv6 on some machines
			t.Errorf("%q was refused: %v", good, err)
		}
	}
}

func TestPublicAddressIsNotAtHome(t *testing.T) {
	for _, listen := range []string{"203.0.113.9:8080", "[2001:db8::1]:8080"} {
		if urls := LANWebURLs(listen); len(urls) != 0 {
			t.Errorf("%s is shown as at home: %v", listen, urls)
		}
	}
	for _, listen := range []string{"10.0.0.9:8080", "[fd00::1]:8080"} {
		if urls := LANWebURLs(listen); len(urls) != 1 {
			t.Errorf("%s is not shown: %v", listen, urls)
		}
	}
}

func TestNoSudoSaysSo(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	err := realPrivilegedQuiet("true")
	if err == nil || !strings.Contains(err.Error(), "sudo is not installed") {
		t.Fatalf("without sudo: %v", err)
	}
	if _, err := realPrivilegedOutput("true"); err == nil || !strings.Contains(err.Error(), "sudo is not installed") {
		t.Fatalf("without sudo: %v", err)
	}
}

// The runners as they are outside tests: TestMain replaces them.
var realPrivilegedQuiet, realPrivilegedOutput = runPrivilegedQuiet, runPrivilegedOutput

// Another program has the port: CloudVault saves it, and does not start any more.
func TestSetListenRefusesThePortOfAnotherProgram(t *testing.T) {
	savedConfig(t)
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if msg, err := (Service{}).SetListen(t.Context(), other.Addr().String()); err == nil {
		t.Errorf("%s is in use by another program, and the server does not run there: %q", other.Addr(), msg)
	}
}

// networkStepFor is row [5] with these ufw rules, at home in 192.0.2.0/24.
func networkStepFor(t *testing.T, rules string) (Step, FirewallState) {
	t.Helper()
	prevOther, prevLAN, prevUFW := otherFirewall, lanSubnets, UFWBinary
	UFWBinary = "no-such-ufw"
	otherFirewall = func() string { return "" }
	lanSubnets = func() []string { return []string{"192.0.2.0/24"} }
	t.Cleanup(func() {
		otherFirewall, lanSubnets, UFWBinary = prevOther, prevLAN, prevUFW
		_ = os.RemoveAll(filepath.Dir(UFWConfPath))
		invalidateFirewallCache()
	})
	if err := errors.Join(os.MkdirAll(filepath.Dir(UFWConfPath), 0o755), os.WriteFile(UFWConfPath, []byte("ENABLED=yes\n"), 0o600),
		os.WriteFile(UFWRulesPaths[0], []byte(rules), 0o600)); err != nil {
		t.Fatal(err)
	}
	invalidateFirewallCache()
	fw := ReadFirewall("8080")
	return ReadSetup(config.Config{MasterPassword: "x"}, ServiceState{Online: true, OnNetwork: true, Port: "8080", LAN: []string{"http://192.0.2.10:8080"}, Firewall: fw}, RemoteStatus{}, false).Network, fw
}

// `ufw allow in on tailscale0`, the rule that Tailscale's own guide gives: nobody
// at home gets in, and the only action the dashboard then offers is to block.
func TestFirewallRuleForAnotherCardDoesNotOpenAtHome(t *testing.T) {
	step, fw := networkStepFor(t, "### tuple ### allow any any 0.0.0.0/0 any 0.0.0.0/0 in_tailscale0\n")
	if step.State == StepDone {
		t.Errorf("row [5] says %q for a port that is shut at home (rules read: %+v)", step.Detail, fw.Allowed)
	}
}

// ufw takes the first rule that fits.
func TestFirewallDenyBeforeAllowIsShut(t *testing.T) {
	step, _ := networkStepFor(t, "### tuple ### deny tcp 8080 0.0.0.0/0 any 0.0.0.0/0 in\n### tuple ### allow tcp 8080 0.0.0.0/0 any 192.0.2.0/24 in\n")
	if step.State == StepDone {
		t.Errorf("row [5] says %q for a port that is shut", step.Detail)
	}
}

// Uninstall with the files, while their disk is not connected.
func TestUninstallDeletesNothingOnAMissingDisk(t *testing.T) {
	cfg := gone(t)
	prev := runPrivileged
	runPrivileged = func(...string) error { return nil }
	t.Cleanup(func() { runPrivileged = prev })
	var out strings.Builder
	Uninstall(cfg, cfg.StorageDir, nil, &out)
	if strings.Contains(out.String(), "Storage directory deleted") {
		t.Errorf("the files are still on the disk, and it says: %s", regexp.MustCompile(`.*Storage directory deleted.*`).FindString(out.String()))
	}
	if !strings.Contains(out.String(), "its files are not affected") {
		t.Errorf("nothing says that the files are still there: %s", out.String())
	}
}

// Its own port is no other program's: from the whole network to this computer only.
func TestSetListenKeepsThePortOfTheRunningServer(t *testing.T) {
	savedConfig(t)
	own, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer own.Close()
	prev := runningListenAddr
	t.Cleanup(func() { runningListenAddr = prev })
	runningListenAddr = func() string { return "0.0.0.0:" + ListenPort(own.Addr().String()) }
	if _, err := (Service{}).SetListen(t.Context(), own.Addr().String()); err != nil {
		t.Fatalf("the port CloudVault itself uses: %v", err)
	}
}

// A server that runs but does not say where, as an older one or one with an older
// password, listens on the saved address.
func TestRunningListenAddrWithoutAnAnswer(t *testing.T) {
	saved := savedConfig(t).ListenAddr
	if got := runningListenAddr(); got != "" {
		t.Fatalf("no server runs, but one listens on %q", got)
	}
	fakeService(t, 4242, true, false, nil)
	if got := runningListenAddr(); got != saved {
		t.Fatalf("listens on %q, saved %q", got, saved)
	}
}

func TestFirewallRulesInTheirOrder(t *testing.T) {
	const (
		tuple = "### tuple ### "
		allow = tuple + "allow tcp 8080 0.0.0.0/0 any 192.0.2.0/24 in\n"
		every = tuple + "allow tcp 8080 0.0.0.0/0 any 0.0.0.0/0 in comment=636c6f75647661756c74\n"
		card  = tuple + "allow tcp 8080 0.0.0.0/0 any 0.0.0.0/0 in_wlan0 comment=636c6f75647661756c74\n"
	)
	prev := homeCard
	homeCard = func(name string) bool { return name == "wlan0" }
	t.Cleanup(func() { homeCard = prev })
	tests := map[string]struct {
		rules string
		open  bool
	}{
		"for the card at home":             {card, true},
		"shut for home, then for all":      {tuple + "reject tcp 8080 0.0.0.0/0 any 192.0.2.0/24 in\n" + every, false},
		"shut on the card at home":         {tuple + "deny any any 0.0.0.0/0 any 0.0.0.0/0 in_wlan0\n" + allow, false},
		"allowed first":                    {allow + tuple + "deny tcp 8080 0.0.0.0/0 any 0.0.0.0/0 in\n", true},
		"shut for one phone":               {tuple + "deny tcp 8080 0.0.0.0/0 any 192.0.2.7 in\n" + allow, true},
		"shut for another network":         {tuple + "deny tcp 8080 0.0.0.0/0 any 198.51.100.0/24 in\n" + allow, true},
		"another port is shut":             {tuple + "deny tcp 9090 0.0.0.0/0 any 0.0.0.0/0 in\n" + allow, true},
		"shut on a card that is elsewhere": {tuple + "deny any any 0.0.0.0/0 any 0.0.0.0/0 in_eth7\n" + allow, true},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			step, fw := networkStepFor(t, tc.rules)
			if (step.State == StepDone) != tc.open {
				t.Fatalf("row [5] says %q, open is %v (rules %+v)", step.Detail, tc.open, fw.Allowed)
			}
			if tc.rules == card && !fw.Allowed[0].Own() {
				t.Fatalf("our own rule is not known: %+v", fw.Allowed)
			}
		})
	}
}

// A setting that was saved while Start was at work stays.
func TestInstallingTheServiceKeepsTheSettings(t *testing.T) {
	stale := savedConfig(t)
	noUnit(t)
	sys := installFakeSystem(t)
	if err := config.Update(func(c *config.Config) { c.TrashTTLDays = 99 }); err != nil {
		t.Fatal(err)
	}
	if err := installUnit(stale, sys.run(t), io.Discard); err != nil {
		t.Fatal(err)
	}
	if got := config.LoadConfig().TrashTTLDays; got != 99 {
		t.Fatalf("the days were 99, and are %d", got)
	}
}

// Two networks at home. ufw goes by the order of its rules, for each network by itself.
func TestADenyShutsOnlyItsOwnNetwork(t *testing.T) {
	const wifi, cable, office = "192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24"
	shut := func(from string) FirewallRule { return FirewallRule{Source: from, Deny: true} }
	let := func(from string) FirewallRule { return FirewallRule{Source: from} }
	for name, tt := range map[string]struct {
		rules []FirewallRule
		open  int
	}{
		"the other one gets in":                {[]FirewallRule{shut(wifi), let(cable)}, 1},
		"the shut one does not":                {[]FirewallRule{shut(wifi), let(wifi)}, 0},
		"a rule for all lets the other one in": {[]FirewallRule{shut(wifi), let("0.0.0.0/0")}, 1},
		"both are shut":                        {[]FirewallRule{shut(wifi), shut(cable), let("0.0.0.0/0")}, 0},
		"shut, and a rule for the office":      {[]FirewallRule{shut("0.0.0.0/0"), let(office)}, 0},
		"a rule for the office only":           {[]FirewallRule{shut(wifi), let(office)}, 1},
	} {
		if open := opening(tt.rules, []string{wifi, cable}); len(open) != tt.open {
			t.Errorf("%s: %v", name, open)
		}
	}
}

// ufw puts a new rule behind the others: behind one that shuts the network it changes nothing.
func TestAllowPortDoesNotAddARuleBehindADeny(t *testing.T) {
	const denyWifi = "### tuple ### deny tcp 8080 0.0.0.0/0 any 192.0.2.0/24 in\n"
	const denyAll = "### tuple ### deny any any 0.0.0.0/0 any 0.0.0.0/0 in\n"
	rulesFile(t)
	prevLAN, prevRun := lanSubnets, runPrivilegedOutput
	t.Cleanup(func() { lanSubnets, runPrivilegedOutput = prevLAN, prevRun })
	for name, tt := range map[string]struct {
		rules   string
		allowed []string
	}{
		"nothing shuts it": {"", []string{"192.0.2.0/24", "198.51.100.0/24"}},
		"one is shut":      {denyWifi, []string{"198.51.100.0/24"}},
		"open before all":  {"### tuple ### allow tcp 8080 0.0.0.0/0 any 192.0.2.0/24 in\n" + denyAll, []string{"192.0.2.0/24"}},
		"all are shut":     {denyAll, nil},
	} {
		lanSubnets = func() []string { return []string{"192.0.2.0/24", "198.51.100.0/24"} }
		var added []string
		runPrivilegedOutput = func(args ...string) (string, error) {
			if args[0] == "cat" { // on Debian and Ubuntu only root may read them
				return tt.rules, nil
			}
			added = append(added, args[3])
			return "", nil
		}
		allowed, err := FirewallAllowPort("8080")
		if !slices.Equal(allowed, tt.allowed) || !slices.Equal(added, tt.allowed) {
			t.Errorf("%s: said %v, added %v", name, allowed, added)
		}
		if refused := err != nil && strings.Contains(err.Error(), "blocks port 8080. Delete that rule first"); refused != (tt.allowed == nil) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Another storage folder has a trash of its own; what is in the old one is not forgotten
// without a word.
func TestSetStorageFolderSaysWhatStaysInTheOldTrash(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir()) // the note of the chosen folders
	savedConfig(t)
	old := t.TempDir()
	if err := errors.Join(os.WriteFile(filepath.Join(old, "1.meta.json"), []byte("{}"), 0o600), config.Update(func(c *config.Config) { c.TrashDir = old })); err != nil {
		t.Fatal(err)
	}
	msg, err := (Settings{}).SetStorageFolder(t.Context(), t.TempDir())
	if err != nil || !strings.Contains(msg, "1 deleted file(s) remain in the previous trash") || !strings.Contains(msg, old) {
		t.Errorf("%q %v", msg, err)
	}
}
