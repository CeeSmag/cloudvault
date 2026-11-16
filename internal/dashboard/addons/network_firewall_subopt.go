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
		case !fw.Installed:
			return th.Muted.Render("[no ufw]")
		case !fw.Enabled:
			return th.Amber.Render("[ufw off - add rule]")
		case len(fw.Allowed) == 0:
			return th.Red.Render("[BLOCKED - allow it]")
		}
		return th.Green.Render("[ALLOWED - block it]")
	},
	Run: func(c *dashboard.Ctx) tea.Cmd {
		s := c.State()
		fw, port := s.Snap.Service.Firewall, s.Snap.Service.Port
		if !fw.Installed {
			c.Flash(fmt.Sprintf("No ufw firewall on this PC: port %s is not blocked.", port))
			return nil
		}
		if !fw.Enabled || len(fw.Allowed) == 0 {
			return s.Privileged(c, "firewall", "Allowing port "+port+" from your home network...", s.Service.AllowPort)
		}
		lines := []string{
			fmt.Sprintf("Other devices at home can reach CloudVault on port %s. Blocking it removes these firewall rules:", port),
			"",
		}
		for _, r := range fw.Allowed {
			src := r.Source
			if r.Anywhere() {
				src = "anywhere"
			}
			line := fmt.Sprintf("- allow %s/%s from %s", port, r.Proto, src)
			if r.Comment != "" {
				line += "  # " + r.Comment
			}
			lines = append(lines, line)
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
