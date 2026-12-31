package system

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"cloudvault/internal/config"
)

// firewalldRule lets one network reach a port. Its priority puts it before the rules of a
// zone that shut somebody out.
const firewalldRule = `rule priority="-808" family="ipv4" source address="%s" port port="%s" protocol="tcp" accept`

// On many systems only root may read the rules of a firewall, so CloudVault notes what it
// has opened, by port and network: "8080 192.0.2.0/24", with the zones of firewalld.
func openedPath() string { return filepath.Join(config.StateDir(), "firewall-opened.json") }

func readOpened() map[string][]string {
	data, _ := os.ReadFile(openedPath()) // there is none as long as nothing was opened
	var opened map[string][]string
	if json.Unmarshal(data, &opened) != nil || opened == nil {
		return map[string][]string{}
	}
	return opened
}

// notedRules are the rules for port that CloudVault has noted.
func notedRules(port string) (rules []FirewallRule) {
	for key := range readOpened() {
		if noted, subnet, _ := strings.Cut(key, " "); noted == port {
			rules = append(rules, FirewallRule{Source: subnet, Proto: "tcp", Comment: FirewallRuleComment})
		}
	}
	return rules
}

func writeOpened(opened map[string][]string) error {
	data, _ := json.Marshal(opened) // only strings: it cannot fail
	if err := config.WriteFileAtomic(openedPath(), data, 0o600); err != nil {
		return fmt.Errorf("could not note what is opened in the firewall: %w", err)
	}
	return nil
}

// changeFirewall lets subnet reach port, or no longer, in the firewall that is on now. The rule
// is noted before it is made and until it is gone, so that half a change is known.
func changeFirewall(port, subnet string, open bool, run func(...string) error) error {
	opened, key, firewalld := readOpened(), port+" "+subnet, ReadFirewall(port).Firewalld()
	if open {
		var home []string
		if firewalld {
			var err error
			if home, err = homeZones(); err != nil {
				return fmt.Errorf("firewalld does not say which zone is that of your home network: %w", err)
			}
		}
		opened[key] = slices.Compact(slices.Sorted(slices.Values(append(home, opened[key]...))))
		if err := writeOpened(opened); err != nil {
			return err
		}
	}
	change := changeUfw
	if firewalld {
		change = func(port, subnet string, open bool, run func(...string) error) error {
			return changeFirewalld(opened[key], port, subnet, open, run)
		}
	}
	err := change(port, subnet, open, run)
	switch {
	case open && err == nil:
		return nil
	case !open && err != nil, open && change(port, subnet, false, run) != nil:
		return err // half of it may be there
	}
	delete(opened, key)
	return errors.Join(err, writeOpened(opened))
}

// runQuiet is runPrivilegedOutput for a command whose output nobody needs.
func runQuiet(args ...string) error {
	_, err := runPrivilegedOutput(args...)
	return err
}

func changeUfw(port, subnet string, open bool, run func(...string) error) error {
	args := []string{UFWBinary, "allow", "from", subnet, "to", "any", "port", port, "proto", "tcp", "comment", FirewallRuleComment}
	if !open {
		args = slices.Insert(args, 1, "delete")
	}
	if err := run(args...); err != nil {
		return fmt.Errorf("the firewall did not %s for %s: %w", map[bool]string{true: "open", false: "close"}[open], subnet, err)
	}
	return nil
}

// changeFirewalld changes the rule in zones, at once and for good. It never reloads
// firewalld, which would drop what others have opened for now.
func changeFirewalld(zones []string, port, subnet string, open bool, run func(...string) error) error {
	verb := map[bool]string{true: "--add-rich-rule=", false: "--remove-rich-rule="}[open]
	for _, zone := range zones {
		for _, when := range [][]string{{"firewall-cmd", "--permanent"}, {"firewall-cmd"}} {
			if err := run(append(when, "--zone="+zone, verb+fmt.Sprintf(firewalldRule, subnet, port))...); err != nil {
				return fmt.Errorf("firewalld refused it: %w", err)
			}
		}
	}
	return nil
}

// homeZones are the zones of the cards that lead to a home network. A card that is in none
// counts for the default zone.
func homeZones() (zones []string, err error) {
	active, err := runPrivilegedOutput("firewall-cmd", "--get-active-zones")
	if err != nil {
		return nil, err
	}
	zone := ""
	for line := range strings.Lines(active) {
		switch f := strings.Fields(line); {
		case len(f) == 0:
		case line[0] != ' ':
			zone = f[0]
		case f[0] == "interfaces:" && slices.ContainsFunc(f[1:], homeCard):
			zones = append(zones, zone)
		}
	}
	if len(zones) == 0 {
		zone, err = runPrivilegedOutput("firewall-cmd", "--get-default-zone")
		zones = strings.Fields(zone)
	}
	return zones, err
}
