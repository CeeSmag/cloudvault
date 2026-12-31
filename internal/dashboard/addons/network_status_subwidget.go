package addons

import (
	"slices"
	"strings"

	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// The Local Network Access window's status: what the firewall allows, and the
// addresses other devices use.
var networkStatusSubwidget = dashboard.Widget{
	Title: "Status", Subtitle: "other devices at home - firewall changes need sudo", MinHeight: 6,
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
		case fw.Unknown():
			add("Firewall", strings.TrimSpace("not checked: only the administrator can read the rules of the firewall "+fw.Other))
		case !fw.Installed:
			add("Firewall", "no ufw firewall on this PC: port "+port+" is not blocked")
		case !fw.Enabled:
			add("Firewall", th.Amber.Render("ufw is installed but turned off: port "+port+" is not blocked"))
		case fw.Blocked():
			add("Firewall", th.Red.Render("port "+port+" BLOCKED: other devices cannot connect"))
		case fw.OtherNetwork:
			add("Firewall", th.Amber.Render("port "+port+" allowed from "+strings.Join(from, ", ")+", not from the network of today"))
		default:
			add("Firewall", th.Green.Render("port "+port+" ALLOWED from "+strings.Join(from, ", ")))
		}
		if slices.Contains(from, "anywhere") {
			add("Firewall", th.Amber.Render(`! "anywhere" includes any network this PC joins (e.g. public Wi-Fi)`))
		}
		if fw.ReadErr != nil {
			add("Firewall", th.Amber.Render("could not read all ufw rules: "+text.OneLine(fw.ReadErr.Error())))
		}
		for _, url := range svc.LAN {
			add("From home", th.Cyan.Render(url)+" (plain HTTP)")
		}
		switch {
		case !svc.OnNetwork:
			add("From home", "this computer only, as Who Can Connect says")
		case len(svc.LAN) == 0:
			add("From home", "no local network address found")
		}
		return fields
	},
}
