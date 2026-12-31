package system

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cloudvault/internal/config"
)

// firewalldFake has rules for now and for good, by zone. The home card wlan0 is in the
// zone home, and public is the default zone.
type firewalldFake struct {
	now, saved map[string][]string
	active     string
	ran        []string
	fails      string // the command with this in it does not work
}

func (f *firewalldFake) run(args ...string) (string, error) {
	command := strings.Join(args, " ")
	f.ran = append(f.ran, command)
	switch {
	case args[0] != "firewall-cmd" || f.fails != "" && strings.Contains(command, f.fails):
		return "", errors.New("not running")
	case args[1] == "--get-active-zones":
		return f.active, nil
	case args[1] == "--get-default-zone":
		return "public\n", nil
	}
	rules := f.now
	if args[1] == "--permanent" {
		rules, args = f.saved, args[1:]
	}
	zone := strings.TrimPrefix(args[1], "--zone=")
	if rule, ok := strings.CutPrefix(args[2], "--add-rich-rule="); ok && !slices.Contains(rules[zone], rule) {
		rules[zone] = append(rules[zone], rule)
	} else if rule, ok := strings.CutPrefix(args[2], "--remove-rich-rule="); ok {
		rules[zone] = slices.DeleteFunc(rules[zone], func(r string) bool { return r == rule })
	}
	return "success\n", nil
}

