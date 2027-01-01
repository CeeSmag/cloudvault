package addons

import (
	"slices"
	"strings"

	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// The status in the window LAN Access: what the firewall allows, and the
// URLs that LAN clients use.
var networkStatusSubwidget = dashboard.Widget{
	Title: "Status", Subtitle: "firewall rules and LAN URLs", MinHeight: 6,
	Fields: func(c *dashboard.Ctx) (fields []panel.Field) {
		if !c.Ready() {
			return nil
		}
		th, svc := c.Theme(), c.State().Snap.Service
		fw, port := svc.Firewall, svc.Port
		add := func(label, value string) { fields = append(fields, panel.Field{Label: label, Value: value}) }

		var from []string
		for _, r := range fw.Allowed {
			if r.Anywhere() {
				r.Source = "anywhere"
			}
			if !slices.Contains(from, r.Source) {
				from = append(from, r.Source)
			}
		}
		switch {
		case fw.OtherNetwork:
			add("Firewall", th.Amber.Render("port "+port+" allowed from "+strings.Join(from, ", ")+", not the current subnet"))
		case fw.Noted:
			add("Firewall", "port "+port+" allowed in "+fw.Ours()+" from "+strings.Join(from, ", ")+", not verified")
		case fw.Unknown():
			add("Firewall", strings.TrimSpace(fw.Other+" rules not checked: root privileges required"))
		case !fw.Installed:
			add("Firewall", "no supported firewall found (ufw, firewalld)")
		case !fw.Enabled:
			add("Firewall", th.Amber.Render("ufw is disabled: no port is blocked"))
		case fw.Blocked():
			add("Firewall", th.Red.Render("port "+port+" blocked: LAN clients cannot connect"))
		default:
			add("Firewall", th.Green.Render("port "+port+" allowed from "+strings.Join(from, ", ")))
		}
		if slices.Contains(from, "anywhere") {
			add("Firewall", th.Amber.Render(`! "anywhere" allows every network, including public Wi-Fi`))
		}
		if fw.ReadErr != nil {
			add("Firewall", th.Amber.Render("some rules could not be read: "+text.OneLine(fw.ReadErr.Error())))
		}
		for _, url := range svc.LAN {
			add("LAN URL", th.Cyan.Render(url))
		}
		switch {
		case !svc.OnNetwork:
			add("LAN URL", "localhost only (listen address)")
		case len(svc.LAN) == 0:
			add("LAN URL", "no LAN interface")
		}
		return fields
	},
}
