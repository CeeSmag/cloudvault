package addons

import (
	"cloudvault/internal/dashboard"
)

// setupSteps are what a computer needs to be a cloud, in order.
func setupSteps() dashboard.Steps {
	return dashboard.Steps{ID: "setup", Title: "Set Up", Next: setupNext, Items: []dashboard.Addon{
		passwordOpt,
		storagefolderOpt,
		dashboard.Hotkey{Key: "s", Hint: "Start", Item: withRights(startserverOpt)},
		withRights(bootOpt),
		withRights(homeOpt), // has no row: the firewall is in the window At Home
		webinstallOpt,       // nor has this one: it is part of Browser Access
		withRights(toolsOpt),
		dashboard.Hotkey{Key: "t", Hint: "Away", Item: tailscalePage()},
		withRights(awakeOpt),
	}}
}

// withRights is the job as it is, but for root, who has all rights: the window announces a
// password for each that asks for some.
func withRights(job dashboard.Job) dashboard.Job {
	if dashboard.IsRoot() {
		job.Rights = nil
	}
	return job
}

// stepsWindow is the window of the steps without their rows.
type stepsWindow []dashboard.Addon

// Addons implements dashygotui.Addon.
func (w stepsWindow) Addons() []dashboard.Addon { return w }

// setupPage is the Settings tab. Its rows keep their numbers for good: people know them.
func setupPage() dashboard.Page {
	// First the two addons that make the window of the steps, and then their rows, which have
	// places of their own and not all beside each other.
	// dashygotui:gap GAPS.md#the-rows-of-a-list-of-steps
	steps := setupSteps().Addons()
	step := steps[2:]
	return dashboard.Page{Title: "Settings", Help: "Everything you can choose for your cloud: the password, the folder, who gets in, how much space it takes, and help when something does not work.", Panels: []dashboard.Panel{
		{Title: "What It Needs", Badge: setupBadge, Number: 1, Items: []dashboard.Addon{
			step[0], // [1] the password
			step[1], // [2] the folder
			storagefolderView,
			step[2],       // [3] the server
			step[3],       // [4] start with the PC
			networkPage(), // [5]
			step[7],       // [6] Tailscale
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
		{Title: "Help, Speed", Items: []dashboard.Addon{
			stepsWindow(steps[:2]),
			dashboard.Hotkey{Key: "d", Hint: "Health", Item: diagnosticsPage()}, // [16]
			dashboard.Hotkey{Key: "u", Hint: "Set up", Item: setupOpt},          // [17]
			workersOpt, // [18]
		}},
		{Title: "This Computer", Number: 25, Items: []dashboard.Addon{
			step[6],        // [25] the video tools
			step[8],        // [26] sleep
			updateOpt(),    // [27]
			updatecheckOpt, // [28]
		}},
		{Title: "Stop or Reset", Number: 97, Items: []dashboard.Addon{
			stopexitOpt,  // [97]
			resetOpt,     // [98]
			uninstallOpt, // [99]
		}},
	}}
}
