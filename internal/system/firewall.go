package system

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const FirewallRuleComment = "cloudvault"

var (
	UFWConfPath   = "/etc/ufw/ufw.conf"
	UFWRulesPaths = []string{"/etc/ufw/user.rules", "/etc/ufw/user6.rules"}
	UFWBinary     = "ufw"
	// otherFirewall names a firewall other than ufw that is on. Only root can
	// read what it lets in (a variable so tests never ask systemd).
	otherFirewall = func() string {
		names := []string{"firewalld", "nftables", "iptables"}
		out, _ := exec.Command("systemctl", append([]string{"is-active"}, names...)...).Output() // it fails when one is off
		if i := slices.Index(strings.Fields(string(out)), "active"); i >= 0 && i < len(names) {
			return names[i]
		}
		return ""
	}
	lanSubnets = LANSubnets
	homeCard   = func(name string) bool { // it leads to a home network
		card, err := net.InterfaceByName(name)
		return err == nil && isActivePhysicalInterface(*card) && len(appendLANIPv4Addrs(nil, *card)) > 0
	}
	// runPrivilegedOutput runs `sudo -n` and returns the output: the firewall
	// changes run inside the dashboard, after it cached sudo's credentials,
	// so sudo must never ask (a variable so tests never run ufw).
	runPrivilegedOutput = func(args ...string) (string, error) {
		var stderr bytes.Buffer
		cmd := detached(asRoot([]string{"-n"}, args))
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		return string(out), sudoError(err, stderr.Bytes())
	}
)

type FirewallRule struct {
	Source  string
	Proto   string
	Comment string
	Card    string // the network card it is for, "" for all
	Deny    bool
}

func (r FirewallRule) Anywhere() bool {
	return r.Source == "0.0.0.0/0" || r.Source == "::/0"
}

// Own reports whether CloudVault made the rule.
func (r FirewallRule) Own() bool { return strings.Contains(r.Comment, FirewallRuleComment) }

type FirewallState struct {
	Installed    bool // ufw
	Enabled      bool
	Allowed      []FirewallRule
	Noted        bool   // these are not read, but what CloudVault has noted
	OtherNetwork bool   // the rules are for networks this computer is not in now
	Other        string // another firewall that is on, such as "firewalld"
	ReadErr      error
}

// Blocked reports whether ufw is on and nothing opens the port.
func (st FirewallState) Blocked() bool {
	return st.Enabled && st.ReadErr == nil && len(st.Allowed) == 0
}

// Unknown reports whether only root can read what lets the port in or keeps it shut.
func (st FirewallState) Unknown() bool {
	return !st.Blocked() && (st.Other != "" || st.Noted || st.ReadErr != nil && len(st.Allowed) == 0)
}

// Ours is the firewall that CloudVault can change, "" when none is on or it is another one.
func (st FirewallState) Ours() string {
	switch {
	case st.Enabled:
		return "ufw"
	case st.Other == "firewalld":
		return st.Other
	}
	return ""
}

// Firewalld reports whether firewalld is the firewall to change, and not ufw.
func (st FirewallState) Firewalld() bool { return st.Ours() == "firewalld" }

// from is the network the rule is for.
func (r FirewallRule) from() (netip.Prefix, error) {
	if addr, err := netip.ParseAddr(r.Source); err == nil {
		return addr.Prefix(addr.BitLen())
	}
	return netip.ParsePrefix(r.Source)
}

// opening returns the rules that let somebody at home in: ufw goes by their order, so
// none that comes after those that shut out its networks, and none for a card that leads
// elsewhere.
func opening(rules []FirewallRule, subnets []string) (open []FirewallRule) {
	left := slices.Clone(subnets) // the networks that nothing has shut out so far
	for _, r := range rules {
		reaches := func(lan string) bool { return !otherNetwork([]FirewallRule{r}, []string{lan}) }
		switch src, _ := r.from(); { // what cannot be read shuts nothing
		case r.Card != "" && !homeCard(r.Card), len(subnets) > 0 && len(left) == 0:
		case r.Deny:
			left = slices.DeleteFunc(left, func(lan string) bool {
				home, _ := netip.ParsePrefix(lan)
				return src.Bits() <= home.Bits() && src.Contains(home.Addr())
			})
		case slices.ContainsFunc(left, reaches) || !slices.ContainsFunc(subnets, reaches):
			open = append(open, r)
		}
	}
	return open
}

