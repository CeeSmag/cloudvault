package addons

import (
	"fmt"

	"cloudvault/internal/dashboard"
)

// [17] Setup Wizard: the window that leads through the steps. On a new computer
// CloudVault starts with it; later it shows whether all of it still works.
var setupOpt = dashboard.Option{
	Label: "Setup Wizard",
	Help:  "Runs all setup steps in order, and verifies them on later runs.",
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

// setupNext is what there is to do once every step is done. It is short, so that the QR code
// has room on a screen of 24 lines.
func setupNext(s dashboard.State) (lines []string) {
	svc, outside := s.Snap.Service, s.Snap.Tailscale.Mesh
	browsers := s.Snap.Settings.Webapp && svc.Web != ""
	switch fw := svc.Firewall; {
	case !svc.OnNetwork:
		lines = append(lines, "The service is running, localhost only: 127.0.0.1:"+svc.Port)
	case len(svc.LAN) == 0:
		lines = append(lines, "The service is running. No private LAN address found.",
			"On a public server (VPS), set Listen Address to 127.0.0.1:"+svc.Port+": otherwise the HTTP port is exposed to the internet.")
	case !browsers:
		lines = append(lines, "The service is running, API only (VaultDrive). To use a browser, enable Web App in Settings.")
	default:
		lines = append(lines, "From a device in your LAN, open "+svc.LAN[0])
		if fw.Other != "" && fw.Ours() == "" {
			lines = append(lines, fmt.Sprintf("If it does not respond, allow port %s in the firewall %s.", svc.Port, fw.Other))
		}
	}
	switch {
	case browsers && outside.Connected && outside.ServeURL != "":
		lines = append(lines, "From a device in your tailnet, open "+outside.ServeURL)
	case len(svc.LAN) == 0:
		lines = append(lines, "For access from other devices, include the step Tailscale.")
	}
	return lines
}
