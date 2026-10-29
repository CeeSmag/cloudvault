package tui

// Palette and lipgloss styles for the Bubble Tea dashboard.
//
// Supports dynamic theme switching between popular terminal color palettes:
// CloudVault Teal (default), Catppuccin Mocha, Dracula, and Nord.
// Bubble Tea downsamples them for terminals that cannot do truecolor.

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
)

// btColorPalette defines the hex colors and gradient stops for a theme.
type btColorPalette struct {
	ID       string
	Name     string
	Vibe     string
	Border   string
	Cyan     string
	Green    string
	Mint     string
	Amber    string
	Orange   string
	Red      string
	Muted    string
	White    string
	Track    string
	GradLow  [3]uint8
	GradMid  [3]uint8
	GradWarn [3]uint8
	GradPeak [3]uint8
}

const (
	hexCyan  = "#38BDF8"
	hexWhite = "#F8FAFC"
)

var (
	btPaletteDefault = btColorPalette{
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

	btPaletteCatppuccin = btColorPalette{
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

	btPaletteDracula = btColorPalette{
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

	btPaletteNord = btColorPalette{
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

	btAllPalettes = []btColorPalette{
		btPaletteCatppuccin,
		btPaletteDracula,
		btPaletteNord,
		btPaletteDefault,
	}

	currentPalette = btPaletteDefault

	stBorder = lipgloss.NewStyle().Foreground(lipgloss.Color(btPaletteDefault.Border))
	stTitle  = lipgloss.NewStyle().Foreground(lipgloss.Color(btPaletteDefault.Cyan)).Bold(true)
	stCyan   = lipgloss.NewStyle().Foreground(lipgloss.Color(btPaletteDefault.Cyan))
	stKey    = lipgloss.NewStyle().Foreground(lipgloss.Color(btPaletteDefault.Cyan)).Bold(true)
	stGreen  = lipgloss.NewStyle().Foreground(lipgloss.Color(btPaletteDefault.Green)).Bold(true)
	stMint   = lipgloss.NewStyle().Foreground(lipgloss.Color(btPaletteDefault.Mint))
	stAmber  = lipgloss.NewStyle().Foreground(lipgloss.Color(btPaletteDefault.Amber))
	stOrange = lipgloss.NewStyle().Foreground(lipgloss.Color(btPaletteDefault.Orange))
	stRed    = lipgloss.NewStyle().Foreground(lipgloss.Color(btPaletteDefault.Red)).Bold(true)
	stMuted  = lipgloss.NewStyle().Foreground(lipgloss.Color(btPaletteDefault.Muted))
	stWhite  = lipgloss.NewStyle().Foreground(lipgloss.Color(btPaletteDefault.White)).Bold(true)
	stTrack  = lipgloss.NewStyle().Foreground(lipgloss.Color(btPaletteDefault.Track))
	stCursor = lipgloss.NewStyle().Foreground(lipgloss.Color(btPaletteDefault.White)).Bold(true)
)

func btLookupPalette(id string) btColorPalette {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "catppuccin", "mocha", "catppuccin-mocha":
		return btPaletteCatppuccin
	case "dracula":
		return btPaletteDracula
	case "nord":
		return btPaletteNord
	default:
		return btPaletteDefault
	}
}

// btApplyPalette reconfigures the active Lipgloss styles and gradient stops.
func btApplyPalette(p btColorPalette) {
	currentPalette = p

	stBorder = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Border))
	stTitle = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Cyan)).Bold(true)
	stCyan = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Cyan))
	stKey = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Cyan)).Bold(true)
	stGreen = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Green)).Bold(true)
	stMint = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Mint))
	stAmber = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Amber))
	stOrange = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Orange))
	stRed = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Red)).Bold(true)
	stMuted = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Muted))
	stWhite = lipgloss.NewStyle().Foreground(lipgloss.Color(p.White)).Bold(true)
	stTrack = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Track))
	stCursor = lipgloss.NewStyle().Foreground(lipgloss.Color(p.White)).Bold(true)

	// Keep exported styles synchronized
	StBorder = stBorder
	StTitle = stTitle
	StCyan = stCyan
	StKey = stKey
	StGreen = stGreen
	StMint = stMint
	StAmber = stAmber
	StOrange = stOrange
	StRed = stRed
	StMuted = stMuted
	StWhite = stWhite
	StTrack = stTrack
	StCursor = stCursor
}

// btGradientRGB maps 0..1 onto the meter and graph ramp according to the active palette.
func btGradientRGB(v float64) (uint8, uint8, uint8) {
	p := currentPalette
	switch {
	case v <= 0:
		return p.GradLow[0], p.GradLow[1], p.GradLow[2]
	case v >= 1:
		return p.GradPeak[0], p.GradPeak[1], p.GradPeak[2]
	case v < 0.5:
		return lerpRGB(p.GradLow[0], p.GradLow[1], p.GradLow[2], p.GradMid[0], p.GradMid[1], p.GradMid[2], v/0.5)
	case v < 0.8:
		return lerpRGB(p.GradMid[0], p.GradMid[1], p.GradMid[2], p.GradWarn[0], p.GradWarn[1], p.GradWarn[2], (v-0.5)/0.3)
	default:
		return lerpRGB(p.GradWarn[0], p.GradWarn[1], p.GradWarn[2], p.GradPeak[0], p.GradPeak[1], p.GradPeak[2], (v-0.8)/0.2)
	}
}

// lerpRGB blends two RGB triples; t is clamped by callers.
func lerpRGB(r1, g1, b1, r2, g2, b2 uint8, t float64) (uint8, uint8, uint8) {
	mix := func(a, b uint8) uint8 {
		return uint8(float64(a) + (float64(b)-float64(a))*t + 0.5)
	}
	return mix(r1, r2), mix(g1, g2), mix(b1, b2)
}

// btGradient returns a Lipgloss style for one meter cell or graph row.
func btGradient(v float64) lipgloss.Style {
	r, g, b := btGradientRGB(v)
	return lipgloss.NewStyle().Foreground(color.RGBA{R: r, G: g, B: b, A: 0xff})
}

// btPaletteSwatch renders a bracketed 6-color preview swatch of a palette.
func btPaletteSwatch(p btColorPalette) string {
	b := lipgloss.NewStyle().Foreground(lipgloss.Color(p.Border)).Render("■")
	c := lipgloss.NewStyle().Foreground(lipgloss.Color(p.Cyan)).Render("■")
	g := lipgloss.NewStyle().Foreground(lipgloss.Color(p.Green)).Render("■")
	a := lipgloss.NewStyle().Foreground(lipgloss.Color(p.Amber)).Render("■")
	r := lipgloss.NewStyle().Foreground(lipgloss.Color(p.Red)).Render("■")
	w := lipgloss.NewStyle().Foreground(lipgloss.Color(p.White)).Render("■")
	return stBorder.Render("[") + b + c + g + a + r + w + stBorder.Render("]")
}
