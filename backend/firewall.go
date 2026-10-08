package main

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

// The ufw firewall decides whether other devices may reach CloudVault's
// port. Its state is read from ufw's rule files (world-readable, no sudo);
// changing it runs `sudo ufw`. Rules CloudVault adds allow the port from the
// home network only and carry the comment "cloudvault".

const firewallRuleComment = "cloudvault"

// Paths are variables so tests can use files in their temp home.
var (
	ufwConfPath   = "/etc/ufw/ufw.conf"
	ufwRulesPaths = []string{"/etc/ufw/user.rules", "/etc/ufw/user6.rules"}
	ufwBinary     = "ufw"
)

// runPrivilegedOutput runs `sudo <args>` and returns its standard output
// (sudo's password prompt still goes to the terminal); a variable for tests.
var runPrivilegedOutput = func(args ...string) (string, error) {
	cmd := exec.Command("sudo", args...)
	cmd.Stdin, cmd.Stderr = os.Stdin, os.Stderr
	out, err := cmd.Output()
	return string(out), err
}

// fwRule is one ufw rule that allows traffic to the port.
type fwRule struct {
	Source  string // "0.0.0.0/0", "::/0" or a network such as 192.168.1.0/24
	Proto   string // tcp, udp or any
	Comment string
}

func (r fwRule) anywhere() bool { return r.Source == "0.0.0.0/0" || r.Source == "::/0" }

// fwState is what the firewall does with the port.
type fwState struct {
	Installed bool
	Enabled   bool
	Allowed   []fwRule // ALLOW rules covering the port (TCP)
	ReadErr   error
}

func (s fwState) portOpen() bool { return !s.Installed || !s.Enabled || len(s.Allowed) > 0 }

// ### tuple ### allow tcp 8080 0.0.0.0/0 any 192.168.1.0/24 in comment=636c6f75647661756c74
var ufwTuple = regexp.MustCompile(`^### tuple ### (allow|deny|reject|limit)\S* (\S+) (\S+) (\S+) (\S+) (\S+) in(?: comment=(\S+))?`)

// readFirewall reports ufw's handling of port (TCP).
func readFirewall(port string) fwState {
	var st fwState
	if _, err := exec.LookPath(ufwBinary); err != nil {
		if _, cerr := os.Stat(ufwConfPath); cerr != nil {
			return st // no ufw on this system
		}
	}
	st.Installed = true
	if data, err := os.ReadFile(ufwConfPath); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "ENABLED="); ok {
				st.Enabled = strings.EqualFold(strings.Trim(v, `"'`), "yes")
			}
		}
	} else {
		st.ReadErr = err
	}
	for _, p := range ufwRulesPaths {
		rules, err := parseUFWRules(p, port)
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

func parseUFWRules(path, port string) ([]fwRule, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var rules []fwRule
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		m := ufwTuple.FindStringSubmatch(strings.TrimSpace(sc.Text()))
		if m == nil || m[1] != "allow" {
			continue
		}
		proto, dport, src := m[2], m[3], m[6]
		if proto != "tcp" && proto != "any" || !portListIncludes(dport, port) {
			continue
		}
		comment := ""
		if m[7] != "" {
			if b, err := hex.DecodeString(m[7]); err == nil {
				comment = string(b)
			}
		}
		rules = append(rules, fwRule{Source: src, Proto: proto, Comment: comment})
	}
	return rules, sc.Err()
}

