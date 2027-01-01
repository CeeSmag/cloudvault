package addons

import (
	"fmt"

	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// System: the host, the storage directory and the service. The last
// rows are the first to go on a small terminal.
var systemWidget = dashboard.Widget{
	Title: "System",
	Badge: func(c *dashboard.Ctx) string { return c.StatusBadge(c.State().Running(c)) },
	Fields: func(c *dashboard.Ctx) []panel.Field {
		if !c.Ready() {
			return nil
		}
		th, s := c.Theme(), c.State().Snap
		h, svc, set := s.Host, s.Service, s.Settings
		disk, vault := panel.Field{Label: "Disk", Value: "not readable"}, panel.Field{Label: "Storage", Value: "unknown"}
		if set.Disk.Readable {
			disk = panel.Field{Label: "Disk", Meter: &set.Disk.Pct, Note: text.Bytes(set.Disk.FreeBytes) + " free"}
		}
		if v := set.Vault; v.Ready && set.RoomBytes >= 0 {
			vault.Value, vault.More = text.Bytes(set.RoomBytes)+" free", []string{text.Bytes(v.VaultBytes) + " used", text.Bytes(v.TrashBytes) + " in the trash"}
		}
		daemon := panel.Field{Label: "Service", Value: "Port " + th.Green.Render(svc.Listen)}
		switch {
		case c.State().Stopped():
			daemon.Value = th.Red.Render("stopped")
		case svc.Unit.Active:
			daemon.More = []string{fmt.Sprintf("PID %d", svc.Unit.PID)}
		}
		return []panel.Field{
			{Label: "CPU", Meter: &h.CPUPct},
			{Label: "RAM", Meter: &h.MemPct, Note: fmt.Sprintf("of %.1f GB", h.MemTotalGB)},
			disk, vault,
			{Label: "Network", Value: th.Cyan.Render(th.G.Down) + " " + text.Rate(h.RxRate) + "   " + th.Green.Render(th.G.Up) + " " + text.Rate(h.TxRate)},
			daemon,
			{Label: "Uptime", Value: svc.Uptime, More: []string{"host " + h.Uptime}},
			{Label: "Directory", Value: svc.StorageDir},
		}
	},
}
