package addons

import (
	"fmt"
	"strconv"

	"cloudvault/internal/tui"
)

func init() {
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterSectionBuilder("cv_system", BuildCVSystemSection)
	})
}

// BuildCVSystemSection builds the CloudVault System live telemetry panel.
func BuildCVSystemSection(m *tui.Model) tui.Section {
	return tui.NewCustomSection(
		"cv_system",
		"CloudVault System",
		CVBadge(m),
		"cloudvault.service",
		tui.StatusPanelH,
		renderCVSystem,
	)
}

// CVBadge returns the service's state badge (ONLINE/OFFLINE).
func CVBadge(m *tui.Model) string {
	if m == nil {
		return tui.StRed.Render("● OFFLINE")
	}
	if m.Snap().CVOnline {
		return tui.StGreen.Render("● ONLINE")
	}
	return tui.StRed.Render("● OFFLINE")
}

// CVMonitorFallback renders a compact CloudVault system panel when screen height is too small for normal sections.
func CVMonitorFallback(m *tui.Model, cols, body int) []string {
	lines := cvLines(m, cols-4, 0)
	sh := min(body, len(lines)+2)
	return tui.Panel("CloudVault System", CVBadge(m), "cloudvault.service", cols, sh, lines)
}

func renderCVSystem(m *tui.Model, innerW, innerH int) []string {
	if m == nil {
		return nil
	}
	extra := max(innerH+2-tui.StatusPanelH, 0)
	return cvLines(m, innerW, extra)
}

func cvLines(m *tui.Model, inner, extra int) []string {
	s := m.Snap()
	mw := tui.MeterWidth(inner)
	mem := s.Met
	daemon := tui.StRed.Render("Inactive (stopped)")
	if s.Sys.Active {
		daemon = fmt.Sprintf("%s %s %s", tui.StWhite.Render("PID "+strconv.Itoa(s.Sys.PID)),
			tui.StBorder.Render("│"), tui.StMuted.Render("Port ")+tui.StGreen.Render(m.Cfg().ListenAddr))
	}
	rows := []string{
		tui.Row("CPU", fmt.Sprintf("%s  %5.1f%%", tui.Meter(s.CPUPct, mw), s.CPUPct)),
		tui.Row("RAM", fmt.Sprintf("%s  %5.1f%% %s", tui.Meter(mem.MemPct, mw), mem.MemPct,
			tui.StMuted.Render(fmt.Sprintf("(%.1fG)", mem.MemTotalGB)))),
		tui.Row("Disk", fmt.Sprintf("%s  %5.1f%% %s", tui.Meter(s.Storage.Pct, mw), s.Storage.Pct,
			tui.StMuted.Render(fmt.Sprintf("(%.1fG)", s.Storage.TotalGB)))),
	}
	rows = append(rows, storageRows(m)...)
	rows = append(rows,
		tui.Row("Net", fmt.Sprintf("%s %s   %s %s", tui.StGreen.Render("▲"), tui.Rate(s.TxRate),
			tui.StCyan.Render("▼"), tui.Rate(s.RxRate))),
		tui.Row("Daemon", daemon),
		tui.Row("Uptime", fmt.Sprintf("%s %s %s", tui.StMuted.Render("System: ")+s.Uptime,
			tui.StBorder.Render("│"), tui.StMuted.Render("App: ")+s.CVUptime)))
	if extra >= 2 {
		folder := s.Storage.Path
		if folder == "" {
			folder = "default"
		}
		rows = append(rows, tui.Row("Folder", tui.StMuted.Render(tui.Fit(folder, max(inner-tui.LabelW-1, 4)))))
		engine := fmt.Sprintf("%s %s %s",
			tui.StWhite.Render(strconv.Itoa(mem.Goroutines)+" routines"),
			tui.StBorder.Render("│"),
			tui.StMuted.Render(strconv.Itoa(max(mem.CloudThreads, 1))+" threads"))
		rows = append(rows, tui.Row("Engine", engine))
	}
	return rows
}

const storageSubW = 7

func storageRows(m *tui.Model) []string {
	s := m.Snap()
	sub := func(label string) string { return tui.StMuted.Render(tui.Pad(label, storageSubW)) }
	usedFree := func(used, free int64) string {
		return tui.StWhite.Render(tui.Bytes(used)) + tui.StMuted.Render(" used") + " " + tui.StBorder.Render("│") + " " +
			tui.StGreen.Render(tui.Bytes(free)) + tui.StMuted.Render(" free")
	}

	system := tui.StMuted.Render("not readable")
	if s.Storage.TotalGB > 0 {
		system = usedFree(s.Storage.UsedBytes, s.Storage.FreeBytes)
	}
	vault := tui.StMuted.Render("measuring…")
	if s.Vault.Ready {
		vault = usedFree(s.Vault.VaultBytes, m.StorageRoom())
	}
	trash := tui.StMuted.Render("measuring…")
	switch {
	case s.Vault.Ready && s.Vault.TrashCount == 0:
		trash = tui.StMuted.Render("empty")
	case s.Vault.Ready:
		trash = tui.StWhite.Render(tui.Bytes(s.Vault.TrashBytes)) + tui.StMuted.Render(fmt.Sprintf(" · %d items", s.Vault.TrashCount))
	}
	return []string{
		tui.Row("Storage", sub("System")+system),
		tui.Row("", sub("Vault")+vault),
		tui.Row("", sub("Trash")+trash),
	}
}
