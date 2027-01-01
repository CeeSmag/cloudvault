package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [15] Web App: fetches the web app, switches it on and off, and removes it.
var webappOpt = stdaddons.Pick[dashboard.State]{
	ID: "webapp", Label: "Web App",
	Help:   "Enables or disables the web app. When disabled, the server only answers API clients such as VaultDrive.",
	Rows:   func(c *dashboard.Ctx) []modal.Item { return webappChoices(c.State()) },
	Status: webappStatus,
	Get: func(s dashboard.State) string {
		if s.Snap.Setup.Web.IsTodo() {
			return "not installed"
		}
		return s.Word(s.Snap.Settings.Webapp)
	},
	Save: func(ctx context.Context, s dashboard.State, value string) (string, error) {
		switch value {
		case "install":
			return s.Settings.InstallWebapp(ctx)
		case "remove":
			return s.Settings.RemoveWebapp(ctx)
		}
		return s.Settings.SetWebapp(ctx, value)
	},
}

func webappStatus(s dashboard.State) dashygotui.Status {
	switch web, set := s.Snap.Setup.Web, s.Snap.Settings; {
	case !set.Webapp, web.IsDone():
		return s.OnOff(set.Webapp, s.Snap.Service.Pending.Webapp)
	case web.IsWrong():
		return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: web.Detail}
	default:
		return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: web.Detail}
	}
}

// webappChoices are what fits: without its files the web app cannot be enabled.
func webappChoices(s dashboard.State) []modal.Item {
	install := modal.Item{Label: "Install the web app (recommended)", Value: "install", Detail: "Downloads it from " + s.WebSource() + " and enables it"}
	on := modal.Item{Label: "On (recommended)", Value: "on", Detail: "Serve the web app over HTTP(S), password required"}
	off := modal.Item{Label: "Off", Value: "off", Detail: "Web app disabled; the API stays available (VaultDrive)"}
	remove := modal.Item{Label: "Remove the web app", Value: "remove", Detail: "Deletes the web app files and disables the web app"}
	switch web := s.Snap.Setup.Web; {
	case s.Snap.Service.Web == "" && !s.Snap.Settings.Webapp:
		return []modal.Item{install}
	case s.Snap.Service.Web == "":
		return []modal.Item{install, off}
	case web.IsWrong():
		install.Label, install.Detail = "Update the web app (recommended)", "Downloads it from "+s.WebSource()+"; replaces the old files"
		return []modal.Item{install, off, remove}
	}
	return []modal.Item{on, off, remove}
}
