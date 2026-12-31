package addons

import (
	"context"
	"fmt"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// Firewall: open the port to the home network, or block it. The choice is a value, so what
// was chosen is what is done, also when it is tried again, whatever the firewall says by then.
var networkFirewallSubopt = stdaddons.Pick[dashboard.State]{
	ID: "network.firewall", Label: "Firewall: Allow / Block the Port",
	Items: []modal.Item{
		{Label: "Allow the port", Value: "allow", Detail: "Phones and computers in your home network can connect"},
		{Label: "Block the port", Value: "block", Detail: "Removes the rules that CloudVault made"},
	},
	Status: func(s dashboard.State) dashygotui.Status {
		switch fw := s.Snap.Service.Firewall; {
		case fw.Unknown():
			return dashygotui.Status{Text: "not checked"}
		case !fw.Installed:
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "no ufw"}
		case !fw.Enabled:
			return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: "ufw off - add rule"}
		case fw.Blocked():
			return dashygotui.Status{Tone: dashygotui.ToneDanger, Text: "BLOCKED - allow it"}
		case fw.OtherNetwork:
			return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: "allow this network"}
		}
		return dashygotui.Status{Tone: dashygotui.ToneGood, Text: "ALLOWED - block it"}
	},
	Get: func(s dashboard.State) string {
		switch fw := s.Snap.Service.Firewall; {
		case fw.Blocked():
			return "block"
		case fw.Enabled && len(fw.Allowed) > 0 && !fw.OtherNetwork:
			return "allow"
		}
		return "" // neither, or not known
	},
	Ask: func(c *dashboard.Ctx, choice string) dashboard.Modal {
		if choice != "block" || !c.State().Snap.Service.Firewall.Installed {
			return nil
		}
		return &modal.Confirm[dashboard.State]{Title: "Block port " + c.State().Snap.Service.Port + "?", Lines: networkFirewallRules(c.State()), Accept: "Block it"}
	},
	Save: func(ctx context.Context, s dashboard.State, choice string) (string, error) {
		switch fw, port := s.Snap.Service.Firewall, s.Snap.Service.Port; {
		case port == "":
			return "Nobody has looked at the firewall yet. Try again in a moment.", nil
		case !fw.Installed && fw.Other != "":
			return fmt.Sprintf("%s is on, and CloudVault cannot change it: if a phone at home cannot connect, allow port %s there.", fw.Other, port), nil
		case !fw.Installed:
			return fmt.Sprintf("No ufw firewall on this PC: port %s is not blocked.", port), nil
		case choice == "block":
			return s.Privileged("firewall", s.Service.BlockPort)(ctx)
		}
		return s.Privileged("firewall", s.Service.AllowPort)(ctx)
	},
}

// networkFirewallRules says which rules go when the port is blocked, and which stay.
func networkFirewallRules(s dashboard.State) []string {
	port := s.Snap.Service.Port
	lines := []string{
		fmt.Sprintf("Other devices at home can reach CloudVault on port %s. Blocking it removes the firewall rules that CloudVault made:", port),
		"",
	}
	others := []string{"", "These rules stay, and so the port stays open: somebody else made them."}
	for _, r := range s.Snap.Service.Firewall.Allowed {
		src := r.Source
		if r.Anywhere() {
			src = "anywhere"
		}
		line := fmt.Sprintf("- allow %s/%s from %s", port, r.Proto, src)
		if r.Comment != "" {
			line += "  # " + r.Comment
		}
		if r.Own() {
			lines = append(lines, line)
		} else {
			others = append(others, line)
		}
	}
	if len(others) > 2 {
		lines = append(lines, others...)
	}
	return append(lines, "", "The web app keeps working on this computer.")
}
