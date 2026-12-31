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
	Help: "Windows and macOS drop hidden helper files into folders by themselves: Thumbs.db, .DS_Store, files starting with ._ and a few more. " +
		"ON hides them from lists and search, and throws them away when they are uploaded. OFF stores and shows them like any other file. " +
		"Files that are already stored are never deleted. Saving restarts the server.",
	Items: []modal.Item{
		{Label: "ON (Recommended)", Value: "on", Detail: "Hide junk files and discard them on upload"},
		{Label: "OFF", Value: "off", Detail: "Keep every file exactly as it is uploaded"},
	},
	Status: func(s dashboard.State) dashygotui.Status {
		return s.OnOff(s.Snap.Settings.Junk, s.Snap.Service.Pending.Junk)
	},
	Get:  func(s dashboard.State) string { return s.Word(s.Snap.Settings.Junk) },
	Save: dashboard.Setter(dashboard.Settings.SetJunk).Save,
}
