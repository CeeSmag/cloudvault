package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// Web App: fetches it, as a step of the setup. Afterwards row [15] has it, Browser Access.
var webinstallOpt = dashboard.Job{
	ID: "webinstall", Label: "Web App",
	Help:   "Phones and computers open your cloud with it, in a browser. If you only use VaultDrive, you can leave it out.",
	Status: func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Web) },
	Changes: func(s dashboard.State) []string {
		return []string{"Downloads it from " + s.WebSource() + ", so that phones and computers can open your files in a browser."}
	},
	Pending: "Downloading the web app...",
	Work:    func(ctx context.Context, s dashboard.State) (string, error) { return s.Settings.InstallWebapp(ctx) },
}
