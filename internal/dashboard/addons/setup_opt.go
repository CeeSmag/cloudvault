package addons

import (
	"fmt"

	"cloudvault/internal/dashboard"
)

// [17] Set Up or Check: the window that leads through the steps. On a new computer
// CloudVault starts with it; later it shows whether all of it still works.
var setupOpt = dashboard.Option{
	Label: "Set Up or Check",
	Help:  "Leads you through everything that your cloud needs, and shows later whether all of it still works.",
	Badge: setupBadge,
	Opens: "setup",
}

// setupBadge is how many steps need nothing any more. Before the first look it claims nothing.
func setupBadge(c *dashboard.Ctx) string {
	if !c.Ready() {
		return ""
	}
	return setupSteps().Badge(c)
}

// setupNext is what there is to do once every step is done. It is short, so that the code
// for the phone has room on a screen of 24 lines.
func setupNext(s dashboard.State) (lines []string) {
	svc, outside := s.Snap.Service, s.Snap.Tailscale.Mesh
	browsers := s.Snap.Settings.Webapp && svc.Web != ""
	switch fw := svc.Firewall; {
	case !svc.OnNetwork:
		lines = append(lines, "Your cloud runs, for this PC only: 127.0.0.1:"+svc.Port)
	case len(svc.LAN) == 0:
		lines = append(lines, "Your cloud runs, and this computer is in no home network.",
			"On a rented server, set Who Can Connect to 127.0.0.1:"+svc.Port+": else everybody on the internet may find it.")
	case !browsers:
		lines = append(lines, "Your cloud runs, for VaultDrive only. To open it on a phone, see Browser Access in Settings.")
	default:
		lines = append(lines, "With a phone in your WiFi, open "+svc.LAN[0])
		if fw.Other != "" && fw.Ours() == "" {
			lines = append(lines, fmt.Sprintf("If it does not open, open port %s in the firewall %s.", svc.Port, fw.Other))
		}
	}
	switch {
	case browsers && outside.Connected && outside.ServeURL != "":
		lines = append(lines, "Away from home, with Tailscale on, open "+outside.ServeURL)
	case len(svc.LAN) == 0:
		lines = append(lines, "To open it on a phone, include Away From Home.")
	}
	return lines
}
