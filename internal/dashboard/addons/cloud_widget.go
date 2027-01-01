package addons

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// Your Cloud: whether it runs, how much room is left, and where it is reached.
// An address is shown only when it works; otherwise the line says why there is none.
var cloudWidget = dashboard.Widget{
	Title:     "Your Cloud",
	MinHeight: 8,
	Fields: func(c *dashboard.Ctx) []panel.Field {
		th, s, state := c.Theme(), c.State().Snap, c.StatusBadge(c.State().Running(c))
		if err := c.Err(); err != nil {
			return []panel.Field{{Label: "State", Value: th.Red.Render(err.Error())}}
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
		off := cmp.Or(when(!svc.Online, "-"), when(svc.Pending.Listen, "after the restart"))
		only := when(!s.Settings.Webapp || svc.Web == "", "  (VaultDrive only)")
		home := strings.Join(svc.LAN, "  ") + only + when(svc.Firewall.Unknown(), "  (firewall not checked)")

		space, files := address("Room", "", "not known"), address("Files", "", "not known")
		if vault.Ready && room >= 0 {
			full := 100 * float64(vault.UsedBytes()) / float64(max(vault.UsedBytes()+room, 1))
			space = panel.Field{Label: "Room", Meter: &full, Value: text.Bytes(room) + " left"}
			files = panel.Field{Label: "Files", Value: fmt.Sprintf("%s in %d files", text.Bytes(vault.VaultBytes), vault.FileCount),
				More: []string{text.Bytes(vault.TrashBytes) + " in the trash"}}
		}
		return []panel.Field{
			{Label: "State", Value: state, More: []string{when(len(c.State().Advice) > 0, th.Amber.Render(fmt.Sprint(len(c.State().Advice), " to do"))), when(svc.Online, "for "+svc.Uptime)}},
			space,
			address("At home", home, off, when(!svc.OnNetwork, "only this computer, as you chose"),
				when(s.Setup.Network.IsWrong() && !svc.Firewall.Unknown(), "closed by the firewall"), when(len(svc.LAN) == 0, "this computer is in no home network")),
			address("Away", ts.Mesh.ServeURL+only, when(svc.Online && ts.Err != "", "not known"), when(!ts.Enabled, "off"), when(!svc.Online, "-"),
				when(!ts.LoggedIn, "not logged in"), when(ts.Mesh.ServeURL == "", "no address yet")),
			address("This PC", svc.Local, off, when(!s.Settings.Webapp, "browsers are switched off, VaultDrive works"), when(svc.Web == "", "the web app is not installed, VaultDrive works")),
			files,
		}
	},
}
