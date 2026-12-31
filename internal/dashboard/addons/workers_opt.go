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
	Help: "How many files can upload simultaneously. More workers speed up multi-file transfers on fast networks; " +
		"fewer workers reduce disk and Wi-Fi contention. Saving restarts the server.",
	Rows: func(c *dashboard.Ctx) []modal.Item {
		p := c.State().Snap.Settings.Machine
		return []modal.Item{
			{Label: "Automatic (Recommended)", Value: "auto", Detail: "Auto-tune upload workers on every server start"},
			{Label: fmt.Sprintf("Optimal: %d workers (this machine can take %d)", p.OptimalWorkers, p.CeilingWorkers), Value: strconv.Itoa(p.OptimalWorkers),
				Detail: fmt.Sprintf("%s, %s, %d threads", p.DriveDescription, p.NetworkDesc, p.CPUThreads)},
		}
	},
	Own: modal.Item{Label: "Another number...", Detail: "A whole number, up to what this machine can take."},
	Status: func(s dashboard.State) dashygotui.Status {
		set := s.Snap.Settings
		value := fmt.Sprintf("%d / %d threads", set.Workers, set.Threads)
		if set.WorkersAuto {
			value = "Auto - " + value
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