// portListIncludes matches ufw port specs: "any", "8080", "80,443", "8000:8100".
func portListIncludes(spec, port string) bool {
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

// homeSubnets is lanSubnets (a variable so tests can fix the networks).
var homeSubnets = lanSubnets

// lanSubnets are the IPv4 networks of this PC's real network interfaces
// (Wi-Fi, Ethernet), e.g. 192.168.1.0/24.
func lanSubnets() []string {
	seen := map[string]bool{}
	var out []string
	for _, ipNet := range lanInterfaceAddrs() {
		n := &net.IPNet{IP: ipNet.IP.Mask(ipNet.Mask), Mask: ipNet.Mask}
		if s := n.String(); !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// listenPort is the port part of a listen address ("0.0.0.0:8080" -> "8080").
func listenPort(listenAddr string) string {
	if _, port, err := net.SplitHostPort(strings.TrimSpace(listenAddr)); err == nil {
		return port
	}
	return ""
}

// listensOnNetwork reports whether other devices could connect at all
// (the address is not loopback-only).
func listensOnNetwork(listenAddr string) bool {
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

// ufwNumbered is one line of `ufw status numbered`.
type ufwNumbered struct {
	Num  int
	To   string // "8080/tcp", "8080/tcp (v6)", "8080"
	From string
	Line string
}

var ufwNumberedLine = regexp.MustCompile(`^\[\s*(\d+)\]\s+(.+?)\s{2,}ALLOW(?: IN)?\s+(.+?)\s*(?:#.*)?$`)

// parseUFWNumbered extracts the ALLOW rules from `ufw status numbered`.
func parseUFWNumbered(out string) []ufwNumbered {
	var rules []ufwNumbered
	for _, line := range strings.Split(out, "\n") {
		m := ufwNumberedLine.FindStringSubmatch(strings.TrimRight(line, " "))
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		rules = append(rules, ufwNumbered{Num: n, To: strings.TrimSpace(m[2]), From: strings.TrimSpace(m[3]), Line: strings.TrimSpace(line)})
	}
	return rules
}

// toForPort reports whether a numbered rule's "To" opens port over TCP.
func toForPort(to, port string) bool {
	spec := strings.TrimSpace(strings.TrimSuffix(to, "(v6)"))
	if f := strings.Fields(spec); len(f) > 0 {
		spec = f[len(f)-1] // "192.168.1.10 8080/tcp" -> "8080/tcp"
	}
	ports, proto, hasProto := strings.Cut(spec, "/")
	if hasProto && proto != "tcp" {
		return false
	}
	return portListIncludes(ports, port)
}

var errNoLAN = errors.New("no local network found on this PC (Wi-Fi or Ethernet)")

// firewallAllowPort allows TCP port from each home network, tagged "cloudvault".
func firewallAllowPort(port string) ([]string, error) {
	subnets := homeSubnets()
	if len(subnets) == 0 {
		return nil, errNoLAN
	}
	for _, s := range subnets {
		if _, err := runPrivilegedOutput(ufwBinary, "allow", "from", s, "to", "any", "port", port, "proto", "tcp", "comment", firewallRuleComment); err != nil {
			return nil, fmt.Errorf("ufw allow from %s failed: %w", s, err)
		}
	}
	return subnets, nil
}

// firewallBlockPort deletes every ALLOW rule for TCP port (CloudVault's and
// any others), highest number first so the numbers stay valid.
func firewallBlockPort(port string) ([]string, error) {
	out, err := runPrivilegedOutput(ufwBinary, "status", "numbered")
	if err != nil {
		return nil, fmt.Errorf("ufw status failed: %w", err)
	}
	var match []ufwNumbered
	for _, r := range parseUFWNumbered(out) {
		if toForPort(r.To, port) {
			match = append(match, r)
		}
	}
	sort.Slice(match, func(i, j int) bool { return match[i].Num > match[j].Num })
	var removed []string
	for _, r := range match {
		if _, err := runPrivilegedOutput(ufwBinary, "--force", "delete", strconv.Itoa(r.Num)); err != nil {
			return removed, fmt.Errorf("ufw delete %d failed: %w", r.Num, err)
		}
		removed = append(removed, r.Line)
	}
	return removed, nil
}

// firewallSummary is the one-line state shown in the Port Configuration menu.
func firewallSummary(st fwState, port string) string {
	switch {
	case !st.Installed:
		return fmt.Sprintf("%sno ufw firewall on this PC: port %s is not blocked%s", colMuted, port, ansiReset)
	case !st.Enabled:
		return fmt.Sprintf("%sufw is installed but turned off: port %s is not blocked%s", colYellow, port, ansiReset)
	case len(st.Allowed) == 0:
		return fmt.Sprintf("%sport %s BLOCKED: other devices cannot connect%s", colRed, port, ansiReset)
	}
	var from []string
	anywhere := false
	for _, r := range st.Allowed {
		if r.anywhere() {
			anywhere = true
		}
		src := r.Source
		if r.anywhere() {
			src = "anywhere"
		}
		if !contains(from, src) {
			from = append(from, src)
		}
	}
	s := fmt.Sprintf("%sport %s ALLOWED from %s%s", colNeonGreen, port, strings.Join(from, ", "), ansiReset)
	if anywhere {
		s += fmt.Sprintf("\n                   %s⚠ \"anywhere\" includes any network this PC joins (e.g. public Wi-Fi)%s", colYellow, ansiReset)
	}
	return s
}
