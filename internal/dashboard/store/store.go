// Package store adapts CloudVault's JSON config file to dashygotui's Store
// interface so dashboard preferences (theme, spacing, refresh rate, trash
// retention) live atomically alongside the rest of CloudVault's settings.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"cloudvault/internal/config"
)

// Keys Store understands. The dashygotui.* and stdaddons.* keys are owned by
// the dashboard library; cloudvault.* keys map onto settings edited via the
// library's ready-made setting rows.
const (
	KeySpacing   = "dashygotui.spacing"
	KeyPalette   = "dashygotui.palette"
	KeyInterval  = "dashygotui.interval_ms"
	KeyGlyphs    = "dashygotui.glyphs"
	KeyBG        = "dashygotui.background"
	KeyBGBefore  = "stdaddons.transparency.previous"
	KeyTrashDays = "cloudvault.trash_days"
)

var allowedModes = map[string][]string{
	KeyGlyphs:   {"auto", "unicode", "tty"},
	KeyBG:       {"terminal", "paint", "off"},
	KeyBGBefore: {"terminal", "paint", "off"},
}

// ErrNotStored is returned when the dashboard tries to save a key that
// CloudVault's config file does not persist.
var ErrNotStored = errors.New("this setting is not kept in the CloudVault config")

// spacing mirrors the field names of dashygotui's spacing struct so values
// round-trip through JSON without importing the TUI library.
type spacing struct {
	TerminalPage  int
	PageSection   int
	Section       int
	SectionOption int
}

// Store persists dashboard settings in CloudVault's config file using atomic
// read-modify-write updates so concurrent writes are never lost.
type Store struct{}

// Get loads the value stored under key into dst (a pointer). It reports
// whether the key was present; a missing key leaves dst untouched.
func (Store) Get(key string, dst any) (bool, error) {
	cfg := config.LoadConfig()
	v, ok := valueFromConfig(cfg, key)
	if !ok {
		return false, nil
	}
	if err := convert(v, dst); err != nil {
		return false, fmt.Errorf("reading %s: %w", key, err)
	}
	return true, nil
}

// Set validates v and persists it atomically under key using config.Update.
func (Store) Set(key string, v any) error {
	mut, err := mutationFor(key, v)
	if err != nil {
		return err
	}
	if err := config.Update(mut); err != nil {
		return fmt.Errorf("saving the settings: %w", err)
	}
	return nil
}

func valueFromConfig(cfg *config.Config, key string) (any, bool) {
	switch key {
	case KeySpacing:
		if cfg.TerminalPageGap == nil && cfg.PageSectionGap == nil && cfg.SectionGap == nil && cfg.SectionOptionGap == nil {
			return nil, false
		}
		return spacing{
			TerminalPage:  cfg.EffectiveTerminalPageGap(),
			PageSection:   cfg.EffectivePageSectionGap(),
			Section:       cfg.EffectiveSectionGap(),
			SectionOption: cfg.EffectiveSectionOptionGap(),
		}, true
	case KeyPalette:
		if cfg.ColorPalette == "" {
			return nil, false
		}
		return config.NormalizeColorPalette(cfg.ColorPalette), true
	case KeyInterval:
		if cfg.DashboardIntervalMS <= 0 {
			return nil, false
		}
		return cfg.DashboardIntervalMS, true
	case KeyTrashDays:
		if cfg.TrashTTLDays <= 0 {
			return nil, false
		}
		return cfg.TrashTTLDays, true
	case KeyGlyphs, KeyBG, KeyBGBefore:
		mode := *modeField(cfg, key)
		if mode == "" {
			return nil, false
		}
		return mode, true
	default:
		return nil, false
	}
}

func mutationFor(key string, v any) (func(*config.Config), error) {
	switch key {
	case KeySpacing:
		var sp spacing
		if err := convert(v, &sp); err != nil {
			return nil, fmt.Errorf("reading the spacing: %w", err)
		}
		return func(cfg *config.Config) {
			cfg.TerminalPageGap = config.IntPtr(config.NormalizeTerminalPageGap(sp.TerminalPage))
			cfg.PageSectionGap = config.IntPtr(config.NormalizePageSectionGap(sp.PageSection))
			cfg.SectionGap = config.IntPtr(config.NormalizeSectionGap(sp.Section))
			cfg.SectionOptionGap = config.IntPtr(config.NormalizeSectionOptionGap(sp.SectionOption))
		}, nil
	case KeyPalette:
		var id string
		if err := convert(v, &id); err != nil {
			return nil, fmt.Errorf("reading the colour theme: %w", err)
		}
		norm := config.NormalizeColorPalette(id)
		return func(cfg *config.Config) { cfg.ColorPalette = norm }, nil
	case KeyInterval:
		var ms int
		if err := convert(v, &ms); err != nil || ms <= 0 {
			return nil, fmt.Errorf("reading the refresh interval: %v is not a positive number of milliseconds", v)
		}
		return func(cfg *config.Config) { cfg.DashboardIntervalMS = ms }, nil
	case KeyTrashDays:
		var days int
		if err := convert(v, &days); err != nil || days <= 0 {
			return nil, fmt.Errorf("reading the trash retention: %v is not a positive number of days", v)
		}
		return func(cfg *config.Config) { cfg.TrashTTLDays = days }, nil
	case KeyGlyphs, KeyBG, KeyBGBefore:
		var mode string
		if err := convert(v, &mode); err != nil || !slices.Contains(allowedModes[key], mode) {
			return nil, fmt.Errorf("reading %s: %v is not one of %v", key, v, allowedModes[key])
		}
		return func(cfg *config.Config) { *modeField(cfg, key) = mode }, nil
	default:
		return nil, fmt.Errorf("%s: %w", key, ErrNotStored)
	}
}

func modeField(cfg *config.Config, key string) *string {
	switch key {
	case KeyGlyphs:
		return &cfg.DashboardGlyphs
	case KeyBG:
		return &cfg.DashboardBackground
	default:
		return &cfg.DashboardBackgroundBeforeTransparent
	}
}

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
