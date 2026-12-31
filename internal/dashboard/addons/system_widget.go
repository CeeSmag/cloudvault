package addons

import (
	"fmt"

	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// CloudVault System: the machine, the storage folder and the service. The last
// rows are the first to go on a small terminal.
var systemWidget = dashboard.Widget{
	Title: "CloudVault System", Subtitle: "cloudvault.service",
	Badge: func(c *dashboard.Ctx) string { return c.StatusBadge(c.State().Step(c.State().Snap.Setup.Server)) },
	Fields: func(c *dashboard.Ctx) []panel.Field {
		if !c.Ready() {
			return nil
		}
		th, s := c.Theme(), c.State().Snap
		h, svc, set := s.Host, s.Service, s.Settings
		disk, vault := panel.Field{Label: "Disk", Value: "not readable"}, panel.Field{Label: "Vault", Value: "measuring..."}
		if set.Disk.Readable {
			disk = panel.Field{Label: "Disk", Meter: &set.Disk.Pct, Note: text.Bytes(set.Disk.FreeBytes) + " free"}
		}
		if v := set.Vault; v.Ready && set.RoomBytes >= 0 {
			vault.Value, vault.More = text.Bytes(set.RoomBytes)+" free", []string{text.Bytes(v.VaultBytes) + " used", text.Bytes(v.TrashBytes) + " in the trash"}
		}
		daemon := panel.Field{Label: "Daemon", Value: "Port " + th.Green.Render(svc.Listen)}
		switch {
		case c.State().Stopped():
			daemon.Value = th.Red.Render("Inactive (stopped)")
		case svc.Unit.Active:
			daemon.More = []string{fmt.Sprintf("PID %d", svc.Unit.PID)}
		}
		return []panel.Field{
			{Label: "CPU", Meter: &h.CPUPct},
			{Label: "RAM", Meter: &h.MemPct, Note: fmt.Sprintf("of %.1f GB", h.MemTotalGB)},
			disk, vault,
			{Label: "Net", Value: th.Cyan.Render(th.G.Down) + " " + text.Rate(h.RxRate) + "   " + th.Green.Render(th.G.Up) + " " + text.Rate(h.TxRate)},
			daemon,
			{Label: "Uptime", Value: "App: " + svc.Uptime, More: []string{"System: " + h.Uptime}},
			{Label: "Folder", Value: svc.StorageDir},
		}
	},
}
