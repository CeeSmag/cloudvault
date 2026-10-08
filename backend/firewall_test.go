package main

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeUFW writes ufw.conf and user.rules into the test home.
func writeUFW(t *testing.T, enabled bool, tuples ...string) {
	t.Helper()
	_ = os.MkdirAll(filepath.Dir(ufwConfPath), 0755)
	conf := "ENABLED=no\n"
	if enabled {
		conf = "ENABLED=yes\n"
	}
	if err := os.WriteFile(ufwConfPath, []byte(conf), 0644); err != nil {
		t.Fatal(err)
	}
	rules := "*filter\n:ufw-user-input - [0:0]\n### RULES ###\n\n"
	for _, tp := range tuples {
		rules += "### tuple ### " + tp + "\n-A ufw-user-input -p tcp -j ACCEPT\n\n"
	}
	rules += "### END RULES ###\nCOMMIT\n"
	if err := os.WriteFile(ufwRulesPaths[0], []byte(rules), 0644); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(ufwRulesPaths[1])
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(ufwConfPath)) })
}

func hexComment(s string) string { return "comment=" + hex.EncodeToString([]byte(s)) }

func TestReadFirewall(t *testing.T) {
	writeUFW(t, true,
		"allow tcp 53317 0.0.0.0/0 any 0.0.0.0/0 in",
		"allow tcp 8000 0.0.0.0/0 any 0.0.0.0/0 in "+hexComment("Receipt Saver"),
		"allow tcp 8080 0.0.0.0/0 any 0.0.0.0/0 in",
		"allow tcp 8080 0.0.0.0/0 any 192.168.1.0/24 in "+hexComment("cloudvault"),
		"deny tcp 8080 0.0.0.0/0 any 203.0.113.0/24 in",
		"allow udp 8080 0.0.0.0/0 any 0.0.0.0/0 in",
		"allow tcp 8000:8100 0.0.0.0/0 any 10.0.0.0/8 in",
	)
	st := readFirewall("8080")
	if !st.Installed || !st.Enabled || st.ReadErr != nil {
		t.Fatalf("state: %+v", st)
	}
	if len(st.Allowed) != 3 {
		t.Fatalf("expected 3 TCP allow rules for 8080 (anywhere, home network, range), got %+v", st.Allowed)
	}
	if st.Allowed[1].Source != "192.168.1.0/24" || st.Allowed[1].Comment != "cloudvault" {
		t.Fatalf("rule 2: %+v", st.Allowed[1])
	}
	sum := stripANSI(firewallSummary(st, "8080"))
	if !strings.Contains(sum, "ALLOWED from anywhere, 192.168.1.0/24, 10.0.0.0/8") || !strings.Contains(sum, "public Wi-Fi") {
		t.Fatalf("summary: %q", sum)
	}

	writeUFW(t, true, "allow tcp 22 0.0.0.0/0 any 0.0.0.0/0 in")
	if st := readFirewall("8080"); len(st.Allowed) != 0 || !strings.Contains(stripANSI(firewallSummary(st, "8080")), "BLOCKED") {
		t.Fatalf("blocked port: %+v", st)
	}
	writeUFW(t, false)
	if st := readFirewall("8080"); st.Enabled || !st.portOpen() || !strings.Contains(stripANSI(firewallSummary(st, "8080")), "turned off") {
		t.Fatalf("ufw off: %+v", st)
	}
}

func TestPortListIncludes(t *testing.T) {
	cases := map[string]bool{"8080": true, "80,8080,443": true, "8000:8100": true, "any": true, "80": false, "9000:9100": false, "x": false}
	for spec, want := range cases {
		if got := portListIncludes(spec, "8080"); got != want {
			t.Errorf("%q: %v", spec, got)
		}
	}
}

