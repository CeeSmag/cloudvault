package addons

// Settings add-ons (Page 2, bottom-right section):
// [10] Storage Limits, [11] Keep Deleted Files, [13] Video Transcoding,
// [14] Junk File Filter, [18] Upload Workers, [17] Reset All Settings,
// [99] Uninstall CloudVault.

import (
	"fmt"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

// BuildSettingsSection constructs the Settings section on Page 2.
func BuildSettingsSection(_ *tui.Model) tui.Section {
	items := SettingsOptions()
	return tui.NewSection(
		"settings",
		"Settings",
		tui.CountBadge(len(items), "options"),
		"↵ open • ←→ switch panel • [99] uninstall",
		true,
		items...,
	)
}

// SettingsOptions returns the options in the Settings section.
func SettingsOptions() []tui.Item {
	return []tui.Item{
		tui.NewItem(10, "Storage Limits", func(m *tui.Model) string {
			return m.WithNotApplied(StorageBadge(m), tui.SetStorageLimit, tui.SetDiskReserve)
		}, OpenStorageSettings),
		tui.NewItem(11, "Keep Deleted Files", TrashRetentionBadge, OpenTrashEdit),
		tui.NewItem(13, "Video Transcoding", func(m *tui.Model) string {
			return m.WithNotApplied(HwAccelBadge(m), tui.SetHardwareAccel)
		}, OpenHwAccel),
		tui.NewItem(14, "Junk File Filter", func(m *tui.Model) string {
			return m.WithNotApplied(JunkBadge(m), tui.SetIgnoreJunk)
		}, OpenJunkFilter),
		tui.NewItem(18, "Upload Workers", func(m *tui.Model) string {
			return m.WithNotApplied(UploadWorkersBadge(m), tui.SetUploadWorkers)
		}, OpenUploadWorkers),
		tui.NewItem(17, "Reset All Settings", func(*tui.Model) string {
			return tui.StAmber.Render("[Caution]")
		}, OpenResetAll),
		tui.NewItem(99, "Uninstall CloudVault", func(*tui.Model) string {
			return tui.StRed.Render("[Danger]")
		}, OpenUninstall),
	}
}

// TrashRetentionBadge is how long deleted files are kept ([11]).
func TrashRetentionBadge(m *tui.Model) string {
	return tui.StWhite.Render(fmt.Sprintf("[%d days]", m.Cfg().TrashTTLDays))
}

// OpenTrashEdit asks how long deleted files are kept ([11]).
func OpenTrashEdit(m *tui.Model) tea.Cmd {
	return OpenEdit(m, &EditModal{
		Key:     tui.SetTrashTTL,
		Title:   "Keep Deleted Files (days)",
		Current: strconv.Itoa(m.Cfg().TrashTTLDays),
		Help:    "Deleted files stay in the trash this many days, then they are removed for good.",
	})
}
