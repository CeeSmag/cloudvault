package addons

// [19] Section Gap self-contained add-on: registers the universal Theme &
// Spacing section builder (internal/tui/addons/universal).

import (
	"cloudvault/internal/tui"
	"cloudvault/internal/tui/addons/universal"
)

func init() {
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterSectionBuilder("theme", BuildThemeSection)
	})
}

type (
	SectionGapModal = universal.SectionGapModal
	ColorThemeModal = universal.ColorThemeModal
)

var (
	BuildThemeSection = universal.BuildThemeSection
	ThemeOptions      = universal.ThemeOptions
	SectionGapBadge   = universal.SectionGapBadge
	OpenSectionGap    = universal.OpenSectionGap
	ColorThemeBadge   = universal.ColorThemeBadge
	OpenColorTheme    = universal.OpenColorTheme
)
