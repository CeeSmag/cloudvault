package addons

import (
	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [28] Update Check.
var updatecheckOpt = stdaddons.Pick[dashboard.State]{
	ID: "updatecheck", Label: "Update Check",
	Help: "Checks the GitHub releases once every 24 hours. No data is sent; GitHub sees only the public IP address.",
	Items: []modal.Item{
		{Label: "On (recommended)", Value: "on", Detail: "Notifies about new releases; installs only after confirmation"},
		{Label: "Off", Value: "off", Detail: "No automatic check. Open Update to check manually"},
	},
	Status: func(s dashboard.State) dashygotui.Status { return s.OnOff(s.Snap.Service.Update.On, false) },
	Get:    func(s dashboard.State) string { return s.Word(s.Snap.Service.Update.On) },
	Save:   dashboard.Setter(dashboard.Settings.SetUpdateCheck).Save,
}
