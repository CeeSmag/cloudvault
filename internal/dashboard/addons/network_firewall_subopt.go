package addons

import (
	"context"
	"fmt"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// Firewall: allow the port from the LAN, or block it. The choice is a value, so what
// was chosen is what is done, also when it is tried again, whatever the firewall says by then.
var networkFirewallSubopt = stdaddons.Pick[dashboard.State]{
	ID: "network.firewall", Label: "Firewall",
	Help: "Firewall rule (ufw or firewalld) that allows the HTTP port from your LAN subnet.",
	Items: []modal.Item{
		{Label: "Allow LAN", Value: "allow", Detail: "Adds an allow rule for the LAN subnet"},
		{Label: "Block", Value: "block", Detail: "Removes the rules created by CloudVault"},
	},
	Status: func(s dashboard.State) dashygotui.Status {
		switch fw := s.Snap.Service.Firewall; {
		case fw.OtherNetwork:
			return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: "Rule for other subnet"}
		case fw.Noted:
			return dashygotui.Status{Text: "Rule not verified"}
		case fw.Unknown():
			return dashygotui.Status{Text: "Not checked"}
		case !fw.Installed:
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "None found"}
		case !fw.Enabled:
			return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: "Disabled"}
		case fw.Blocked():
			return dashygotui.Status{Tone: dashygotui.ToneDanger, Text: "Port blocked"}
		}
		return dashygotui.Status{Tone: dashygotui.ToneGood, Text: "Open (LAN)"}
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
		return &modal.Confirm[dashboard.State]{Title: "Block Port " + c.State().Snap.Service.Port + "?", Lines: networkFirewallRules(c.State()), Accept: "Block port"}
	},
	Save: func(ctx context.Context, s dashboard.State, choice string) (string, error) {
		switch fw, port, ours := s.Snap.Service.Firewall, s.Snap.Service.Port, networkFirewallOurs(s); {
		case port == "":
			return "The firewall state is not loaded yet. Retry in a moment.", nil
		case !ours && fw.Other != "":
			return fmt.Sprintf("%s is active, and CloudVault does not support it: if LAN clients cannot connect, allow port %s there.", fw.Other, port), nil
		case !ours:
			return "No supported firewall found (ufw, firewalld).", nil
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
		"LAN clients can no longer connect. Removes the rules created by CloudVault:",
		"",
	}
	if s.Snap.Service.Firewall.Unknown() {
		lines[0] = fmt.Sprintf("Removes the firewall rules created by CloudVault for port %s. Whether other rules allow this port is unknown. Rules of CloudVault:", port)
	}
	others := []string{"", "These rules were not created by CloudVault. They stay, and the port stays open:"}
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
	return append(lines, "", "Localhost access is not affected.")
}
