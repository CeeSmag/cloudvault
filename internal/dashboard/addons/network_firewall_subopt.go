package addons

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// Firewall: allow the port from the home network, or block it again (asking
// first, and listing the rules that go).
var networkFirewallSubopt = dashboard.Option{
	Label: "Firewall: Allow / Block the Port",
	Badge: func(c *dashboard.Ctx) string {
		th, fw := c.Theme(), c.State().Snap.Service.Firewall
		switch {
		case fw.Unknown():
			return th.Muted.Render("[not checked]")
		case !fw.Installed:
			return th.Muted.Render("[no ufw]")
		case !fw.Enabled:
			return th.Amber.Render("[ufw off - add rule]")
		case fw.Blocked():
			return th.Red.Render("[BLOCKED - allow it]")
		case fw.OtherNetwork:
			return th.Amber.Render("[allow this network]")
		}
		return th.Green.Render("[ALLOWED - block it]")
	},
	Run: func(c *dashboard.Ctx) tea.Cmd {
		s := c.State()
		fw, port := s.Snap.Service.Firewall, s.Snap.Service.Port
		if !fw.Installed {
			msg := fmt.Sprintf("No ufw firewall on this PC: port %s is not blocked.", port)
			if fw.Other != "" {
				msg = fmt.Sprintf("%s is on, and CloudVault cannot change it: if a phone at home cannot connect, allow port %s there.", fw.Other, port)
			}
			c.Flash(msg)
			return nil
		}
		if !fw.Enabled || len(fw.Allowed) == 0 || fw.OtherNetwork {
			return s.Privileged(c, "firewall", "Allowing port "+port+" from your home network...", s.Service.AllowPort)
		}
		lines := []string{
			fmt.Sprintf("Other devices at home can reach CloudVault on port %s. Blocking it removes the firewall rules that CloudVault made:", port),
			"",
		}
		others := []string{"", "These rules stay, and so the port stays open: somebody else made them."}
		for _, r := range fw.Allowed {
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
		lines = append(lines, "", "The web app keeps working on this computer.")
		c.OpenModal(&modal.Confirm[dashboard.State]{
			Title:  fmt.Sprintf("Block port %s?", port),
			Lines:  lines,
			Accept: "Block it",
			OnAccept: func(c *dashboard.Ctx) tea.Cmd {
				s := c.State()
				return s.Privileged(c, "firewall", "Blocking port "+port+"...", s.Service.BlockPort)
			},
		})
		return nil
	},
}
