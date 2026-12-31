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
	"sort"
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
		cmd := detached(exec.Command("sudo", append([]string{"-n"}, args...)...))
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
	return !st.Blocked() && (st.Other != "" || st.ReadErr != nil && len(st.Allowed) == 0)
}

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

type firewallFileSig struct {
	exists bool
	size   int64
	mtime  int64
}

func statFirewallFile(path string) firewallFileSig {
	fi, err := os.Stat(path)
	if err != nil {
		return firewallFileSig{}
	}
	return firewallFileSig{exists: true, size: fi.Size(), mtime: fi.ModTime().UnixNano()}
}

var firewallCache struct {
	mu      sync.Mutex
	key     string
	confSig firewallFileSig
	ruleSig []firewallFileSig
	state   FirewallState
	at      time.Time
}

const firewallCacheTTL = 5 * time.Second

func invalidateFirewallCache() {
	firewallCache.mu.Lock()
	firewallCache.at = time.Time{}
	firewallCache.mu.Unlock()
}

func lookupCachedFirewall(cacheKey string, confSig firewallFileSig, ruleSigs []firewallFileSig) (FirewallState, bool) {
	firewallCache.mu.Lock()
	defer firewallCache.mu.Unlock()
	if firewallCache.at.IsZero() || time.Since(firewallCache.at) >= firewallCacheTTL {
		return FirewallState{}, false
	}
	if firewallCache.key != cacheKey || firewallCache.confSig != confSig || len(firewallCache.ruleSig) != len(ruleSigs) {
		return FirewallState{}, false
	}
	for i := range ruleSigs {
		if firewallCache.ruleSig[i] != ruleSigs[i] {
			return FirewallState{}, false
		}
	}
	st := firewallCache.state
	if len(st.Allowed) > 0 {
		st.Allowed = append([]FirewallRule(nil), st.Allowed...)
	}
	return st, true
}

func ReadFirewall(port string) FirewallState {
	cacheKey := port + "\x00" + UFWBinary + "\x00" + UFWConfPath + "\x00" + strings.Join(UFWRulesPaths, "\x00")
	confSig := statFirewallFile(UFWConfPath)
	ruleSigs := make([]firewallFileSig, len(UFWRulesPaths))
	for i, p := range UFWRulesPaths {
		ruleSigs[i] = statFirewallFile(p)
	}
	if st, ok := lookupCachedFirewall(cacheKey, confSig, ruleSigs); ok {
		return st
	}

	st := readFirewallFromDisk(port, confSig.exists)
	firewallCache.mu.Lock()
	firewallCache.key = cacheKey
	firewallCache.confSig = confSig
	firewallCache.ruleSig = ruleSigs
	firewallCache.state = st
	if len(st.Allowed) > 0 {
		firewallCache.state.Allowed = append([]FirewallRule(nil), st.Allowed...)
	}
	firewallCache.at = time.Now()
	firewallCache.mu.Unlock()
	return st
}

func readFirewallFromDisk(port string, confExists bool) FirewallState {
	st := FirewallState{Other: otherFirewall()}
	if _, err := exec.LookPath(UFWBinary); err != nil && !confExists {
		return st
	}
	st.Installed = true
	if data, err := os.ReadFile(UFWConfPath); err == nil {
		st.Enabled = parseUFWEnabled(string(data))
	} else {
		st.ReadErr = err
	}
	for _, p := range UFWRulesPaths {
		rules, err := ParseUFWRules(p, port)
		if err != nil {
			if !os.IsNotExist(err) {
				st.ReadErr = err
			}
			continue
		}
		st.Allowed = append(st.Allowed, opening(rules, lanSubnets())...)
	}
	st.OtherNetwork = st.Enabled && otherNetwork(st.Allowed, lanSubnets())
	return st
}

func parseUFWEnabled(conf string) bool {
	enabled := false
	for _, line := range strings.Split(conf, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "ENABLED="); ok {
			enabled = strings.EqualFold(strings.Trim(v, `"'`), "yes")
		}
	}
	return enabled
}

// ParseUFWRules reads the rules for the TCP port, those that shut it as well, in the
// order in which ufw goes by them.
func ParseUFWRules(path, port string) ([]FirewallRule, error) {
	data, err := os.ReadFile(path)
	return parseUFWRules(string(data), port), err
}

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

type UFWNumbered struct {
	Num  int
	To   string
	From string
	Line string
}

var ufwNumberedLine = regexp.MustCompile(`^\[\s*(\d+)\]\s+(.+?)\s{2,}(?:ALLOW|LIMIT)(?: IN)?\s+(.+?)\s*(?:#.*)?$`)

