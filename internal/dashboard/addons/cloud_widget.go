package addons

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// Server Status: whether the service runs, how much disk space is left, and the URLs of the server.
// An address is shown only when it works; otherwise the line says why there is none.
var cloudWidget = dashboard.Widget{
	Title:     "Server Status",
	MinHeight: 8,
	Fields: func(c *dashboard.Ctx) []panel.Field {
		th, s, state := c.Theme(), c.State().Snap, c.StatusBadge(c.State().Running(c))
		if err := c.Err(); err != nil {
			return []panel.Field{{Label: "Service", Value: th.Red.Render(err.Error())}}
		} else if !c.Ready() {
			return nil
		}
		svc, vault, room, ts := s.Service, s.Settings.Vault, s.Settings.RoomBytes, s.Tailscale
		when := func(is bool, say string) string {
			if is {
				return say
			}
			return ""
		}
		address := func(label, url string, why ...string) panel.Field {
			if no := cmp.Or(why...); no != "" {
				return panel.Field{Label: label, Value: th.Muted.Render(no)}
			}
			return panel.Field{Label: label, Value: th.Cyan.Render(url)}
		}
		off := cmp.Or(when(!svc.Online, "-"), when(svc.Pending.Listen, "pending restart"))
		only := when(!s.Settings.Webapp || svc.Web == "", "  (API only)")
		home := strings.Join(svc.LAN, "  ") + only + when(svc.Firewall.Unknown(), "  (firewall not checked)")

		space, files := address("Disk", "", "unknown"), address("Files", "", "unknown")
		if vault.Ready && room >= 0 {
			full := 100 * float64(vault.UsedBytes()) / float64(max(vault.UsedBytes()+room, 1))
			space = panel.Field{Label: "Disk", Meter: &full, Value: text.Bytes(room) + " free"}
			files = panel.Field{Label: "Files", Value: fmt.Sprintf("%s in %d files", text.Bytes(vault.VaultBytes), vault.FileCount),
				More: []string{text.Bytes(vault.TrashBytes) + " in the trash"}}
		}
		return []panel.Field{
			{Label: "Service", Value: state, More: []string{when(len(c.State().Advice) > 0, th.Amber.Render(fmt.Sprint(len(c.State().Advice), " issue", when(len(c.State().Advice) > 1, "s")))), when(svc.Online, "uptime "+svc.Uptime)}},
			space,
			address("LAN URL", home, off, when(!svc.OnNetwork, "localhost only (listen address)"),
				when(s.Setup.Network.IsWrong() && !svc.Firewall.Unknown(), "blocked by firewall"), when(len(svc.LAN) == 0, "no LAN interface")),
			address("Tailscale URL", ts.Mesh.ServeURL+only, when(svc.Online && ts.Err != "", "unknown"), when(!ts.Enabled, "off"), when(!svc.Online, "-"),
				when(!ts.LoggedIn, "not authenticated"), when(ts.Mesh.ServeURL == "", "no DNS name assigned")),
			address("Local URL", svc.Local, off, when(!s.Settings.Webapp, "web app disabled, API only (VaultDrive)"), when(svc.Web == "", "web app not installed, API only (VaultDrive)")),
			files,
		}
	},
}