const sampleNumbered = `Status: active

     To                         Action      From
     --                         ------      ----
[ 1] 53317/tcp                  ALLOW IN    Anywhere
[ 2] 8000/tcp                   ALLOW IN    Anywhere                   # Receipt Saver
[ 3] 8080/tcp                   ALLOW IN    Anywhere
[ 4] 8080/tcp                   ALLOW IN    192.168.1.0/24             # cloudvault
[ 5] 8080/udp                   ALLOW IN    Anywhere
[ 6] 8080/tcp                   DENY IN     203.0.113.0/24
[ 7] 53317/tcp (v6)             ALLOW IN    Anywhere (v6)
[ 8] 8080/tcp (v6)              ALLOW IN    Anywhere (v6)
`

func TestParseUFWNumbered(t *testing.T) {
	rules := parseUFWNumbered(sampleNumbered)
	var forPort []int
	for _, r := range rules {
		if toForPort(r.To, "8080") {
			forPort = append(forPort, r.Num)
		}
	}
	if fmt.Sprint(forPort) != "[3 4 8]" {
		t.Fatalf("rules for 8080/tcp = %v, want [3 4 8] (not udp, not deny, not other ports)", forPort)
	}
}

// fakeUFW records sudo ufw commands and answers `status numbered`.
func fakeUFW(t *testing.T, status string) *[]string {
	t.Helper()
	var cmds []string
	orig := runPrivilegedOutput
	runPrivilegedOutput = func(args ...string) (string, error) {
		cmds = append(cmds, strings.Join(args, " "))
		if len(args) >= 2 && args[1] == "status" {
			return status, nil
		}
		return "", nil
	}
	origNets := homeSubnets
	homeSubnets = func() []string { return []string{"192.168.1.0/24"} }
	t.Cleanup(func() { runPrivilegedOutput, homeSubnets = orig, origNets })
	return &cmds
}

func TestFirewallToggle(t *testing.T) {
	cfg := defaultConfig()
	quiet := func(f func()) {
		devnull, _ := os.Open(os.DevNull)
		old := os.Stdout
		os.Stdout = devnull
		defer func() { os.Stdout = old; devnull.Close() }()
		f()
	}

	// Blocked -> allow from the home network only, tagged.
	cmds := fakeUFW(t, "")
	quiet(func() {
		actionToggleFirewallPort(cfg, bufio.NewReader(strings.NewReader("\n")), fwState{Installed: true, Enabled: true}, "8080")
	})
	if len(*cmds) != 1 || (*cmds)[0] != "ufw allow from 192.168.1.0/24 to any port 8080 proto tcp comment cloudvault" {
		t.Fatalf("allow: %v", *cmds)
	}

	allowed := fwState{Installed: true, Enabled: true, Allowed: []fwRule{{Source: "0.0.0.0/0", Proto: "tcp"}}}
	// Allowed -> block, cancelled: nothing runs.
	cmds = fakeUFW(t, sampleNumbered)
	quiet(func() { actionToggleFirewallPort(cfg, bufio.NewReader(strings.NewReader("n\n\n")), allowed, "8080") })
	if len(*cmds) != 0 {
		t.Fatalf("cancelled block ran: %v", *cmds)
	}
	// Allowed -> block, confirmed: delete 8080/tcp allow rules, highest first.
	quiet(func() { actionToggleFirewallPort(cfg, bufio.NewReader(strings.NewReader("y\n\n")), allowed, "8080") })
	want := []string{"ufw status numbered", "ufw --force delete 8", "ufw --force delete 4", "ufw --force delete 3"}
	if strings.Join(*cmds, "|") != strings.Join(want, "|") {
		t.Fatalf("block: %v, want %v", *cmds, want)
	}
}

func TestListensOnNetwork(t *testing.T) {
	cases := map[string]bool{"0.0.0.0:8080": true, ":8080": true, "[::]:8080": true, "192.0.2.10:8080": true,
		"127.0.0.1:8080": false, "localhost:8080": false, "[::1]:8080": false, "garbage": false}
	for addr, want := range cases {
		if got := listensOnNetwork(addr); got != want {
			t.Errorf("%q: %v", addr, got)
		}
	}
	if listenPort("0.0.0.0:8080") != "8080" || listenPort("bad") != "" {
		t.Fatal("listenPort")
	}
}