// otherNetwork reports whether no rule is for one of subnets.
func otherNetwork(rules []FirewallRule, subnets []string) bool {
	for _, r := range rules {
		src, err := r.from()
		for _, s := range subnets {
			if lan, lerr := netip.ParsePrefix(s); err != nil || lerr != nil || lan.Overlaps(src) {
				return false
			}
		}
	}
	return len(rules) > 0 && len(subnets) > 0
}

var ufwTuple = regexp.MustCompile(`^### tuple ### (allow|deny|reject|limit)\S* (\S+) (\S+) (\S+) (\S+) (\S+) in(?:_(\S+))?(?: comment=(\S+))?$`)

// firewallCacheTTL is how long a look at the firewall counts: the dashboard asks each second.
const firewallCacheTTL = 5 * time.Second

var firewallCache struct {
	sync.Mutex
	port  string
	at    time.Time
	state FirewallState
}

func invalidateFirewallCache() {
	firewallCache.Lock()
	defer firewallCache.Unlock()
	firewallCache.at = time.Time{}
}

// ReadFirewall reports what is known of port without asking for any rights.
func ReadFirewall(port string) FirewallState {
	firewallCache.Lock()
	defer firewallCache.Unlock()
	if firewallCache.port != port || time.Since(firewallCache.at) >= firewallCacheTTL {
		firewallCache.port, firewallCache.at, firewallCache.state = port, time.Now(), readFirewall(port)
	}
	return firewallCache.state
}

var ufwEnabled = regexp.MustCompile(`(?mi)^\s*ENABLED=["']?yes\b`)

func readFirewall(port string) FirewallState {
	st := FirewallState{Other: otherFirewall()}
	conf, err := os.ReadFile(UFWConfPath)
	if _, missing := exec.LookPath(UFWBinary); missing == nil || !errors.Is(err, os.ErrNotExist) {
		st.Installed, st.Enabled, st.ReadErr = true, ufwEnabled.Match(conf), err
	}
	for _, p := range UFWRulesPaths {
		data, err := os.ReadFile(p)
		if st.Enabled && err != nil && !errors.Is(err, os.ErrNotExist) { // those of one that is off keep nobody out
			st.ReadErr = err
		}
		st.Allowed = append(st.Allowed, opening(parseUFWRules(string(data), port), lanSubnets())...)
	}
	if st.Firewalld() || st.Enabled && st.ReadErr != nil && len(st.Allowed) == 0 {
		st.Allowed = notedRules(port)
		st.Noted = len(st.Allowed) > 0
	}
	st.OtherNetwork = st.Ours() != "" && otherNetwork(st.Allowed, lanSubnets())
	return st
}

// parseUFWRules reads the rules for the TCP port, those that shut it as well, in the
// order in which ufw goes by them.
func parseUFWRules(data, port string) (rules []FirewallRule) {
	for line := range strings.Lines(data) {
		m := ufwTuple.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		proto, dport, src := m[2], m[3], m[6]
		if proto != "tcp" && proto != "any" || !PortListIncludes(dport, port) {
			continue
		}
		comment := ""
		if m[8] != "" {
			if b, err := hex.DecodeString(m[8]); err == nil {
				comment = string(b)
			}
		}
		rules = append(rules, FirewallRule{Source: src, Proto: proto, Comment: comment, Card: m[7], Deny: m[1] == "deny" || m[1] == "reject"})
	}
	return rules
}

func PortListIncludes(spec, port string) bool {
	if spec == "any" {
		return true
	}
	p, err := strconv.Atoi(port)
	if err != nil {
		return false
	}
	for _, part := range strings.Split(spec, ",") {
		if lo, hi, ok := strings.Cut(part, ":"); ok {
			a, e1 := strconv.Atoi(lo)
			b, e2 := strconv.Atoi(hi)
			if e1 == nil && e2 == nil && p >= a && p <= b {
				return true
			}
		} else if n, err := strconv.Atoi(part); err == nil && n == p {
			return true
		}
	}
	return false
}

