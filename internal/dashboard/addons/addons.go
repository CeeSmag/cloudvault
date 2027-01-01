// Package addons holds CloudVault's dashboard features, one per file, and
// this map, which places them: the tabs, the panels on each, the rows in each
// panel, the windows the rows open, and the keys that work everywhere.
package addons

import (
	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// Map is the dashboard's contents.
func Map() dashboard.Map {
	return dashboard.Map{
		Shortcuts: []dashboard.Shortcut{journalShortcut, quitShortcut},
		Pages: []dashboard.Page{
			{Title: "Overview", TinyTitle: "Status", Layout: dashygotui.LayoutRows, Session: installedModal(),
				Help: "Service status, server URLs, disk usage and open issues.",
				Panels: []dashboard.Panel{
					{Widget: cloudWidget},
					{Widget: todoWidget},
					{Title: "Service Control", Number: 7, Items: []dashboard.Addon{
						dashboard.Hotkey{Key: "o", Hint: "Open", Item: openwebOpt},    // [7]
						dashboard.Hotkey{Key: "r", Hint: "Restart", Item: restartOpt}, // [8]
						dashboard.Hotkey{Key: "x", Hint: "Stop", Item: stopOpt},       // [9]
					}},
				}},
			setupPage(),
			{Title: "Monitor", Layout: dashygotui.LayoutGrid2x2,
				Help: "Live CPU, RAM, disk I/O and network usage of this host.",
				Panels: []dashboard.Panel{
					{Widget: systemWidget},
					{Widget: tailscaleWidget},
					{Widget: networkWidget},
					{Widget: diskioWidget},
				}},
			{Title: "Appearance", ShortTitle: "Display", Help: "Theme, spacing, refresh rate and glyphs of this dashboard. Does not affect the server.", Panels: []dashboard.Panel{
				{Title: "Appearance", Number: 19, Items: []dashboard.Addon{
					stdaddons.SpacingMenu[dashboard.State]{},        // [19]
					stdaddons.ThemePicker[dashboard.State]{},        // [20]
					stdaddons.RefreshRatePicker[dashboard.State]{},  // [21]
					stdaddons.DisplayPicker[dashboard.State]{},      // [22]
					stdaddons.BackgroundPicker[dashboard.State]{},   // [23]
					stdaddons.TransparencyToggle[dashboard.State]{}, // [24]
				}},
			}},
		},
	}
}
