package addons

import (
	"cmp"

	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// The status in the window Tailscale: the login, how it was done, and the URL.
// The rows below say the rest.
var tailscaleStatusSubwidget = dashboard.Widget{
	Title: "Status", Subtitle: "Tailscale node", MinHeight: 5,
	Fields: func(c *dashboard.Ctx) []panel.Field {
		if !c.Ready() {
			return nil
		}
		th, ts := c.Theme(), c.State().Snap.Tailscale
		svc, login := ts.Service, panel.Field{Label: "Login", Value: th.Red.Render("Not logged in")}
		switch {
		case ts.Err != "":
			login.Value = th.Amber.Render(text.OneLine(c.State().Named(c, ts.Err)))
		case ts.LoggedIn:
			login.Value, login.More = th.Green.Render("Logged in as "+cmp.Or(svc.LoginName, "an unknown user")), []string{svc.Tailnet, svc.IP}
			return []panel.Field{login, {Label: "Method", Value: ts.LoginMethod}, {Label: "URL", Value: th.Cyan.Render(cmp.Or(ts.Mesh.ServeURL, "no DNS name assigned"))}}
		case svc.BackendState == "NeedsMachineAuth":
			login.Value = th.Orange.Render("Logged in. Waiting for device approval by the tailnet administrator")
		case svc.LoginActive || svc.AuthURL != "":
			login.Value = th.Orange.Render("Login pending: open the login URL and authorize this node")
		case svc.LoginError != "":
			login.Value = th.Red.Render(text.OneLine(svc.LoginError))
		}
		return []panel.Field{login}
	},
}
