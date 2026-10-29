package tui

// Interactive UI widgets, choice rows, slider bars, and animation spinners.
//
// Telemetry monitors, meters, waveforms, and braille graphs are housed in de_monitors.go.

import (
	"fmt"
	"strings"
)

// btSpinnerFrames is the "live" spinner in the footer for standard Unicode terminals.
var btSpinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// btSpinnerASCII is the fallback 4-frame spinner for Linux console TTYs lacking Braille fonts.
var btSpinnerASCII = []string{"|", "/", "-", "\\"}

// btSpinner returns the spinner frame for tick n.
func btSpinner(n int) string {
	frames := btSpinnerFrames
	if btIsTTY() {
		frames = btSpinnerASCII
	}
	if len(frames) == 0 {
		return ""
	}
	return frames[((n%len(frames))+len(frames))%len(frames)]
}

// btChoiceRows renders a numbered modal choice row ("❯ [n] Label [badge]")
// followed by an indented muted detail row, fitted to inner cells.
func btChoiceRows(num int, label, badge, detail string, inner int, selected bool) []string {
	mark := "  "
	if selected {
		pointer := "❯"
		if btIsTTY() {
			pointer = ">"
		}
		mark = stKey.Render(pointer) + " "
		if !strings.Contains(label, "\x1b") {
			label = stWhite.Render(label)
		}
	}
	line := mark + stKey.Render(fmt.Sprintf("[%d]", num)) + " " + label
	if badge != "" && btWidth(line)+1+btWidth(badge) <= inner {
		line += " " + badge
	}
	return []string{btTrunc(line, inner), stMuted.Render(btTrunc("      "+detail, inner))}
}

// btSliderBar draws an interactive discrete slider bar from minVal to maxVal
// within maxWidth cells.
func btSliderBar(val, minVal, maxVal, maxWidth int) string {
	steps := maxVal - minVal
	if steps <= 0 {
		return stBorder.Render("[") + stKey.Render("●") + stBorder.Render("]")
	}
	segW := 3
	minLabel := fmt.Sprintf("%d (min) ", minVal)
	maxLabel := fmt.Sprintf(" %d (max)", maxVal)
	overhead := btWidth(minLabel) + btWidth(maxLabel) + 3 // brackets + knob
	for segW > 1 && overhead+steps*segW > maxWidth {
		segW--
	}

	var track strings.Builder
	track.WriteString(stBorder.Render("["))
	for i := minVal; i <= maxVal; i++ {
		if i == val {
			track.WriteString(stKey.Render("●"))
		} else if i < val {
			track.WriteString(stGreen.Render("■"))
		} else {
			track.WriteString(stTrack.Render("─"))
		}
		if i < maxVal && segW > 1 {
			fill := strings.Repeat("─", segW-1)
			if i < val {
				track.WriteString(stGreen.Render(fill))
			} else {
				track.WriteString(stTrack.Render(fill))
			}
		}
	}
	track.WriteString(stBorder.Render("]"))

	full := stMuted.Render(minLabel) + track.String() + stMuted.Render(maxLabel)
	if btWidth(full) <= maxWidth {
		return full
	}
	if btWidth(track.String()) <= maxWidth {
		return track.String()
	}
	return btTrunc(track.String(), maxWidth)
}
