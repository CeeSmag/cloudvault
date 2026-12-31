package addons

import (
	"slices"
	"strings"

	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// The status in the window At Home: what the firewall allows, and the
// addresses other devices use.
var networkStatusSubwidget = dashboard.Widget{
	Title: "Status", Subtitle: "phones and computers in your home network", MinHeight: 6,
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
			add("Firewall", th.Amber.Render("port "+port+" open for "+strings.Join(from, ", ")+", not for the network of today"))
		case fw.Noted:
			add("Firewall", "port "+port+" opened in "+fw.Ours()+" for "+strings.Join(from, ", ")+", not checked")
		case fw.Unknown():
			add("Firewall", strings.TrimSpace("not checked: only the administrator can read the rules of the firewall "+fw.Other))
		case !fw.Installed:
			add("Firewall", "none found that CloudVault can open or close")
		case !fw.Enabled:
			add("Firewall", th.Amber.Render("switched off, so it keeps nobody out"))
		case fw.Blocked():
			add("Firewall", th.Red.Render("closed: phones and computers at home cannot connect"))
		default:
			add("Firewall", th.Green.Render("port "+port+" open for "+strings.Join(from, ", ")))
		}
		if slices.Contains(from, "anywhere") {
			add("Firewall", th.Amber.Render(`! "anywhere" is every network this computer joins, public WiFi too`))
		}
		if fw.ReadErr != nil {
			add("Firewall", th.Amber.Render("not all of its rules can be read: "+text.OneLine(fw.ReadErr.Error())))
		}
		for _, url := range svc.LAN {
			add("Address", th.Cyan.Render(url))
		}
		switch {
		case !svc.OnNetwork:
			add("Address", "this computer only, as Who Can Connect says")
		case len(svc.LAN) == 0:
			add("Address", "this computer is in no home network")
		}
		return fields
	},
}
