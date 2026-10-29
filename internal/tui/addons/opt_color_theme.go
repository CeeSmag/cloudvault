package addons

// [20] Color Theme self-contained add-on:
// Registers popular terminal color palettes (Catppuccin Mocha, Dracula, Nord,
// and CloudVault Teal) into the TUI engine's palette registry, and attaches
// option [20] to section "theme" with an interactive pop-up selector modal.

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

var (
	PaletteCatppuccin = tui.ColorPalette{
		ID:       "catppuccin",
		Name:     "Catppuccin Mocha",
		Vibe:     "Soothing pastel dark aesthetic with soft accents",
		Border:   "#89B4FA",
		Cyan:     "#89DCEB",
		Green:    "#A6E3A1",
		Mint:     "#94E2D5",
		Amber:    "#F9E2AF",
		Orange:   "#FAB387",
		Red:      "#F38BA8",
		Muted:    "#7F849C",
		White:    "#CDD6F4",
		Track:    "#313244",
		GradLow:  [3]uint8{137, 220, 235},
		GradMid:  [3]uint8{166, 227, 161},
		GradWarn: [3]uint8{249, 226, 175},
		GradPeak: [3]uint8{243, 139, 168},
	}

	PaletteDracula = tui.ColorPalette{
		ID:       "dracula",
		Name:     "Dracula",
		Vibe:     "Vibrant high-contrast gothic dark theme",
		Border:   "#BD93F9",
		Cyan:     "#8BE9FD",
		Green:    "#50FA7B",
		Mint:     "#69FF94",
		Amber:    "#F1FA8C",
		Orange:   "#FFB86C",
		Red:      "#FF5555",
		Muted:    "#6272A4",
		White:    "#F8F8F2",
		Track:    "#44475A",
		GradLow:  [3]uint8{139, 233, 253},
		GradMid:  [3]uint8{80, 250, 123},
		GradWarn: [3]uint8{241, 250, 140},
		GradPeak: [3]uint8{255, 85, 85},
	}

	PaletteNord = tui.ColorPalette{
		ID:       "nord",
		Name:     "Nord",
		Vibe:     "Arctic minimalist palette of cool frost blues",
		Border:   "#81A1C1",
		Cyan:     "#88C0D0",
		Green:    "#A3BE8C",
		Mint:     "#8FBCBB",
		Amber:    "#EBCB8B",
		Orange:   "#D08770",
		Red:      "#BF616A",
		Muted:    "#616E88",
		White:    "#ECEFF4",
		Track:    "#3B4252",
		GradLow:  [3]uint8{136, 192, 208},
		GradMid:  [3]uint8{163, 190, 140},
		GradWarn: [3]uint8{235, 203, 139},
		GradPeak: [3]uint8{191, 97, 106},
	}

	PaletteDefault = tui.ColorPalette{
		ID:       "default",
		Name:     "CloudVault Teal",
		Vibe:     "Classic electric cyan frame with Tailwind accents",
		Border:   "#00B4D8",
		Cyan:     "#38BDF8",
		Green:    "#22C55E",
		Mint:     "#4ADE80",
		Amber:    "#FBBF24",
		Orange:   "#F97316",
		Red:      "#EF4444",
		Muted:    "#94A3B8",
		White:    "#F8FAFC",
		Track:    "#334155",
		GradLow:  [3]uint8{56, 189, 248},
		GradMid:  [3]uint8{34, 197, 94},
		GradWarn: [3]uint8{245, 158, 11},
		GradPeak: [3]uint8{239, 68, 68},
	}
)

func init() {
	// Register popular terminal palettes with the TUI engine
	tui.RegisterPalette(
		PaletteCatppuccin,
		PaletteDracula,
		PaletteNord,
		PaletteDefault,
	)

	// Register option [20] Color Theme in section "theme"
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterAddon("theme", tui.NewItem(20, "Color Theme", ColorThemeBadge, OpenColorTheme))
	})
}

// ColorThemeBadge shows the active color palette name on the Theme page.
func ColorThemeBadge(m *tui.Model) string {
	paletteID := m.ColorPalette()
	p := tui.LookupColorPalette(paletteID)
	return tui.StWhite.Render("[" + p.Name + "]")
}

// ColorThemeModal is the pop-up modal for [20] Color Theme:
// lets the user select from popular terminal color palettes (Catppuccin Mocha, Dracula, Nord, CloudVault Teal).
type ColorThemeModal struct {
	Cursor int // index into tui.ColorPalettes()
}

func (c *ColorThemeModal) Kind() tui.ModalKind { return tui.ModalColorTheme }

// OpenColorTheme opens the [20] Color Theme pop-up modal.
func OpenColorTheme(m *tui.Model) tea.Cmd {
	palettes := tui.ColorPalettes()
	cur := 0
	activeID := m.ColorPalette()
	for i, p := range palettes {
		if p.ID == activeID {
			cur = i
			break
		}
	}
	m.OpenModal(&ColorThemeModal{Cursor: cur})
	return nil
}

// HandleKey handles keyboard selection in the Color Theme modal.
func (c *ColorThemeModal) HandleKey(m *tui.Model, msg tea.KeyPressMsg) tea.Cmd {
	key := tui.KeyName(msg)
	palettes := tui.ColorPalettes()
	n := len(palettes)
	if n == 0 {
		m.CloseModal()
		return nil
	}

	applyChoice := func(idx int) tea.Cmd {
		idx = min(max(idx, 0), n-1)
		chosen := palettes[idx]
		m.CloseModal()
		m.SetColorPalette(chosen.ID)
		return m.Set(tui.SetColorPalette, chosen.ID)
	}

	switch key {
	case "up", "k", "shift+tab":
		c.Cursor = (c.Cursor - 1 + n) % n
	case "down", "j", "tab":
		c.Cursor = (c.Cursor + 1) % n
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		idx := int(key[0] - '1')
		if idx >= 0 && idx < n {
			return applyChoice(idx)
		}
	case "enter", "space":
		return applyChoice(c.Cursor)
	case "esc", "q":
		m.CloseModal()
	}
	return nil
}

// Render renders the Color Theme pop-up with color swatches and vibe descriptions.
func (c *ColorThemeModal) Render(m *tui.Model, cols, rows int) []string {
	w := tui.ModalWidth(cols, 74)
	inner := max(w-4, 1)

	palettes := tui.ColorPalettes()
	activeID := m.ColorPalette()
	activePalette := tui.LookupColorPalette(activeID)

	topBadge := tui.StGreen.Render(activePalette.Name)
	body := tui.Wrap("Choose a terminal color palette for the dashboard (updates immediately):", inner)
	body = append(body, "")

	for i, p := range palettes {
		swatch := tui.PaletteSwatch(p)
		badge := swatch
		if p.ID == activeID {
			badge += " " + tui.StGreen.Render("[Active]")
		}
		body = append(body, tui.ChoiceRows(i+1, p.Name, badge, p.Vibe, inner, i == c.Cursor)...)
		if i < len(palettes)-1 {
			body = append(body, "")
		}
	}

	body = append(body, "", tui.Trunc(tui.StMuted.Render("↑↓")+" Move    "+tui.StMuted.Render("1-4/Enter")+" Apply Theme    "+tui.StMuted.Render("Esc")+" Cancel", inner))
	return tui.ClipHeight(tui.Popup("Color Theme & Palette", topBadge, w, body), rows)
}
