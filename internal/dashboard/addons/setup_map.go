package addons

import (
	"cloudvault/internal/dashboard"
)

// setupPage is the Settings tab. Its rows keep their numbers for good: people know them.
func setupPage() dashboard.Page {
	return dashboard.Page{Title: "Settings", Help: "Everything you can choose for your cloud: the password, the folder, who gets in, how much space it takes, and help when something does not work.", Panels: []dashboard.Panel{
		{Title: "What It Needs", Badge: setupBadge, Number: 1, Items: []dashboard.Addon{
			passwordOpt,      // [1]
			storagefolderOpt, // [2]
			dashboard.Hotkey{Key: "s", Hint: "Start", Item: startserverOpt}, // [3]
			bootOpt,       // [4]
			networkPage(), // [5]
			dashboard.Hotkey{Key: "t", Hint: "Away", Item: tailscalePage()}, // [6]
		}},
		{Title: "Space", Number: 10, Items: []dashboard.Addon{
			storagelimitsOpt, // [10]
			trashdaysOpt,     // [11]
			trashOpt,         // [12]
		}},
		{Title: "Files", Items: []dashboard.Addon{
			transcodeOpt, // [13]
			junkOpt,      // [14]
			webappOpt,    // [15]
		}},
		{Title: "Help", Items: []dashboard.Addon{
			dashboard.Hotkey{Key: "d", Hint: "Health", Item: diagnosticsPage()}, // [16]
		}},
		{Title: "Speed", Number: 18, Items: []dashboard.Addon{
			workersOpt, // [18]
		}},
		{Title: "Stop or Reset", Number: 97, Items: []dashboard.Addon{
			stopexitOpt,  // [97]
			resetOpt,     // [98]
			uninstallOpt, // [99]
		}},
	}}
}
