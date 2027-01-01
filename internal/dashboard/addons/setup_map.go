package addons

import (
	"cloudvault/internal/dashboard"
)

// setupSteps are what a computer needs to run the service, in order.
func setupSteps() dashboard.Steps {
	return dashboard.Steps{ID: "setup", Title: "Setup Wizard", Next: setupNext, Items: []dashboard.Addon{
		passwordOpt,
		storagefolderOpt,
		dashboard.Hotkey{Key: "s", Hint: "Start", Item: withRights(startserverOpt)},
		withRights(bootOpt),
		withRights(homeOpt), // has no row: the firewall is in the window LAN Access
		webinstallOpt,       // nor has this one: it is part of Web App
		withRights(toolsOpt),
		dashboard.Hotkey{Key: "t", Hint: "Tailscale", Item: tailscalePage()},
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
	return dashboard.Page{Title: "Settings", Help: "Server configuration: authentication, storage, network access, Tailscale, transcoding, diagnostics and updates.", Panels: []dashboard.Panel{
		{Title: "Setup", Badge: setupBadge, Number: 1, Items: []dashboard.Addon{
			step[0], // [1] the master password
			step[1], // [2] the storage directory
			storagefolderView,
			step[2],       // [3] the service
			step[3],       // [4] start on boot
			networkPage(), // [5]
			step[7],       // [6] Tailscale
		}},
		{Title: "Storage", Number: 10, Items: []dashboard.Addon{
			storagelimitsOpt, // [10]
			trashdaysOpt,     // [11]
			trashOpt,         // [12]
		}},
		{Title: "Web, Media", Items: []dashboard.Addon{
			transcodeOpt, // [13]
			junkOpt,      // [14]
			webappOpt,    // [15]
		}},
		{Title: "Admin Tools", Items: []dashboard.Addon{
			stepsWindow(steps[:2]),
			dashboard.Hotkey{Key: "d", Hint: "Diagnostics", Item: diagnosticsPage()}, // [16]
			dashboard.Hotkey{Key: "u", Hint: "Setup", Item: setupOpt},                // [17]
			workersOpt, // [18]
		}},
		{Title: "Host System", Number: 25, Items: []dashboard.Addon{
			step[6],        // [25] FFmpeg and Poppler
			step[8],        // [26] sleep
			updateOpt(),    // [27]
			updatecheckOpt, // [28]
		}},
		{Title: "Maintenance", Number: 97, Items: []dashboard.Addon{
			stopexitOpt,  // [97]
			resetOpt,     // [98]
			uninstallOpt, // [99]
		}},
	}}
}
