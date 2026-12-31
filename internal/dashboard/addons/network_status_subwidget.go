package addons

import (
	"slices"
	"strings"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// The Local Network Access window's status: the listen address, what the
// firewall allows, and the addresses other devices use.
var networkStatusSubwidget = dashboard.Widget{
	Title:     "Status",
	Subtitle:  "other devices at home - firewall changes need sudo",
	MinHeight: 6,
	Render: func(c *dashboard.Ctx, _ dashygotui.Size) []string {
		th, svc := c.Theme(), c.State().Snap.Service
		fw, port := svc.Firewall, svc.Port
		reach := th.Muted.Render("(this computer only)")
		if svc.OnNetwork {
			reach = th.Muted.Render("(reachable from the local network)")
		}
		rows := []string{panel.Row(th, "Listen", th.White.Render(svc.Listen)+" "+reach)}

		var firewall []string
		switch {
		case fw.Unknown():
			firewall = []string{th.Muted.Render(strings.TrimSpace("not checked: only the administrator can read the rules of the firewall " + fw.Other))}
		case !fw.Installed:
			firewall = []string{th.Muted.Render("no ufw firewall on this PC: port " + port + " is not blocked")}
		case !fw.Enabled:
			firewall = []string{th.Amber.Render("ufw is installed but turned off: port " + port + " is not blocked")}
		case fw.Blocked():
			firewall = []string{th.Red.Render("port " + port + " BLOCKED: other devices cannot connect")}
		default:
			var from []string
			anywhere := false
			for _, r := range fw.Allowed {
				src := r.Source
				if r.Anywhere() {
					src, anywhere = "anywhere", true
				}
				if !slices.Contains(from, src) {
					from = append(from, src)
				}
			}
			firewall = []string{th.Green.Render("port " + port + " ALLOWED from " + strings.Join(from, ", "))}
			if fw.OtherNetwork {
				firewall = []string{th.Amber.Render("port " + port + " allowed from " + strings.Join(from, ", ") + ", not from the network of today")}
			}
			if anywhere {
				firewall = append(firewall, th.Amber.Render(`! "anywhere" includes any network this PC joins (e.g. public Wi-Fi)`))
			}
		}
		for i, line := range firewall {
			label := ""
			if i == 0 {
				label = "Firewall"
			}
			rows = append(rows, panel.Row(th, label, line))
		}
		if fw.ReadErr != nil {
			rows = append(rows, panel.Row(th, "", th.Amber.Render("could not read all ufw rules: "+text.OneLine(fw.ReadErr.Error()))))
		}
		for i, url := range svc.LAN {
			label := ""
			if i == 0 {
				label = "From home"
			}
			rows = append(rows, panel.Row(th, label, th.Cyan.Render(url)+" "+th.Muted.Render("(plain HTTP)")))
		}
		if len(svc.LAN) == 0 {
			rows = append(rows, panel.Row(th, "From home", th.Muted.Render("no local network address found")))
		}
		return rows
	},
}