// withFirewalld is a computer at home, in 192.0.2.0/24, where firewalld is on.
func withFirewalld(t *testing.T) *firewalldFake {
	t.Helper()
	savedConfig(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := config.Update(func(c *config.Config) { c.ListenAddr = "0.0.0.0:8080" }); err != nil {
		t.Fatal(err)
	}
	prevOther, prevLAN, prevCard, prevUFW, prevRun, prevAllow, prevBlock := otherFirewall, lanSubnets, homeCard, UFWBinary, runPrivilegedOutput, firewallAllow, firewallBlock
	t.Cleanup(func() {
		otherFirewall, lanSubnets, homeCard, UFWBinary, runPrivilegedOutput, firewallAllow, firewallBlock = prevOther, prevLAN, prevCard, prevUFW, prevRun, prevAllow, prevBlock
		invalidateFirewallCache()
	})
	f := &firewalldFake{now: map[string][]string{}, saved: map[string][]string{}, active: "docker\n  interfaces: docker0\nhome\n  interfaces: eth9 wlan0\npublic (default)\n  sources: 203.0.113.0/24\n"}
	otherFirewall, UFWBinary = func() string { return "firewalld" }, "no-such-ufw"
	lanSubnets = func() []string { return []string{"192.0.2.0/24"} }
	homeCard = func(name string) bool { return name == "wlan0" }
	runPrivilegedOutput, firewallAllow, firewallBlock = f.run, FirewallAllowPort, FirewallBlockPort
	invalidateFirewallCache()
	return f
}

func TestFirewalldOpenAndClose(t *testing.T) {
	const own = `rule priority="-808" family="ipv4" source address="192.0.2.0/24" port port="8080" protocol="tcp" accept`
	const foreign = `rule family="ipv4" source address="198.51.100.7" port port="22" protocol="tcp" accept`
	f := withFirewalld(t)
	f.now["home"], f.saved["home"] = []string{foreign}, []string{foreign}
	step := func(fresh bool) Step {
		return networkStep(ServiceState{OnNetwork: true, Port: "8080", LAN: []string{"http://192.0.2.10:8080"}, Firewall: ReadFirewall("8080")}, fresh)
	}
	if got, later := step(true), step(false); got != (Step{StepTodo, "Not opened yet"}) || later != (Step{StepUnknown, "Not checked"}) {
		t.Fatalf("before: %+v, and on an old installation %+v", got, later)
	}
	for range 2 { // it can be done twice
		if msg, err := (Service{}).AllowPort(t.Context()); err != nil || !strings.Contains(msg, "open for your home network: port 8080, 192.0.2.0/24") {
			t.Fatalf("open: %q %v", msg, err)
		}
	}
	want := map[string][]string{"home": {foreign, own}}
	if !maps.EqualFunc(f.now, want, slices.Equal) || !maps.EqualFunc(f.saved, want, slices.Equal) {
		t.Fatalf("now %v\nfor good %v", f.now, f.saved)
	}
	if got := step(false); got != (Step{StepUnknown, "Opened, not checked"}) {
		t.Fatalf("it may still not be read, and is noted: %+v", got)
	}
	if st := ReadFirewall("9090"); len(st.Allowed) > 0 {
		t.Fatalf("another port was never opened: %+v", st)
	}

	// The card moves to another zone, and the computer to another network.
	f.active = "public\n  interfaces: wlan0\n"
	lanSubnets = func() []string { return []string{"198.51.100.0/24"} }
	invalidateFirewallCache()
	if got := step(false); got != (Step{StepWrong, "Other network"}) {
		t.Fatalf("a new router: %+v", got)
	}
	if _, err := (Service{}).AllowPort(t.Context()); err != nil || len(f.saved["public"]) != 1 {
		t.Fatalf("open there too: %v %v", err, f.saved)
	}
	if msg, err := (Service{}).BlockPort(t.Context()); err != nil || !strings.Contains(msg, "no longer opened by CloudVault. Your zone") {
		t.Fatalf("close: %q %v", msg, err)
	}
	for _, rules := range []map[string][]string{f.now, f.saved} {
		if !slices.Equal(rules["home"], []string{foreign}) || len(rules["public"]) > 0 {
			t.Fatalf("our own rules go, in both networks, and no other: %v", rules)
		}
	}
	if note := readOpened(); len(note) > 0 {
		t.Fatalf("still noted: %v", note)
	}
}

// What was not done is not noted; what may be half done is, so that Block can take it back.
func TestFirewalldThatDoesNotDoIt(t *testing.T) {
	f := withFirewalld(t)
	for fails, noted := range map[string]int{"--get-active-zones": 0, "firewall-cmd --zone=home --add": 0, "firewall-cmd --zone=home": 1} {
		f.fails = fails
		if msg, err := (Service{}).AllowPort(t.Context()); err == nil || !strings.Contains(err.Error(), "not running") || len(readOpened()) != noted {
			t.Errorf("%s fails: %q %v, noted %v", fails, msg, err, readOpened())
		}
		if noted == 0 && len(f.saved["home"]) > 0 {
			t.Errorf("%s fails: open for good, and nobody knows: %v", fails, f.saved)
		}
		f.fails = ""
		if _, err := (Service{}).BlockPort(t.Context()); err != nil || len(f.saved["home"]) > 0 || len(readOpened()) > 0 {
			t.Errorf("%s failed, and blocking leaves %v, noted %v: %v", fails, f.saved, readOpened(), err)
		}
	}
	// A card that is in no zone counts for the default zone; a damaged note for none.
	f.fails, f.active = "", "docker\n  interfaces: docker0\n"
	if err := os.WriteFile(openedPath(), []byte("null"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (Service{}).AllowPort(t.Context()); err != nil || len(f.now["public"]) != 1 {
		t.Fatalf("%v, rules %v", err, f.now)
	}
	f.fails = "--remove"
	if msg, err := (Service{}).BlockPort(t.Context()); err == nil || len(ReadFirewall("8080").Allowed) != 1 {
		t.Fatalf("not taken back, and it says %q; known %+v", msg, ReadFirewall("8080"))
	}
}

// ufw goes first where both are installed and it is on.
func TestUfwGoesBeforeFirewalld(t *testing.T) {
	for conf, want := range map[string]string{"ENABLED=yes\n": "no-such-ufw allow", "ENABLED=no\n": "firewall-cmd"} {
		f := withFirewalld(t)
		networkStepFor(t, "")
		otherFirewall = func() string { return "firewalld" }
		if err := os.WriteFile(UFWConfPath, []byte(conf), 0o600); err != nil {
			t.Fatal(err)
		}
		invalidateFirewallCache()
		prev := runPrivilegedOutput
		runPrivilegedOutput = func(args ...string) (string, error) {
			if args[0] == "cat" || args[0] == UFWBinary {
				f.ran = append(f.ran, strings.Join(args, " "))
				return "", nil
			}
			return prev(args...)
		}
		if _, err := FirewallAllowPort("8080"); err != nil || !slices.ContainsFunc(f.ran, func(c string) bool { return strings.HasPrefix(c, want) }) {
			t.Errorf("%s: %v, ran %s", strings.TrimSpace(conf), err, fmt.Sprint(f.ran))
		}
	}
}

// Without IPv6 ufw may have no file for its rules, and cat would fail for both.
func TestUfwWithoutAFileForIPv6(t *testing.T) {
	savedConfig(t)
	changes := ufwRules(t, "allow tcp 8080 0.0.0.0/0 any 192.0.2.0/24 in comment="+ownComment)
	prevPaths, prevLAN, there := UFWRulesPaths, lanSubnets, runPrivilegedOutput
	t.Cleanup(func() { UFWRulesPaths, lanSubnets = prevPaths, prevLAN })
	lanSubnets = func() []string { return []string{"192.0.2.0/24"} }
	missing := filepath.Join(t.TempDir(), "user6.rules")
	UFWRulesPaths = append(slices.Clone(prevPaths), missing)
	runPrivilegedOutput = func(args ...string) (string, error) {
		if slices.Contains(args, missing) {
			return "", errors.New("cat: " + missing + ": No such file or directory")
		}
		return there(args...)
	}
	if _, err := FirewallAllowPort("8080"); err != nil {
		t.Errorf("allow: %v", err)
	}
	if removed, err := FirewallBlockPort("8080", runQuiet); err != nil || len(removed) != 1 {
		t.Errorf("block: %v %v", removed, err)
	}
	*changes, UFWRulesPaths = nil, []string{missing} // and none at all: there are no rules
	if _, err := FirewallAllowPort("8080"); err != nil || len(*changes) != 1 {
		t.Errorf("no file at all: %v, changed %q", err, *changes)
	}
}

// On Debian and Ubuntu only root may read the rules of ufw. A new computer is not taken for
// open there, and what CloudVault has opened is known by its note.
func TestUfwWhoseRulesOnlyRootMayRead(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	networkStepFor(t, "") // ufw is on
	ufwRules(t)
	if err := os.Chmod(UFWRulesPaths[0], 0); err != nil {
		t.Fatal(err)
	}
	step := func(fresh bool) Step {
		invalidateFirewallCache()
		return networkStep(ServiceState{OnNetwork: true, Port: "8080", LAN: []string{"http://192.0.2.10:8080"}, Firewall: ReadFirewall("8080")}, fresh)
	}
	if got, later := step(true), step(false); got != (Step{StepTodo, "Not opened yet"}) || later != (Step{StepUnknown, "Not checked"}) {
		t.Fatalf("before: %+v, and on an old installation %+v", got, later)
	}
	if _, err := FirewallAllowPort("8080"); err != nil {
		t.Fatal(err)
	}
	if got, later := step(true), step(false); got != (Step{StepUnknown, "Opened, not checked"}) || later != got {
		t.Fatalf("opened: %+v, and later %+v", got, later)
	}
	if err := errors.Join(os.Chmod(UFWRulesPaths[0], 0o600)); err != nil { // what can be read goes before the note
		t.Fatal(err)
	}
	if got := step(false); got != (Step{StepWrong, "Firewall closed"}) {
		t.Fatalf("removed by hand: %+v", got)
	}
}

func TestAllowPortWithAFirewallThatIsNotOurs(t *testing.T) {
	f := withFirewalld(t)
	otherFirewall = func() string { return "nftables" }
	invalidateFirewallCache()
	if _, err := (Service{}).AllowPort(t.Context()); err == nil || !strings.Contains(err.Error(), "nftables is on, and CloudVault cannot change it") || len(f.ran) > 0 {
		t.Fatalf("%v, ran %q", err, f.ran)
	}
}

// The rules stay after Reset All Settings, and those of an earlier port after a change of it.
// Block and uninstall take back all of them.
func TestTheRulesAreNotForgotten(t *testing.T) {
	for name, change := range map[string]func(t *testing.T){
		"after a reset": func(t *testing.T) {
			if err := RemoveSettingsFiles(); err != nil {
				t.Fatal(err)
			}
			state := os.Getenv("XDG_STATE_HOME")
			savedConfig(t)
			t.Setenv("XDG_STATE_HOME", state)
		},
		"with another port": func(t *testing.T) {
			if err := config.Update(func(c *config.Config) { c.ListenAddr = "0.0.0.0:9090" }); err != nil {
				t.Fatal(err)
			}
		},
	} {
		for how, close := range map[string]func(*testing.T, *firewalldFake){
			"block": func(t *testing.T, _ *firewalldFake) {
				if _, err := (Service{}).BlockPort(t.Context()); err != nil {
					t.Error(err)
				}
			},
			"uninstall": func(t *testing.T, f *firewalldFake) {
				firewallInTerminal(commands(t), f)
				Uninstall(loadConfig(), "", nil, io.Discard)
			},
		} {
			t.Run(name+", "+how, func(t *testing.T) {
				f := withFirewalld(t)
				if _, err := (Service{}).AllowPort(t.Context()); err != nil || len(f.saved["home"]) != 1 {
					t.Fatalf("%v, rules %v", err, f.saved)
				}
				change(t)
				invalidateFirewallCache()
				if close(t, f); len(f.saved["home"]) > 0 || len(f.now["home"]) > 0 {
					t.Errorf("still open: %v", f.saved)
				}
			})
		}
	}
}

// A network at home is one over a real card, whatever its name.
func TestWhatIsAHomeNetwork(t *testing.T) {
	prev := sysClassNet
	t.Cleanup(func() { sysClassNet = prev })
	sysClassNet = t.TempDir()
	for _, path := range []string{"enp3s0/device", "wlan0/device", "br0/lower_enp3s0", "bond0/lower_enp3s0", "bond0.7/lower_bond0", "br-lan/lower_wlan0",
		"wg0", "tun0", "nordlynx", "podman0/lower_veth1", "veth1/lower_veth1.peer", "docker0", "virbr0/lower_vnet0", "vnet0"} {
		if err := os.MkdirAll(filepath.Join(sysClassNet, path), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, home := range map[string]bool{"enp3s0": true, "wlan0": true, "br0": true, "bond0": true, "bond0.7": true, "br-lan": true,
		"wg0": false, "tun0": false, "nordlynx": false, "podman0": false, "veth1": false, "docker0": false, "virbr0": false, "gone": false} {
		if got := isActivePhysicalInterface(net.Interface{Name: name, Flags: net.FlagUp}); got != home {
			t.Errorf("%s at home: %v", name, got)
		}
	}
}

// In a container of LXC the card at home is one end of a veth, and the other end is outside.
// On the computer that has the containers such a card is none, nor is the bridge over it.
func TestTheCardThatLeadsOutOfAContainer(t *testing.T) {
	prevNet, prevContainer := sysClassNet, containerPath
	t.Cleanup(func() { sysClassNet, containerPath = prevNet, prevContainer })
	sysClassNet, containerPath = t.TempDir(), filepath.Join(t.TempDir(), "container")
	for name, ends := range map[string][2]string{"eth0": {"2", "23"}, "wg0": {"3", "3"}, "docker0": {"4", "4"}, "veth1": {"6", "5"}} {
		if err := errors.Join(os.Mkdir(filepath.Join(sysClassNet, name), 0o755), os.WriteFile(filepath.Join(sysClassNet, name, "ifindex"), []byte(ends[0]+"\n"), 0o600),
			os.WriteFile(filepath.Join(sysClassNet, name, "iflink"), []byte(ends[1]+"\n"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(sysClassNet, "docker0", "lower_veth1"), 0o755); err != nil { // Docker within LXC
		t.Fatal(err)
	}
	at := func(name string) bool { return isActivePhysicalInterface(net.Interface{Name: name, Flags: net.FlagUp}) }
	if at("eth0") || at("wg0") || at("docker0") || at("veth1") {
		t.Error("outside of a container none of them leads home")
	}
	if err := os.WriteFile(containerPath, []byte("lxc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !at("eth0") || at("wg0") || at("docker0") || at("gone") {
		t.Errorf("in LXC: eth0 %v, wg0 %v, docker0 %v, gone %v", at("eth0"), at("wg0"), at("docker0"), at("gone"))
	}
}

// It was firewalld when the rule was noted, and now it is ufw: that one is changed.
func TestTheFirewallThatIsOnIsChanged(t *testing.T) {
	withFirewalld(t)
	if _, err := (Service{}).AllowPort(t.Context()); err != nil {
		t.Fatal(err)
	}
	note := os.Getenv("XDG_STATE_HOME")
	networkStepFor(t, "") // ufw is on
	changes := ufwRules(t)
	t.Setenv("XDG_STATE_HOME", note)
	for _, act := range []func(context.Context) (string, error){(Service{}).AllowPort, (Service{}).BlockPort} {
		if _, err := act(t.Context()); err != nil {
			t.Error(err)
		}
	}
	if len(*changes) != 2 || !strings.HasPrefix((*changes)[0], UFWBinary+" allow") || !strings.HasPrefix((*changes)[1], UFWBinary+" delete") {
		t.Errorf("changed: %q", *changes)
	}
}
