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
		Hooks:     []dashboard.Hook{journalHook, quitHook, resetHook},
		Pages: []dashboard.Page{
			{Title: "Monitor", Layout: dashygotui.LayoutGrid2x2,
				Fallback: monitorFallback, FallbackBelow: dashygotui.Size{Cols: 60, Rows: 16},
				Panels: []dashboard.Panel{
					{Widget: systemWidget},
					{Widget: tailscaleWidget},
					{Widget: networkWidget},
					{Widget: diskioWidget},
				}},
			setupPage(),
			{Title: "Theme", Panels: []dashboard.Panel{
				{Title: "Theme", Number: 19, Items: []dashboard.Addon{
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
