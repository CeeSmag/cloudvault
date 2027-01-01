package addons

import (
	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [14] Junk File Filter.
var junkOpt = stdaddons.Pick[dashboard.State]{
	ID: "junk", Label: "Junk File Filter",
	Help: "Hides system metadata files such as Thumbs.db and .DS_Store, and skips them on upload. " +
		"Files already stored are not deleted. Saving restarts the service.",
	Items: []modal.Item{
		{Label: "On (recommended)", Value: "on", Detail: "Junk files are hidden and skipped on upload"},
		{Label: "Off", Value: "off", Detail: "All files are stored and listed"},
	},
	Status: func(s dashboard.State) dashygotui.Status {
		return s.OnOff(s.Snap.Settings.Junk, s.Snap.Service.Pending.Junk)
	},
	Get:  func(s dashboard.State) string { return s.Word(s.Snap.Settings.Junk) },
	Save: dashboard.Setter(dashboard.Settings.SetJunk).Save,
}
