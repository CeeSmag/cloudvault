package addons

// Theme add-ons (Page 4):
// [19] Section Gap option and interactive slider pop-up.

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

// BuildThemeSection constructs the Theme section on Page 4.
func BuildThemeSection(_ *tui.Model) tui.Section {
	items := ThemeOptions()
	word := "options"
	if len(items) == 1 {
		word = "option"
	}
	return tui.NewSection(
		"theme",
		"Theme",
		tui.CountBadge(len(items), word),
		"↑↓ move • ↵ open",
		true,
		items...,
	)
}

// ThemeOptions returns the options in the Theme section.
func ThemeOptions() []tui.Item {
	return []tui.Item{
		tui.NewItem(19, "Section Gap", SectionGapBadge, OpenSectionGap),
	}
}

// SectionGapBadge shows the configured horizontal padding between adjacent sections.
func SectionGapBadge(m *tui.Model) string {
	gap := m.SectionGap()
	if gap == 1 {
		return tui.StWhite.Render("[1 space]")
	}
	return tui.StWhite.Render(fmt.Sprintf("[%d spaces]", gap))
}

// SectionGapModal is the slider pop-up for configuring the horizontal gap
// between side-by-side dashboard panels.
type SectionGapModal struct {
	Value int // 0..10
}

func (s *SectionGapModal) Kind() tui.ModalKind { return tui.ModalSectionGap }

// OpenSectionGap opens the Section Gap slider pop-up initialized to the
// current gap.
func OpenSectionGap(m *tui.Model) tea.Cmd {
	m.OpenModal(&SectionGapModal{
		Value: m.SectionGap(),
	})
	return nil
}

// HandleKey handles slider movement, saving, and cancellation in the
// Section Gap pop-up.
func (s *SectionGapModal) HandleKey(m *tui.Model, msg tea.KeyPressMsg) tea.Cmd {
	switch key := tui.KeyName(msg); key {
	case "left", "h", "down", "j", "-":
		s.Value = max(s.Value-1, tui.SectionGapMin)
	case "right", "l", "up", "k", "+", "=":
		s.Value = min(s.Value+1, tui.SectionGapMax)
	case "home":
		s.Value = tui.SectionGapMin
	case "end":
		s.Value = tui.SectionGapMax
	case "r":
		s.Value = tui.SectionGapDefault
	case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9":
		s.Value = int(key[0] - '0')
	case "esc", "q":
		m.CloseModal()
	case "enter", "space":
		val := s.Value
		m.CloseModal()
		m.SetSectionGap(val)
		return m.Set(tui.SetSectionGap, strconv.Itoa(val))
	}
	return nil
}

// sliderBar draws an interactive discrete slider bar from minVal to maxVal.
func sliderBar(val, minVal, maxVal, maxWidth int) string {
	steps := maxVal - minVal
	if steps <= 0 {
		return tui.StBorder.Render("[") + tui.StKey.Render("●") + tui.StBorder.Render("]")
	}
	segW := 3
	minLabel := fmt.Sprintf("%d (min) ", minVal)
	maxLabel := fmt.Sprintf(" %d (max)", maxVal)
	overhead := tui.Width(minLabel) + tui.Width(maxLabel) + 3 // brackets + knob
	for segW > 1 && overhead+steps*segW > maxWidth {
		segW--
	}

	var track strings.Builder
	track.WriteString(tui.StBorder.Render("["))
	for i := minVal; i <= maxVal; i++ {
		if i == val {
			track.WriteString(tui.StKey.Render("●"))
		} else if i < val {
			track.WriteString(tui.StGreen.Render("■"))
		} else {
			track.WriteString(tui.StTrack.Render("─"))
		}
		if i < maxVal && segW > 1 {
			fill := strings.Repeat("─", segW-1)
			if i < val {
				track.WriteString(tui.StGreen.Render(fill))
			} else {
				track.WriteString(tui.StTrack.Render(fill))
			}
		}
	}
	track.WriteString(tui.StBorder.Render("]"))

	full := tui.StMuted.Render(minLabel) + track.String() + tui.StMuted.Render(maxLabel)
	if tui.Width(full) <= maxWidth {
		return full
	}
	if tui.Width(track.String()) <= maxWidth {
		return track.String()
	}
	return tui.Trunc(track.String(), maxWidth)
}

// Render renders the Section Gap slider pop-up.
func (s *SectionGapModal) Render(_ *tui.Model, cols, rows int) []string {
	w := tui.ModalWidth(cols, 68)
	inner := max(w-4, 1)

	valWord := fmt.Sprintf("%d spaces", s.Value)
	if s.Value == 1 {
		valWord = "1 space"
	}
	topBadge := tui.StGreen.Render(valWord)

	body := tui.Wrap("Adjusts the horizontal gap between side-by-side panels on Monitor and Quick Actions & Settings.", inner)
	body = append(body, "")

	slider := sliderBar(s.Value, tui.SectionGapMin, tui.SectionGapMax, inner)
	body = append(body, tui.Center(slider, inner))

	note := ""
	switch s.Value {
	case tui.SectionGapMin:
		note = " (panels touch)"
	case tui.SectionGapDefault:
		note = " (default)"
	case tui.SectionGapMax:
		note = " (maximum)"
	}
	valLine := tui.StMuted.Render("Selected: ") + tui.StWhite.Render(valWord) + tui.StMuted.Render(note)
	body = append(body, tui.Center(valLine, inner))

	// Visual border spacing preview
	gapPreview := tui.StBorder.Render("──╮") + strings.Repeat("·", s.Value) + tui.StBorder.Render("╭──")
	body = append(body, "", tui.Center(tui.StMuted.Render("Preview: ")+gapPreview, inner))

	body = append(body, "", tui.Trunc(tui.StMuted.Render("←→")+" Slide    "+tui.StMuted.Render("r")+" Default (2)    "+tui.StMuted.Render("Enter")+" Save    "+tui.StMuted.Render("Esc")+" Cancel", inner))
	return tui.ClipHeight(tui.Popup("Section Gap", topBadge, w, body), rows)
}
