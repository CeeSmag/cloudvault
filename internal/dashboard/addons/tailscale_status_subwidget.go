package addons

import (
	"cmp"

	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// The status in the window Away From Home: the login, how it was done, and the address.
// The rows below say the rest.
var tailscaleStatusSubwidget = dashboard.Widget{
	Title: "Status", Subtitle: "reach your cloud from anywhere", MinHeight: 5,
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
			login.Value, login.More = th.Green.Render("Logged in as "+cmp.Or(svc.LoginName, "an account")), []string{svc.Tailnet, svc.IP}
			return []panel.Field{login, {Label: "By", Value: ts.LoginMethod}, {Label: "Address", Value: th.Cyan.Render(cmp.Or(ts.Mesh.ServeURL, "none yet"))}}
		case svc.BackendState == "NeedsMachineAuth":
			login.Value = th.Orange.Render("Logged in; the administrator of the account has to approve this server")
		case svc.LoginActive || svc.AuthURL != "":
			login.Value = th.Orange.Render("Waits for you: log in and approve this server")
		case svc.LoginError != "":
			login.Value = th.Red.Render(text.OneLine(svc.LoginError))
		}
		return []panel.Field{login}
	},
}
