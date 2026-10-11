package main

// Palette and lipgloss styles for the Bubble Tea dashboard.
//
// The colour values are the ones the previous dashboard used, so both
// dashboards read as the same program: a teal frame around a Tailwind-ish
// accent set, all 24-bit. Bubble Tea downsamples them for terminals that
// cannot do truecolor, so nothing here needs a fallback.

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

const (
	hexBorder = "#00B4D8" // electric cyan - every frame rune
	hexCyan   = "#38BDF8" // sky-400 - links, key caps, section labels
	hexGreen  = "#22C55E" // green-500 - healthy, done
	hexMint   = "#4ADE80" // green-400 - softer good news
	hexAmber  = "#FBBF24" // amber-400 - warnings
	hexOrange = "#F97316" // orange-500 - needs attention
	hexRed    = "#EF4444" // red-500 - failures, danger
	hexMuted  = "#94A3B8" // slate-400 - row labels, hints
	hexWhite  = "#F8FAFC" // slate-50 - emphasised values
	hexTrack  = "#334155" // slate-700 - the empty part of a meter
)

var (
	stBorder = lipgloss.NewStyle().Foreground(lipgloss.Color(hexBorder))
	stTitle  = lipgloss.NewStyle().Foreground(lipgloss.Color(hexCyan)).Bold(true)
	stCyan   = lipgloss.NewStyle().Foreground(lipgloss.Color(hexCyan))
	stKey    = lipgloss.NewStyle().Foreground(lipgloss.Color(hexCyan)).Bold(true)
	stGreen  = lipgloss.NewStyle().Foreground(lipgloss.Color(hexGreen)).Bold(true)
	stMint   = lipgloss.NewStyle().Foreground(lipgloss.Color(hexMint))
	stAmber  = lipgloss.NewStyle().Foreground(lipgloss.Color(hexAmber))
	stOrange = lipgloss.NewStyle().Foreground(lipgloss.Color(hexOrange))
	stRed    = lipgloss.NewStyle().Foreground(lipgloss.Color(hexRed)).Bold(true)
	stMuted  = lipgloss.NewStyle().Foreground(lipgloss.Color(hexMuted))
	stWhite  = lipgloss.NewStyle().Foreground(lipgloss.Color(hexWhite)).Bold(true)
	stTrack  = lipgloss.NewStyle().Foreground(lipgloss.Color(hexTrack))
	stCursor = lipgloss.NewStyle().Foreground(lipgloss.Color(hexWhite)).Bold(true)
)

// btGradientRGB maps 0..1 onto the meter and graph ramp: sky blue for a quiet
// system, green through the middle, amber as it fills and red at the top. The
// stops are the previous dashboard's, so a half-full meter keeps its colour.
func btGradientRGB(v float64) (uint8, uint8, uint8) {
	switch {
	case v <= 0:
		return 56, 189, 248
	case v >= 1:
		return 239, 68, 68
	case v < 0.5:
		return lerpRGB(56, 189, 248, 34, 197, 94, v/0.5)
	case v < 0.8:
		return lerpRGB(34, 197, 94, 245, 158, 11, (v-0.5)/0.3)
	default:
		return lerpRGB(245, 158, 11, 239, 68, 68, (v-0.8)/0.2)
	}
}

// lerpRGB blends two RGB triples; t is clamped by the callers above.
func lerpRGB(r1, g1, b1, r2, g2, b2 uint8, t float64) (uint8, uint8, uint8) {
	mix := func(a, b uint8) uint8 {
		return uint8(float64(a) + (float64(b)-float64(a))*t + 0.5)
	}
	return mix(r1, r2), mix(g1, g2), mix(b1, b2)
}

// btGradient is btGradientRGB as a style, for one meter cell or graph row.
func btGradient(v float64) lipgloss.Style {
	r, g, b := btGradientRGB(v)
	return lipgloss.NewStyle().Foreground(color.RGBA{R: r, G: g, B: b, A: 0xff})
}
