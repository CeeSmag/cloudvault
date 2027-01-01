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
			{Title: "My Cloud", TinyTitle: "Cloud", Layout: dashygotui.LayoutRows, Session: installedModal(),
				Help: "How your cloud is doing: whether it runs, at which address you reach it, how much room is left, and what needs your attention.",
				Panels: []dashboard.Panel{
					{Widget: cloudWidget},
					{Widget: todoWidget},
					{Title: "Open, Restart, Stop", Number: 7, Items: []dashboard.Addon{
						dashboard.Hotkey{Key: "o", Hint: "Open", Item: openwebOpt},    // [7]
						dashboard.Hotkey{Key: "r", Hint: "Restart", Item: restartOpt}, // [8]
						dashboard.Hotkey{Key: "x", Hint: "Stop", Item: stopOpt},       // [9]
					}},
				}},
			setupPage(),
			{Title: "Monitor", Layout: dashygotui.LayoutGrid2x2,
				Help: "How hard this computer works: processor, memory, disk and network, now and in the last minutes. Nothing here has to be watched.",
				Panels: []dashboard.Panel{
					{Widget: systemWidget},
					{Widget: tailscaleWidget},
					{Widget: networkWidget},
					{Widget: diskioWidget},
				}},
			{Title: "Appearance", ShortTitle: "Look", Help: "How these pages look: colours, dark backgrounds, spacing and symbols. Nothing here changes your cloud or your files.", Panels: []dashboard.Panel{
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
