package addons

import (
	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// networkPage is the Local Network Access window.
func networkPage() dashboard.Page {
	return dashboard.Page{Layout: dashygotui.LayoutRows, Row: networkSubpage, Badge: networkBadge, Panels: []dashboard.Panel{
		{Widget: networkStatusSubwidget},
		{Title: "Local Network Access Options", Items: []dashboard.Addon{
			networkListenSubopt,   // [1]
			networkFirewallSubopt, // [2]
		}},
	}}
}
