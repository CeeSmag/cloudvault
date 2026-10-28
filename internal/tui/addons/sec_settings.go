package addons

// Settings section ("settings") and [11] Keep Deleted Files add-on.
// Other Settings options ([10] Storage Limits, [13] Video Transcoding,
// [14] Junk File Filter, [18] Upload Workers, [17] Reset All Settings, and
// [99] Uninstall CloudVault) are registered from their own self-contained files
// (storage.go, transcode.go, junk.go, workers.go, danger.go).

import (
	"fmt"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

func init() {
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterSectionBuilder("settings", BuildSettingsSection)
	})
}

// BuildSettingsSection constructs the Settings section on Page 2.
func BuildSettingsSection(_ *tui.Model) tui.Section {
	items := SettingsOptions()
	sec := tui.NewSection(
		"settings",
		"Settings",
		tui.CountBadge(len(items), "options"),
		"↵ open • ←→ switch panel • [99] uninstall",
		true,
		items...,
	)
	sec.SetItemWord("option", "options")
	return sec
}

// SettingsOptions returns the core options defined in settings.go.
func SettingsOptions() []tui.Item {
	return []tui.Item{
		tui.NewItem(11, "Keep Deleted Files", TrashRetentionBadge, OpenTrashEdit),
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
