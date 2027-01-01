package addons

import (
	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// tailscalePage is the window Tailscale.
func tailscalePage() dashboard.Page {
	return dashboard.Page{ID: "tailscale", Layout: dashygotui.LayoutRows, Row: tailscaleSubpage, Badge: tailscaleBadge, Panels: []dashboard.Panel{
		{Widget: tailscaleStatusSubwidget},
		{Title: "Tailscale Settings", Items: []dashboard.Addon{
			tailscalePowerSubopt,   // [1]
			tailscaleLoginSubmodal, // [2]
			tailscaleAuthkeySubopt, // [3]
			tailscaleNameSubopt,    // [4]
			tailscaleHTTPSSubopt,   // [5]
			tailscaleForgetSubopt,  // [6]
		}},
	}}
}

// tailscaleBadge is on the window and the panel what the row says.
func tailscaleBadge(c *dashboard.Ctx) string {
	return c.StatusBadge(c.State().Step(c.State().Snap.Setup.Remote))
}
