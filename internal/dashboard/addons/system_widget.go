package addons

import (
	"fmt"
	"strconv"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/chart"
	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// CloudVault System: CPU, memory, disk, the storage folder, network, the
// service and uptime.
var systemWidget = dashboard.Widget{
	Title:     "CloudVault System",
	Subtitle:  "cloudvault.service",
	MinHeight: 11,
	Badge:     systemBadge,
	Render:    func(c *dashboard.Ctx, size dashygotui.Size) []string { return systemRows(c, size.Cols, size.Rows > 9) },
}

// systemBadge is ONLINE or OFFLINE, once that is known.
func systemBadge(c *dashboard.Ctx) string {
	th := c.Theme()
	if !c.Ready() {
		return th.Muted.Render(th.G.Bullet + " ...")
	}
	if c.State().Snap.Service.Online {
		return th.Green.Render(th.G.Bullet + " ONLINE")
	}
	return th.Red.Render(th.G.Bullet + " OFFLINE")
}

// systemRows are the panel's rows; extra adds the folder and engine rows.
func systemRows(c *dashboard.Ctx, inner int, extra bool) []string {
	th, s := c.Theme(), c.State().Snap
	h, svc, set := s.Host, s.Service, s.Settings
	mw := chart.MeterWidth(inner)
	sep := th.Border.Render("|")

	daemon := th.Red.Render("Inactive (stopped)")
	if svc.Unit.Active {
		daemon = fmt.Sprintf("%s %s %s", th.White.Render("PID "+strconv.Itoa(svc.Unit.PID)), sep,
			th.Muted.Render("Port ")+th.Green.Render(svc.Listen))
	}
	rows := []string{
		panel.Row(th, "CPU", fmt.Sprintf("%s  %5.1f%%", chart.Meter(th, h.CPUPct, mw), h.CPUPct)),
		panel.Row(th, "RAM", fmt.Sprintf("%s  %5.1f%% %s", chart.Meter(th, h.MemPct, mw), h.MemPct,
			th.Muted.Render(fmt.Sprintf("(%.1fG)", h.MemTotalGB)))),
		panel.Row(th, "Disk", fmt.Sprintf("%s  %5.1f%% %s", chart.Meter(th, set.Disk.Pct, mw), set.Disk.Pct,
			th.Muted.Render(fmt.Sprintf("(%.1fG)", set.Disk.TotalGB)))),
	}
	rows = append(rows, systemStorageRows(c)...)
	rows = append(rows,
		panel.Row(th, "Net", fmt.Sprintf("%s %s   %s %s", th.Green.Render(th.G.Up), text.Rate(h.TxRate),
			th.Cyan.Render(th.G.Down), text.Rate(h.RxRate))),
		panel.Row(th, "Daemon", daemon),
		panel.Row(th, "Uptime", fmt.Sprintf("%s %s %s", th.Muted.Render("System: ")+h.Uptime, sep, th.Muted.Render("App: ")+svc.Uptime)),
	)
	if extra {
		folder := svc.StorageDir
		if folder == "" {
			folder = "default"
		}
		rows = append(rows,
			panel.Row(th, "Folder", th.Muted.Render(text.Fit(folder, max(inner-12, 4)))),
			panel.Row(th, "Engine", fmt.Sprintf("%s %s %s", th.White.Render(strconv.Itoa(h.Goroutines)+" routines"), sep,
				th.Muted.Render(strconv.Itoa(max(h.CloudThreads, 1))+" threads"))))
	}
	return rows
}

// systemStorageRows say what the disk, the vault and the trash hold.
func systemStorageRows(c *dashboard.Ctx) []string {
	th, set := c.Theme(), c.State().Snap.Settings
	sub := func(label string) string { return th.Muted.Render(text.Pad(label, 7)) }
	usedFree := func(used, free int64) string {
		return th.White.Render(text.Bytes(used)) + th.Muted.Render(" used") + " " + th.Border.Render("|") + " " +
			th.Green.Render(text.Bytes(free)) + th.Muted.Render(" free")
	}
	measuring := th.Muted.Render("measuring...")

	system := th.Muted.Render("not readable")
	if set.Disk.Readable {
		system = usedFree(set.Disk.UsedBytes, set.Disk.FreeBytes)
	}
	vault, trash := measuring, measuring
	if v := set.Vault; v.Ready {
		vault = usedFree(v.VaultBytes, set.RoomBytes)
		trash = th.Muted.Render("empty")
		if v.TrashCount > 0 {
			trash = th.White.Render(text.Bytes(v.TrashBytes)) + th.Muted.Render(fmt.Sprintf(" %s %d items", th.G.Dot, v.TrashCount))
		}
	}
	return []string{
		panel.Row(th, "Storage", sub("System")+system),
		panel.Row(th, "", sub("Vault")+vault),
		panel.Row(th, "", sub("Trash")+trash),
	}
}
