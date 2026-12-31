package addons

import (
	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [14] Hide Junk Files.
var junkOpt = stdaddons.Pick[dashboard.State]{
	ID: "junk", Label: "Hide Junk Files",
	Help: "Windows and Mac leave small helper files in every folder, such as Thumbs.db and .DS_Store. On keeps them out of your cloud. " +
		"What is stored already is never deleted. Saving restarts your cloud.",
	Items: []modal.Item{
		{Label: "On (recommended)", Value: "on", Detail: "Junk files are hidden, and left out when they are uploaded"},
		{Label: "Off", Value: "off", Detail: "Every file is kept and shown"},
	},
	Status: func(s dashboard.State) dashygotui.Status {
		return s.OnOff(s.Snap.Settings.Junk, s.Snap.Service.Pending.Junk)
	},
	Get:  func(s dashboard.State) string { return s.Word(s.Snap.Settings.Junk) },
	Save: dashboard.Setter(dashboard.Settings.SetJunk).Save,
}
