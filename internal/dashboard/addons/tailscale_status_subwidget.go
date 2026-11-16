package addons

import (
	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// The Remote Access window's status: the login, how it was done, the
// address, and the saved settings.
var tailscaleStatusSubwidget = dashboard.Widget{
	Title:     "Status",
	Subtitle:  "reach CloudVault from anywhere",
	MinHeight: 7,
	Render: func(c *dashboard.Ctx, _ dashygotui.Size) []string {
		th, ts := c.Theme(), c.State().Snap.Tailscale
		svc := ts.Service

		login := th.Red.Render("Not logged in")
		switch {
		case ts.Err != "":
			login = th.Amber.Render(text.OneLine(ts.Err))
		case ts.LoggedIn:
			who := svc.LoginName
			if who == "" {
				who = "this tailnet"
			}
			login = th.Green.Render("Logged in as " + who)
			if svc.Tailnet != "" {
				login += " " + th.Muted.Render("("+svc.Tailnet+")")
			}
			if svc.IP != "" {
				login += " " + th.Muted.Render("IP "+svc.IP)
			}
		case svc.BackendState == "NeedsMachineAuth":
			login = th.Orange.Render("Logged in; waiting for an admin to approve this device")
		case svc.LoginActive || svc.AuthURL != "":
			login = th.Orange.Render("Waiting for login approval")
		case svc.LoginError != "":
			login = th.Red.Render(text.OneLine(svc.LoginError))
		}
		rows := []string{panel.Row(th, "Login", login)}
		if ts.LoggedIn {
			rows = append(rows, panel.Row(th, "Method", th.Muted.Render(ts.LoginMethod)))
			if ts.Mesh.ServeURL != "" {
				rows = append(rows, panel.Row(th, "URL", th.Cyan.Render(ts.Mesh.ServeURL)))
			}
		}
		key := th.Muted.Render("not set (optional)")
		if ts.KeySaved {
			key = th.Cyan.Render(ts.KeyMasked) + " " + th.Muted.Render("(saved)")
		}
		https := th.Muted.Render("HTTP only (port 80)")
		if ts.HTTPS {
			https = "Let's Encrypt auto-certificates"
		}
		return append(rows,
			panel.Row(th, "Mesh", c.OnOff(ts.Enabled)),
			panel.Row(th, "Auth key", key),
			panel.Row(th, "Device", th.White.Render(ts.Hostname)),
			panel.Row(th, "HTTPS", https),
		)
	},
}
