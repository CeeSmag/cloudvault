package addons

import (
	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// networkPage is the window LAN Access.
func networkPage() dashboard.Page {
	return dashboard.Page{Layout: dashygotui.LayoutRows, Row: networkSubpage, Badge: networkBadge, Panels: []dashboard.Panel{
		{Widget: networkStatusSubwidget},
		{Title: "Network Settings", Items: []dashboard.Addon{
			networkListenSubopt,   // [1]
			networkFirewallSubopt, // [2]
		}},
	}}
}

// networkBadge is on the window what its row says.
func networkBadge(c *dashboard.Ctx) string {
	return c.StatusBadge(c.State().Step(c.State().Snap.Setup.Network))
}
