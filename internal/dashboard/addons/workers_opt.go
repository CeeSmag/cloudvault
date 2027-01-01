package addons

import (
	"fmt"
	"strconv"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [18] Files at Once: automatic, what an evaluation of this machine recommends,
// or a number of the user's own.
var workersOpt = stdaddons.Pick[dashboard.State]{
	ID: "workers", Label: "Files at Once",
	Help: "Upload speed: how many files are uploaded at the same time. Automatic is right for nearly everybody; " +
		"fewer helps when the WiFi or the disk is slow. Saving restarts your cloud.",
	Rows: func(c *dashboard.Ctx) []modal.Item {
		p := c.State().Snap.Settings.Machine
		return []modal.Item{
			{Label: "Automatic (recommended)", Value: "auto", Detail: "Finds the best number each time your cloud starts"},
			{Label: fmt.Sprintf("Best for this computer: %d (at most %d)", p.OptimalWorkers, p.CeilingWorkers), Value: strconv.Itoa(p.OptimalWorkers),
				Detail: fmt.Sprintf("%s, %s, %d threads", p.DriveDescription, p.NetworkDesc, p.CPUThreads)},
		}
	},
	Own: modal.Item{Label: "Another number...", Detail: "Up to what this computer can take"},
	Status: func(s dashboard.State) dashygotui.Status {
		set := s.Snap.Settings
		value := strconv.Itoa(set.Workers)
		if set.WorkersAuto {
			value = "Automatic, " + strconv.Itoa(set.Machine.OptimalWorkers)
		}
		return s.Applied(value, s.Snap.Service.Pending.Workers)
	},
	Get: func(s dashboard.State) string {
		if s.Snap.Settings.WorkersAuto {
			return "auto"
		}
		return strconv.Itoa(s.Snap.Settings.Workers)
	},
	Save: dashboard.Setter(dashboard.Settings.SetWorkers).Save,
}
