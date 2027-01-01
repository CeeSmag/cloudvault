package addons

import (
	"fmt"
	"strconv"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [18] Upload Workers: automatic, what an evaluation of this machine recommends,
// or a number of the user's own.
var workersOpt = stdaddons.Pick[dashboard.State]{
	ID: "workers", Label: "Upload Workers",
	Help: "Number of parallel upload workers. Default: automatic. Use fewer on slow Wi-Fi or hard disks. " +
		"Saving restarts the service.",
	Rows: func(c *dashboard.Ctx) []modal.Item {
		p := c.State().Snap.Settings.Machine
		return []modal.Item{
			{Label: "Automatic (recommended)", Value: "auto", Detail: "Calculated from disk, network and CPU at every service start"},
			{Label: fmt.Sprintf("Recommended for this host: %d (maximum %d)", p.OptimalWorkers, p.CeilingWorkers), Value: strconv.Itoa(p.OptimalWorkers),
				Detail: fmt.Sprintf("%s, %s, %d threads", p.DriveDescription, p.NetworkDesc, p.CPUThreads)},
		}
	},
	Own: modal.Item{Label: "Custom number...", Detail: "Up to the maximum for this host"},
	Status: func(s dashboard.State) dashygotui.Status {
		set := s.Snap.Settings
		value := strconv.Itoa(set.Workers)
		if set.WorkersAuto {
			value = "Auto, " + strconv.Itoa(set.Machine.OptimalWorkers)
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
