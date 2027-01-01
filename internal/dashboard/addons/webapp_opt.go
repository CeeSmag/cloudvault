package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [15] Browser Access: fetches the web app, switches it on and off, and removes it.
var webappOpt = stdaddons.Pick[dashboard.State]{
	ID: "webapp", Label: "Browser Access",
	Help:   "Lets you open your files in any web browser (the web app). When it is off, only programs such as VaultDrive get in.",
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

// webappChoices are what fits: without the web app browsers cannot be let in.
func webappChoices(s dashboard.State) []modal.Item {
	install := modal.Item{Label: "Install the web app (recommended)", Value: "install", Detail: "Downloads it from " + s.WebSource() + ", and lets browsers in"}
	on := modal.Item{Label: "On (recommended)", Value: "on", Detail: "Any browser can open your cloud, with the password"}
	off := modal.Item{Label: "Off", Value: "off", Detail: "Browsers find nothing; VaultDrive goes on working"}
	remove := modal.Item{Label: "Remove the web app", Value: "remove", Detail: "Deletes it; browsers find nothing until it is installed again"}
	switch web := s.Snap.Setup.Web; {
	case s.Snap.Service.Web == "" && !s.Snap.Settings.Webapp:
		return []modal.Item{install}
	case s.Snap.Service.Web == "":
		return []modal.Item{install, off}
	case web.IsWrong():
		install.Label, install.Detail = "Install the new web app (recommended)", "Downloads it from "+s.WebSource()+"; the old one goes on until then"
		return []modal.Item{install, off, remove}
	}
	return []modal.Item{on, off, remove}
}
