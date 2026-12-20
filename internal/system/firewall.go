package system

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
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
	// runPrivilegedOutput runs `sudo -n` and returns the output: the firewall
	// changes run inside the dashboard, after it cached sudo's credentials,
	// so sudo must never ask (a variable so tests never run ufw).
	runPrivilegedOutput = func(args ...string) (string, error) {
		var stderr bytes.Buffer
		cmd := exec.Command("sudo", append([]string{"-n"}, args...)...)
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		return string(out), sudoError(err, stderr.Bytes())
	}
)

type FirewallRule struct {
	Source  string
	Proto   string
	Comment string
}

func (r FirewallRule) Anywhere() bool {
	return r.Source == "0.0.0.0/0" || r.Source == "::/0"
}

type FirewallState struct {
	Installed bool
	Enabled   bool
	Allowed   []FirewallRule
	ReadErr   error
}

var ufwTuple = regexp.MustCompile(`^### tuple ### (allow|deny|reject|limit)\S* (\S+) (\S+) (\S+) (\S+) (\S+) in(?: comment=(\S+))?`)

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
	var st FirewallState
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
		st.Allowed = append(st.Allowed, rules...)
	}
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

func ParseUFWRules(path, port string) ([]FirewallRule, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var rules []FirewallRule
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		m := ufwTuple.FindStringSubmatch(strings.TrimSpace(sc.Text()))
		if m == nil || m[1] != "allow" {
			continue
		}
		proto, dport, src := m[2], m[3], m[6]
		if proto != "tcp" && proto != "any" || !PortListIncludes(dport, port) {
			continue
		}
		comment := ""
		if m[7] != "" {
			if b, err := hex.DecodeString(m[7]); err == nil {
				comment = string(b)
			}
		}
		rules = append(rules, FirewallRule{Source: src, Proto: proto, Comment: comment})
	}
	return rules, sc.Err()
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

var ufwNumberedLine = regexp.MustCompile(`^\[\s*(\d+)\]\s+(.+?)\s{2,}ALLOW(?: IN)?\s+(.+?)\s*(?:#.*)?$`)

func ParseUFWNumbered(out string) []UFWNumbered {
	var rules []UFWNumbered
	for _, line := range strings.Split(out, "\n") {
		m := ufwNumberedLine.FindStringSubmatch(strings.TrimRight(line, " "))
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		rules = append(rules, UFWNumbered{Num: n, To: strings.TrimSpace(m[2]), From: strings.TrimSpace(m[3]), Line: strings.TrimSpace(line)})
	}
	return rules
}

func ToForPort(to, port string) bool {
	spec := strings.TrimSpace(strings.TrimSuffix(to, "(v6)"))
	if f := strings.Fields(spec); len(f) > 0 {
		spec = f[len(f)-1]
	}
	ports, proto, hasProto := strings.Cut(spec, "/")
	if hasProto && proto != "tcp" {
		return false
	}
	return PortListIncludes(ports, port)
}

var ErrNoLAN = errors.New("no local network found on this PC (Wi-Fi or Ethernet)")

func validPortNumber(port string) bool {
	p, err := strconv.Atoi(port)
	return err == nil && p >= 1 && p <= 65535
}

func FirewallAllowPort(port string) ([]string, error) {
	if !validPortNumber(port) {
		return nil, fmt.Errorf("invalid port number %q", port)
	}
	subnets := LANSubnets()
	if len(subnets) == 0 {
		return nil, ErrNoLAN
	}
	for _, s := range subnets {
		if _, err := runPrivilegedOutput(UFWBinary, "allow", "from", s, "to", "any", "port", port, "proto", "tcp", "comment", FirewallRuleComment); err != nil {
			return nil, fmt.Errorf("ufw allow from %s failed: %w", s, err)
		}
	}
	invalidateFirewallCache()
	return subnets, nil
}

func FirewallBlockPort(port string) ([]string, error) {
	if !validPortNumber(port) {
		return nil, fmt.Errorf("invalid port number %q", port)
	}
	out, err := runPrivilegedOutput(UFWBinary, "status", "numbered")
	if err != nil {
		return nil, fmt.Errorf("ufw status failed: %w", err)
	}
	var match []UFWNumbered
	for _, r := range ParseUFWNumbered(out) {
		// Only remove rules tagged with CloudVault's comment so unrelated admin/range rules stay untouched.
		if ToForPort(r.To, port) && strings.Contains(r.Line, FirewallRuleComment) {
			match = append(match, r)
		}
	}
	sort.Slice(match, func(i, j int) bool { return match[i].Num > match[j].Num })
	var removed []string
	for _, r := range match {
		if _, err := runPrivilegedOutput(UFWBinary, "--force", "delete", strconv.Itoa(r.Num)); err != nil {
			invalidateFirewallCache()
			return removed, fmt.Errorf("ufw delete %d failed: %w", r.Num, err)
		}
		removed = append(removed, r.Line)
	}
	invalidateFirewallCache()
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
