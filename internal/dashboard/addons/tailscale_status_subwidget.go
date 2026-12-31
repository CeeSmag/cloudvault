package addons

import (
	"cmp"

	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// The Remote Access window's status: the login, how it was done, and the address.
// The rows below say the rest.
var tailscaleStatusSubwidget = dashboard.Widget{
	Title: "Status", Subtitle: "reach CloudVault from anywhere", MinHeight: 5,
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
			login.Value, login.More = th.Green.Render("Logged in as "+cmp.Or(svc.LoginName, "this tailnet")), []string{svc.Tailnet, svc.IP}
			return []panel.Field{login, {Label: "Method", Value: ts.LoginMethod}, {Label: "URL", Value: th.Cyan.Render(ts.Mesh.ServeURL)}}
		case svc.BackendState == "NeedsMachineAuth":
			login.Value = th.Orange.Render("Logged in; waiting for an admin to approve this device")
		case svc.LoginActive || svc.AuthURL != "":
			login.Value = th.Orange.Render("Waiting for login approval")
		case svc.LoginError != "":
			login.Value = th.Red.Render(text.OneLine(svc.LoginError))
		}
		return []panel.Field{login}
	},
}