func ParseUFWNumbered(out string) []UFWNumbered {
	var rules []UFWNumbered
	for _, line := range strings.Split(out, "\n") {
		m := ufwNumberedLine.FindStringSubmatch(strings.TrimRight(line, " "))
		if m == nil || strings.HasPrefix(m[3], "OUT ") || strings.HasPrefix(m[3], "FWD ") {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		rules = append(rules, UFWNumbered{Num: n, To: strings.TrimSpace(m[2]), From: strings.TrimSpace(m[3]), Line: strings.TrimSpace(line)})
	}
	return rules
}

// ToForPort reports whether the "To" column of a ufw rule includes the TCP port:
// "8080/tcp", "8000:9000/tcp on eth0", or "Anywhere", which is every port.
func ToForPort(to, port string) bool {
	spec, _, _ := strings.Cut(to, " on ")
	spec = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(spec), "(v6)"))
	if f := strings.Fields(spec); len(f) > 0 {
		spec = f[len(f)-1]
	}
	ports, proto, hasProto := strings.Cut(spec, "/")
	if hasProto && proto != "tcp" {
		return false
	}
	return ports == "Anywhere" || PortListIncludes(ports, port)
}

var ErrNoLAN = errors.New("this computer is in no home network (WiFi or cable)")

func validPortNumber(port string) bool {
	p, err := strconv.Atoi(port)
	return err == nil && p >= 1 && p <= 65535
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
	data, _ := runPrivilegedOutput("cat", UFWRulesPaths[0]) // on many systems only root may read it
	rules := parseUFWRules(data, port)
	for _, s := range subnets {
		opens := func(r FirewallRule) bool { return r.Source == s }
		if !slices.ContainsFunc(opening(append(rules, FirewallRule{Source: s}), subnets), opens) {
			continue
		}
		if _, err := runPrivilegedOutput(UFWBinary, "allow", "from", s, "to", "any", "port", port, "proto", "tcp", "comment", FirewallRuleComment); err != nil {
			return nil, fmt.Errorf("the firewall did not open for %s: %w", s, err)
		}
		allowed = append(allowed, s)
	}
	invalidateFirewallCache()
	if len(allowed) == 0 {
		return nil, fmt.Errorf("a rule that CloudVault did not make shuts port %s. Remove that first with sudo ufw", port)
	}
	return allowed, nil
}

// FirewallBlockPort removes CloudVault's own rules for the port. It fails when a rule
// that somebody else made still opens it, and names that.
func FirewallBlockPort(port string) ([]string, error) {
	if !validPortNumber(port) {
		return nil, fmt.Errorf("invalid port number %q", port)
	}
	out, err := runPrivilegedOutput(UFWBinary, "status", "numbered")
	if err != nil {
		return nil, fmt.Errorf("the firewall did not say what is open: %w", err)
	}
	var match []UFWNumbered
	var others []string
	for _, r := range ParseUFWNumbered(out) {
		// Only remove rules tagged with CloudVault's comment so unrelated admin/range rules stay untouched.
		switch {
		case !ToForPort(r.To, port):
		case strings.Contains(r.Line, FirewallRuleComment):
			match = append(match, r)
		default:
			_, rule, _ := strings.Cut(r.Line, "]") // the numbers change with every removal
			others = append(others, strings.Join(strings.Fields(rule), " "))
		}
	}
	sort.Slice(match, func(i, j int) bool { return match[i].Num > match[j].Num })
	var removed []string
	for _, r := range match {
		if _, err := runPrivilegedOutput(UFWBinary, "--force", "delete", strconv.Itoa(r.Num)); err != nil {
			invalidateFirewallCache()
			return removed, fmt.Errorf("the firewall did not close: %w", err)
		}
		removed = append(removed, r.Line)
	}
	invalidateFirewallCache()
	if len(others) > 0 {
		return removed, fmt.Errorf("port %s is still open: CloudVault did not make this rule and leaves it: %s. Remove it yourself with sudo ufw", port, strings.Join(others, "; "))
	}
	return removed, nil
}

func FirewallSummary(st FirewallState, port string) string {
	switch {
	case !st.Installed:
		return fmt.Sprintf("no ufw firewall on this PC: port %s is not blocked", port)
	case !st.Enabled:
		return fmt.Sprintf("ufw is installed but turned off: port %s is not blocked", port)
	case len(st.Allowed) == 0:
		return fmt.Sprintf("port %s BLOCKED: other devices cannot connect", port)
	}
	var from []string
	anywhere := false
	for _, r := range st.Allowed {
		if r.Anywhere() {
			anywhere = true
		}
		src := r.Source
		if r.Anywhere() {
			src = "anywhere"
		}
		found := false
		for _, f := range from {
			if f == src {
				found = true
				break
			}
		}
		if !found {
			from = append(from, src)
		}
	}
	s := fmt.Sprintf("port %s ALLOWED from %s", port, strings.Join(from, ", "))
	if anywhere {
		s += "\n                   ⚠ \"anywhere\" includes any network this PC joins (e.g. public Wi-Fi)"
	}
	return s
}
