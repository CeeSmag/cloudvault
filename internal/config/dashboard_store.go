package config

// The terminal dashboard keeps its own settings (theme, spacing, refresh
// rate) through a key-value store. DashboardStore is that store over this
// config file, so those settings live with every other CloudVault setting.

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// Keys DashboardStore understands. The dashygotui.* and stdaddons.* keys are
// the dashboard library's own (its theme, spacing, refresh rate, display and
// background rows); cloudvault.* keys are settings the dashboard edits with
// the library's ready-made setting rows.
const (
	DashboardKeySpacing   = "dashygotui.spacing"
	DashboardKeyPalette   = "dashygotui.palette"
	DashboardKeyInterval  = "dashygotui.interval_ms"
	DashboardKeyGlyphs    = "dashygotui.glyphs"
	DashboardKeyBG        = "dashygotui.background"
	DashboardKeyBGBefore  = "stdaddons.transparency.previous"
	DashboardKeyTrashDays = "cloudvault.trash_days"
)

// dashboardModes are the values the dashboard saves for its display and
// background modes; anything else is refused rather than saved.
var dashboardModes = map[string][]string{
	DashboardKeyGlyphs:   {"auto", "unicode", "tty"},
	DashboardKeyBG:       {"terminal", "paint", "off"},
	DashboardKeyBGBefore: {"terminal", "paint", "off"},
}

// ErrNotStored is returned when the dashboard tries to save a setting this
// config file has no place for.
var ErrNotStored = errors.New("this setting is not kept in the CloudVault config")

// dashboardSpacing has the field names of the dashboard library's spacing
// value, so it round-trips through JSON without importing the library.
type dashboardSpacing struct {
	TerminalPage  int
	PageSection   int
	Section       int
	SectionOption int
}

// DashboardStore keeps the terminal dashboard's settings in the config file.
// Every call reads the file afresh and Set saves it at once, so a change made
// elsewhere (the web app, another dashboard) is never overwritten with an old
// copy. Its zero value is ready to use.
type DashboardStore struct{}

// Get loads the value stored under key into dst, a pointer. It reports
// whether the key was present; a missing key leaves dst untouched.
func (DashboardStore) Get(key string, dst any) (bool, error) {
	cfg := LoadConfig()
	var v any
	switch key {
	case DashboardKeySpacing:
		if cfg.TerminalPageGap == nil && cfg.PageSectionGap == nil && cfg.SectionGap == nil && cfg.SectionOptionGap == nil {
			return false, nil
		}
		v = dashboardSpacing{
			TerminalPage:  cfg.EffectiveTerminalPageGap(),
			PageSection:   cfg.EffectivePageSectionGap(),
			Section:       cfg.EffectiveSectionGap(),
			SectionOption: cfg.EffectiveSectionOptionGap(),
		}
	case DashboardKeyPalette:
		if cfg.ColorPalette == "" {
			return false, nil
		}
		v = NormalizeColorPalette(cfg.ColorPalette)
	case DashboardKeyInterval:
		if cfg.DashboardIntervalMS <= 0 {
			return false, nil
		}
		v = cfg.DashboardIntervalMS
	case DashboardKeyTrashDays:
		if cfg.TrashTTLDays <= 0 {
			return false, nil
		}
		v = cfg.TrashTTLDays
	case DashboardKeyGlyphs, DashboardKeyBG, DashboardKeyBGBefore:
		mode := *dashboardMode(cfg, key)
		if mode == "" {
			return false, nil
		}
		v = mode
	default:
		return false, nil
	}
	data, err := json.Marshal(v)
	if err != nil {
		return false, fmt.Errorf("encoding %s: %w", key, err)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return false, fmt.Errorf("reading %s: %w", key, err)
	}
	return true, nil
}

// Set stores v under key and saves the config file.
func (DashboardStore) Set(key string, v any) error {
	cfg := LoadConfig()
	switch key {
	case DashboardKeySpacing:
		var sp dashboardSpacing
		if err := convert(v, &sp); err != nil {
			return fmt.Errorf("reading the spacing: %w", err)
		}
		cfg.TerminalPageGap = IntPtr(NormalizeTerminalPageGap(sp.TerminalPage))
		cfg.PageSectionGap = IntPtr(NormalizePageSectionGap(sp.PageSection))
		cfg.SectionGap = IntPtr(NormalizeSectionGap(sp.Section))
		cfg.SectionOptionGap = IntPtr(NormalizeSectionOptionGap(sp.SectionOption))
	case DashboardKeyPalette:
		var id string
		if err := convert(v, &id); err != nil {
			return fmt.Errorf("reading the colour theme: %w", err)
		}
		cfg.ColorPalette = NormalizeColorPalette(id)
	case DashboardKeyInterval:
		var ms int
		if err := convert(v, &ms); err != nil || ms <= 0 {
			return fmt.Errorf("reading the refresh interval: %v is not a positive number of milliseconds", v)
		}
		cfg.DashboardIntervalMS = ms
	case DashboardKeyTrashDays:
		var days int
		if err := convert(v, &days); err != nil || days <= 0 {
			return fmt.Errorf("reading the trash retention: %v is not a positive number of days", v)
		}
		cfg.TrashTTLDays = days
	case DashboardKeyGlyphs, DashboardKeyBG, DashboardKeyBGBefore:
		var mode string
		if err := convert(v, &mode); err != nil || !slices.Contains(dashboardModes[key], mode) {
			return fmt.Errorf("reading %s: %v is not one of %v", key, v, dashboardModes[key])
		}
		*dashboardMode(cfg, key) = mode
	default:
		return fmt.Errorf("%s: %w", key, ErrNotStored)
	}
	if err := SaveConfig(cfg); err != nil {
		return fmt.Errorf("saving the settings: %w", err)
	}
	return nil
}

// dashboardMode is the config field that keeps a display or background mode.
func dashboardMode(cfg *Config, key string) *string {
	switch key {
	case DashboardKeyGlyphs:
		return &cfg.DashboardGlyphs
	case DashboardKeyBG:
		return &cfg.DashboardBackground
	}
	return &cfg.DashboardBackgroundBeforeTransparent
}

// convert copies v into dst through JSON, the way the dashboard's own stores
// round-trip values.
func convert(v, dst any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encoding the value: %w", err)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("decoding the value: %w", err)
	}
	return nil
}
