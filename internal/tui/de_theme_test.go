package tui

import (
	"strings"
	"testing"
)

func TestColorPalettesDefinition(t *testing.T) {
	palettes := ColorPalettes()
	if len(palettes) != 4 {
		t.Fatalf("expected 4 palettes, got %d", len(palettes))
	}

	expectedIDs := map[string]bool{
		"catppuccin": false,
		"dracula":    false,
		"nord":       false,
		"default":    false,
	}

	for _, p := range palettes {
		if _, ok := expectedIDs[p.ID]; !ok {
			t.Errorf("unexpected palette ID %q", p.ID)
		}
		expectedIDs[p.ID] = true

		if p.Name == "" {
			t.Errorf("palette %q has empty Name", p.ID)
		}
		if p.Vibe == "" {
			t.Errorf("palette %q has empty Vibe", p.ID)
		}
		for field, hex := range map[string]string{
			"Border": p.Border,
			"Cyan":   p.Cyan,
			"Green":  p.Green,
			"Mint":   p.Mint,
			"Amber":  p.Amber,
			"Orange": p.Orange,
			"Red":    p.Red,
			"Muted":  p.Muted,
			"White":  p.White,
			"Track":  p.Track,
		} {
			if !strings.HasPrefix(hex, "#") || len(hex) != 7 {
				t.Errorf("palette %q has invalid hex for %s: %q", p.ID, field, hex)
			}
		}

		// Verify PaletteSwatch renders bracketed blocks
		swatch := PaletteSwatch(p)
		if !strings.Contains(swatch, "[") || !strings.Contains(swatch, "]") {
			t.Errorf("PaletteSwatch(%q) = %q, expected bracketed swatch", p.ID, swatch)
		}
	}

	for id, found := range expectedIDs {
		if !found {
			t.Errorf("palette %q was not found in ColorPalettes()", id)
		}
	}
}

func TestLookupAndApplyColorPalette(t *testing.T) {
	// Reset to default on cleanup
	t.Cleanup(func() {
		ApplyColorPalette("default")
	})

	for _, id := range []string{"catppuccin", "dracula", "nord", "default"} {
		p := LookupColorPalette(id)
		if p.ID != id {
			t.Errorf("LookupColorPalette(%q).ID = %q, want %q", id, p.ID, id)
		}

		ApplyColorPalette(id)
		if currentPalette.ID != id {
			t.Errorf("currentPalette.ID = %q after ApplyColorPalette(%q), want %q", currentPalette.ID, id, id)
		}

		// Verify gradient interpolation does not panic or produce NaN
		lowR, lowG, lowB := btGradientRGB(0.0)
		if lowR != p.GradLow[0] || lowG != p.GradLow[1] || lowB != p.GradLow[2] {
			t.Errorf("gradient at 0.0 = (%d,%d,%d), want low stop (%d,%d,%d)",
				lowR, lowG, lowB, p.GradLow[0], p.GradLow[1], p.GradLow[2])
		}
		peakR, peakG, peakB := btGradientRGB(1.0)
		if peakR != p.GradPeak[0] || peakG != p.GradPeak[1] || peakB != p.GradPeak[2] {
			t.Errorf("gradient at 1.0 = (%d,%d,%d), want peak stop (%d,%d,%d)",
				peakR, peakG, peakB, p.GradPeak[0], p.GradPeak[1], p.GradPeak[2])
		}
		midR, midG, midB := btGradientRGB(0.5)
		if midR != p.GradMid[0] || midG != p.GradMid[1] || midB != p.GradMid[2] {
			t.Errorf("gradient at 0.5 = (%d,%d,%d), want mid stop (%d,%d,%d)",
				midR, midG, midB, p.GradMid[0], p.GradMid[1], p.GradMid[2])
		}
	}
}

func TestModelColorPalette(t *testing.T) {
	m, _ := newBTTest(t, true)
	t.Cleanup(func() {
		m.SetColorPalette("default")
	})

	if got := m.ColorPalette(); got != "default" {
		t.Errorf("initial ColorPalette = %q, want 'default'", got)
	}

	m.SetColorPalette("nord")
	if got := m.ColorPalette(); got != "nord" {
		t.Errorf("after SetColorPalette('nord'), got %q, want 'nord'", got)
	}
}

func TestPaletteRegistryDynamicRegistration(t *testing.T) {
	custom := ColorPalette{
		ID:       "custom-theme",
		Name:     "Custom Test Theme",
		Vibe:     "A custom theme for testing",
		Border:   "#123456",
		Cyan:     "#234567",
		Green:    "#345678",
		Mint:     "#456789",
		Amber:    "#567890",
		Orange:   "#678901",
		Red:      "#789012",
		Muted:    "#890123",
		White:    "#901234",
		Track:    "#012345",
		GradLow:  [3]uint8{10, 20, 30},
		GradMid:  [3]uint8{40, 50, 60},
		GradWarn: [3]uint8{70, 80, 90},
		GradPeak: [3]uint8{100, 110, 120},
	}
	RegisterPalette(custom)
	got := LookupColorPalette("custom-theme")
	if got.ID != "custom-theme" || got.Name != "Custom Test Theme" {
		t.Errorf("LookupColorPalette('custom-theme') = %+v, want %+v", got, custom)
	}

	// Case insensitivity
	gotUpper := LookupColorPalette("CUSTOM-THEME")
	if gotUpper.ID != "custom-theme" {
		t.Errorf("LookupColorPalette('CUSTOM-THEME') = %+v, want ID 'custom-theme'", gotUpper)
	}

	// Fallback to default for non-existent
	fallback := LookupColorPalette("non-existent-palette-xyz")
	if fallback.ID != "default" {
		t.Errorf("LookupColorPalette('non-existent-palette-xyz') = %q, want 'default'", fallback.ID)
	}
}
