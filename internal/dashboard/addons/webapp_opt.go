package addons

import (
	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [15] Web App.
var webappOpt = stdaddons.Pick[dashboard.State]{
	ID: "webapp", Label: "Web App",
	Help: "The web app is the browser file manager, served over HTTP and Tailscale. " +
		"ON serves it to browsers. OFF disables the web UI entirely (browsers get 404 Not Found). " +
		"Desktop and mobile clients (such as VaultDrive) keep working either way.",
	Items: []modal.Item{
		{Label: "ON (Recommended)", Value: "on", Detail: "Serve the web app to browsers"},
		{Label: "OFF", Value: "off", Detail: "Disable the web UI; the API and VaultDrive keep working"},
	},
	Status: func(s dashboard.State) dashygotui.Status {
		return s.OnOff(s.Snap.Settings.Webapp, s.Snap.Service.Pending.Webapp)
	},
	Get:  func(s dashboard.State) string { return s.Word(s.Snap.Settings.Webapp) },
	Save: dashboard.Setter(dashboard.Settings.SetWebapp).Save,
}
