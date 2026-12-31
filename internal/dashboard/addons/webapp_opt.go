package addons

import (
	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [15] Browser Access.
var webappOpt = stdaddons.Pick[dashboard.State]{
	ID: "webapp", Label: "Browser Access",
	Help: "Lets you open your files in any web browser (the web app). When it is off, only programs such as VaultDrive get in.",
	Items: []modal.Item{
		{Label: "On (recommended)", Value: "on", Detail: "Any browser can open your cloud, with the password"},
		{Label: "Off", Value: "off", Detail: "Browsers find nothing; VaultDrive goes on working"},
	},
	Status: func(s dashboard.State) dashygotui.Status {
		return s.OnOff(s.Snap.Settings.Webapp, s.Snap.Service.Pending.Webapp)
	},
	Get:  func(s dashboard.State) string { return s.Word(s.Snap.Settings.Webapp) },
	Save: dashboard.Setter(dashboard.Settings.SetWebapp).Save,
}
