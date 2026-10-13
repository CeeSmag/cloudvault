package system

import (
	"bufio"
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
)

const FirewallRuleComment = "cloudvault"

var (
	UFWConfPath         = "/etc/ufw/ufw.conf"
	UFWRulesPaths       = []string{"/etc/ufw/user.rules", "/etc/ufw/user6.rules"}
	UFWBinary           = "ufw"
	RunPrivilegedOutput = func(args ...string) (string, error) {
		cmd := exec.Command("sudo", args...)
		cmd.Stdin, cmd.Stderr = os.Stdin, os.Stderr
		out, err := cmd.Output()
		return string(out), err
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

func ReadFirewall(port string) FirewallState {
	var st FirewallState
	if _, err := exec.LookPath(UFWBinary); err != nil {
		if _, cerr := os.Stat(UFWConfPath); cerr != nil {
			return st
		}
	}
	st.Installed = true
	if data, err := os.ReadFile(UFWConfPath); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "ENABLED="); ok {
				st.Enabled = strings.EqualFold(strings.Trim(v, `"'`), "yes")
			}
		}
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

func LANInterfaceAddrs() []*net.IPNet {
	_, cgnat, _ := net.ParseCIDR("100.64.0.0/10")
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []*net.IPNet
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := ifc.Name
		if strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "veth") ||
			strings.HasPrefix(name, "virbr") || strings.HasPrefix(name, "tailscale") || strings.HasPrefix(name, "lxc") {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP.To4() == nil || ipNet.IP.IsLinkLocalUnicast() || cgnat.Contains(ipNet.IP) {
				continue
			}
			out = append(out, ipNet)
		}
	}
	return out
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

func FirewallAllowPort(port string) ([]string, error) {
	subnets := LANSubnets()
	if len(subnets) == 0 {
		return nil, ErrNoLAN
	}
	for _, s := range subnets {
		if _, err := RunPrivilegedOutput(UFWBinary, "allow", "from", s, "to", "any", "port", port, "proto", "tcp", "comment", FirewallRuleComment); err != nil {
			return nil, fmt.Errorf("ufw allow from %s failed: %w", s, err)
		}
	}
	return subnets, nil
}

func FirewallBlockPort(port string) ([]string, error) {
	out, err := RunPrivilegedOutput(UFWBinary, "status", "numbered")
	if err != nil {
		return nil, fmt.Errorf("ufw status failed: %w", err)
	}
	var match []UFWNumbered
	for _, r := range ParseUFWNumbered(out) {
		if ToForPort(r.To, port) {
			match = append(match, r)
		}
	}
	sort.Slice(match, func(i, j int) bool { return match[i].Num > match[j].Num })
	var removed []string
	for _, r := range match {
		if _, err := RunPrivilegedOutput(UFWBinary, "--force", "delete", strconv.Itoa(r.Num)); err != nil {
			return removed, fmt.Errorf("ufw delete %d failed: %w", r.Num, err)
		}
		removed = append(removed, r.Line)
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
