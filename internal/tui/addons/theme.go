package addons

// Re-exports the universal Theme & Spacing add-on (internal/tui/addons/universal).

import "cloudvault/internal/tui/addons/universal"

type SectionGapModal = universal.SectionGapModal

var (
	BuildThemeSection = universal.BuildThemeSection
	ThemeOptions      = universal.ThemeOptions
	SectionGapBadge   = universal.SectionGapBadge
	OpenSectionGap    = universal.OpenSectionGap
)
