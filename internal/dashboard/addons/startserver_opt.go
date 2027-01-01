package addons

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [3] Start CloudVault: installs CloudVault where it is not yet, or mends that, and
// starts the service. One that runs with changed settings is restarted.
var startserverOpt = dashboard.Job{
	ID: "start", Label: "Start CloudVault",
	Help:   "Switches your cloud on, so that you can reach your files, also when this window is closed and nobody is logged in. It mends an installation that is broken.",
	Status: func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Server) },
	Changes: func(s dashboard.State) (changes []string) {
		svc := s.Snap.Service
		switch {
		case startserverRestarts(s):
			return []string{"Restarts your cloud, so that it uses the changed settings. What is being uploaded or watched now is cut off."}
		case svc.Installed:
			return nil // it is only stopped
		}
		changes = []string{"Copies the program to a place of its own, so that the download can be deleted, and adds the command cloudvault with its manual.",
			"Adds a service that runs it in the background. It uses port " + svc.Port + " and can be reached from " +
				map[bool]string{true: "every network this computer is in.", false: "this computer only."}[svc.OnNetwork],
			"Adds CloudVault to the menu of the desktop, and an icon beside the clock at every login."}
		if s.Snap.Service.Update.On {
			changes = append(changes, "Asks github.com once a day whether there is a new version, and tells you. Look for Updates, in Settings, switches that off.")
		}
		if svc.AsRoot {
			changes = append(changes, "You are root, so your cloud runs as root, too. An account of its own is better: log in with that one and start cloudvault there.")
		}
		if svc.OnNetwork && len(svc.LAN) == 0 {
			changes = append(changes, "This computer is in no home network. If it is on the internet, as a rented server is, everybody there may find your cloud from this step on, "+
				"with the password as its only lock. To avoid that, first set Who Can Connect, in At Home, to 127.0.0.1:"+svc.Port+", and include Away From Home to open it elsewhere.")
		}
		return changes
	},
	Rights: func(_ context.Context, s dashboard.State) error {
		return s.Rights(map[bool]string{true: "restart", false: "start"}[startserverRestarts(s)])
	},
	Pending: "Starting CloudVault...",
	Work: func(ctx context.Context, s dashboard.State) (string, error) {
		if startserverRestarts(s) {
			return s.Service.Restart(ctx)
		}
		return s.Service.Start(ctx)
	},
	MustFinish: true, // it may be repairing the service's files
	WhenDone: func(c *dashboard.Ctx) tea.Cmd {
		c.Flash("Your cloud is on already. To restart it: " + c.RowRef("restart") + ".")
		return nil
	},
}

// startserverRestarts reports whether the service runs and does not use the settings of now.
func startserverRestarts(s dashboard.State) bool {
	return s.Snap.Service.Unit.Active && s.Snap.Service.Pending.Any()
}