func LANSubnets() []string {
	seen := map[string]bool{}
	var out []string
	for _, ipNet := range LANInterfaceAddrs() {
		n := &net.IPNet{IP: ipNet.IP.Mask(ipNet.Mask), Mask: ipNet.Mask}
		if s := n.String(); !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func ListenPort(listenAddr string) string {
	if _, port, err := net.SplitHostPort(strings.TrimSpace(listenAddr)); err == nil {
		return port
	}
	return ""
}

func ListensOnNetwork(listenAddr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(listenAddr))
	if err != nil {
		return false
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && !ip.IsLoopback() || ip == nil && host != "localhost"
}

var ErrNoLAN = errors.New("no LAN interface found (Wi-Fi or Ethernet)")

func validPortNumber(port string) bool {
	p, err := strconv.Atoi(port)
	return err == nil && p >= 1 && p <= 65535
}

// firewallRules reads what the firewall says of port: ufw as root, as often nobody else
// may, and of firewalld what is noted.
func firewallRules(port string) ([]FirewallRule, error) {
	if ReadFirewall(port).Firewalld() {
		return notedRules(port), nil
	}
	paths := slices.DeleteFunc(slices.Clone(UFWRulesPaths), func(p string) bool { // cat fails for one that is missing
		_, err := os.Stat(p)
		return errors.Is(err, os.ErrNotExist)
	})
	data, err := runPrivilegedOutput(append([]string{"cat"}, paths...)...)
	if err != nil {
		return nil, fmt.Errorf("reading the ufw rules: %w", err)
	}
	return parseUFWRules(data, port), nil
}

// FirewallAllowPort opens the port for the networks at home, but for one that a rule before
// it shuts out: ufw puts a new rule last, where it would change nothing.
func FirewallAllowPort(port string) (allowed []string, err error) {
	if !validPortNumber(port) {
		return nil, fmt.Errorf("invalid port number %q", port)
	}
	subnets := lanSubnets()
	if len(subnets) == 0 {
		return nil, ErrNoLAN
	}
	if fw := ReadFirewall(port); fw.Ours() == "" && fw.Other != "" {
		return nil, fmt.Errorf("%s is active, and CloudVault does not support it: if LAN clients cannot connect, allow port %s there", fw.Other, port)
	}
	defer invalidateFirewallCache()
	rules, err := firewallRules(port)
	if err != nil {
		return nil, err
	}
	for _, s := range subnets {
		opens := func(r FirewallRule) bool { return r.Source == s }
		if !slices.ContainsFunc(opening(append(rules, FirewallRule{Source: s}), subnets), opens) {
			continue
		}
		if err := changeFirewall(port, s, true, runQuiet); err != nil {
			return nil, err
		}
		allowed = append(allowed, s)
	}
	if len(allowed) == 0 {
		return nil, fmt.Errorf("a firewall rule that was not created by CloudVault blocks port %s. Delete that rule first with sudo ufw", port)
	}
	return allowed, nil
}

// FirewallBlockPort takes back CloudVault's own rules for the port, and all that are noted,
// also of a port from before, with run. It fails when a rule that somebody else made still
// opens it, and names that.
func FirewallBlockPort(port string, run func(...string) error) (removed []string, err error) {
	if !validPortNumber(port) {
		return nil, fmt.Errorf("invalid port number %q", port)
	}
	defer invalidateFirewallCache()
	for key := range readOpened() {
		noted, subnet, _ := strings.Cut(key, " ")
		if err := changeFirewall(noted, subnet, false, run); err != nil {
			return removed, err
		}
		removed = append(removed, subnet)
	}
	rules, err := firewallRules(port)
	for _, r := range rules {
		if r.Own() && !r.Deny {
			if err := changeFirewall(port, r.Source, false, run); err != nil {
				return removed, err
			}
			removed = append(removed, r.Source)
		}
	}
	if err == nil {
		rules, err = firewallRules(port) // what is there now
	}
	var left []string
	for _, r := range rules {
		if !r.Deny {
			left = append(left, strings.TrimSpace(r.Source+" "+r.Card+" "+r.Comment))
		}
	}
	if err == nil && len(left) > 0 {
		err = fmt.Errorf("port %s is still allowed for %s: these rules were not created by CloudVault and are kept. Delete them with sudo ufw", port, strings.Join(left, "; "))
	}
	return removed, err
}
