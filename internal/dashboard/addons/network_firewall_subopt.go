package addons

import (
	"context"
	"fmt"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// Firewall: open the port to the home network, or close it. The choice is a value, so what
// was chosen is what is done, also when it is tried again, whatever the firewall says by then.
var networkFirewallSubopt = stdaddons.Pick[dashboard.State]{
	ID: "network.firewall", Label: "Firewall",
	Help: "The guard of this computer. Open lets phones and computers in your home network reach your cloud; closed keeps them out.",
	Items: []modal.Item{
		{Label: "Open for your home", Value: "allow", Detail: "Phones and computers at home can connect"},
		{Label: "Closed", Value: "block", Detail: "CloudVault removes the rules that it made"},
	},
	Status: func(s dashboard.State) dashygotui.Status {
		switch fw := s.Snap.Service.Firewall; {
		case fw.OtherNetwork:
			return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: "Open for another network"}
		case fw.Noted:
			return dashygotui.Status{Text: "Opened, not checked"}
		case fw.Unknown():
			return dashygotui.Status{Text: "Not checked"}
		case !fw.Installed:
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "None found"}
		case !fw.Enabled:
			return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: "Switched off"}
		case fw.Blocked():
			return dashygotui.Status{Tone: dashygotui.ToneDanger, Text: "Closed"}
		}
		return dashygotui.Status{Tone: dashygotui.ToneGood, Text: "Open for your home"}
	},
	Get: func(s dashboard.State) string {
		switch fw := s.Snap.Service.Firewall; {
		case fw.Blocked():
			return "block"
		case fw.Ours() != "" && len(fw.Allowed) > 0 && !fw.OtherNetwork:
			return "allow"
		}
		return "" // neither, or not known
	},
	Ask: func(c *dashboard.Ctx, choice string) dashboard.Modal {
		if choice != "block" || !networkFirewallOurs(c.State()) {
			return nil
		}
		return &modal.Confirm[dashboard.State]{Title: "Close Port " + c.State().Snap.Service.Port + "?", Lines: networkFirewallRules(c.State()), Accept: "Close it"}
	},
	Save: func(ctx context.Context, s dashboard.State, choice string) (string, error) {
		switch fw, port, ours := s.Snap.Service.Firewall, s.Snap.Service.Port, networkFirewallOurs(s); {
		case port == "":
			return "Nobody has looked at the firewall yet. Try again in a moment.", nil
		case !ours && fw.Other != "":
			return fmt.Sprintf("%s is on, and CloudVault cannot change it: if a phone at home cannot connect, open port %s there.", fw.Other, port), nil
		case !ours:
			return "No firewall found that CloudVault can open or close.", nil
		case choice == "block":
			return s.Privileged("firewall", s.Service.BlockPort)(ctx)
		}
		return s.Privileged("firewall", s.Service.AllowPort)(ctx)
	},
}

// networkFirewallOurs reports whether CloudVault can change the firewall: ufw, also while it
// is off, or firewalld.
func networkFirewallOurs(s dashboard.State) bool {
	return s.Snap.Service.Firewall.Installed || s.Snap.Service.Firewall.Firewalld()
}

// networkFirewallRules says which rules go when the port is blocked, and which stay.
func networkFirewallRules(s dashboard.State) []string {
	port := s.Snap.Service.Port
	lines := []string{
		"This keeps phones and computers at home out of your cloud. CloudVault removes the rules that it made:",
		"",
	}
	if s.Snap.Service.Firewall.Unknown() {
		lines[0] = fmt.Sprintf("This removes the firewall rules that CloudVault made for port %s. Whether others open it is not known. CloudVault knows of its own:", port)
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
	return append(lines, "", "On this computer your cloud works as before.")
}
