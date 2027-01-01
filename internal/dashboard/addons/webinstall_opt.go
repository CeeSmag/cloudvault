package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// Web App: fetches it, as a step of the setup. Afterwards row [15] has it.
var webinstallOpt = dashboard.Job{
	ID: "webinstall", Label: "Web App",
	Help:   "Web interface for browsers. Not required if you only use API clients such as VaultDrive.",
	Status: func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Web) },
	Changes: func(s dashboard.State) []string {
		return []string{"Downloads it from " + s.WebSource() + " and serves it over HTTP(S) to browsers."}
	},
	Pending: "Downloading the web app...",
	Work:    func(ctx context.Context, s dashboard.State) (string, error) { return s.Settings.InstallWebapp(ctx) },
}
