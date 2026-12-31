package addons

import (
	"cloudvault/internal/dashboard"
)

// setupPage is the First-Time Setup tab: the setup steps, the quick
// actions, the settings and the uninstaller.
func setupPage() dashboard.Page {
	return dashboard.Page{Title: "First-Time Setup", ShortTitle: "Setup", Badge: setupBadge, Panels: []dashboard.Panel{
		{Title: "First-Time Setup", Subtitle: "steps in order", Badge: setupBadge, Items: []dashboard.Addon{
			passwordOpt,      // [1]
			storagefolderOpt, // [2]
			dashboard.Hotkey{Key: "s", Hint: "Start", Item: startserverOpt}, // [3]
			bootOpt,       // [4]
			networkPage(), // [5]
			dashboard.Hotkey{Key: "t", Hint: "Tailscale", Item: tailscalePage()}, // [6]
		}},
		{Title: "Quick Actions", Number: 7, Items: []dashboard.Addon{
			dashboard.Hotkey{Key: "o", Hint: "Open", Item: openwebOpt},    // [7]
			dashboard.Hotkey{Key: "r", Hint: "Restart", Item: restartOpt}, // [8]
			dashboard.Hotkey{Key: "x", Hint: "Stop", Item: stopOpt},       // [9]
		}},
		{Title: "Settings", Number: 10, Items: []dashboard.Addon{
			storagelimitsOpt, // [10]
			trashdaysOpt,     // [11]
			trashOpt,         // [12]
			transcodeOpt,     // [13]
			junkOpt,          // [14]
			webappOpt,        // [15]
			dashboard.Hotkey{Key: "d", Hint: "Diagnostics", Item: diagnosticsPage()}, // [16]
		}},
		{Title: "Speed", Number: 18, Items: []dashboard.Addon{
			workersOpt, // [18]
		}},
		{Title: "Danger Zone", Number: 97, Items: []dashboard.Addon{
			stopexitOpt,  // [97]
			resetOpt,     // [98]
			uninstallOpt, // [99]
		}},
	}}
}
