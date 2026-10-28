package addons

// Theme add-ons (Page 3):
// [19] Layout & Section Gap option with 4 spacing layers and interactive sliders:
//   1. Space Between Terminal and Page (0..6, default 0)
//   2. Space Between Page and Section (0..6, default 0)
//   3. Space Between Sections (0..10, default 2)
//   4. Space Between Section and Option (0..6, default 0)

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

// BuildThemeSection constructs the Theme section on Page 3.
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

func formatSpaceCount(n int) string {
	if n == 1 {
		return "1 space"
	}
	return fmt.Sprintf("%d spaces", n)
}

// SectionGapBadge shows the configured spacing summary on the Theme page.
func SectionGapBadge(m *tui.Model) string {
	termGap := m.TerminalPageGap()
	pageGap := m.PageSectionGap()
	secGap := m.SectionGap()
	optGap := m.SectionOptionGap()

	base := "[" + formatSpaceCount(secGap) + "]"
	if termGap == tui.TerminalPageGapDefault &&
		pageGap == tui.PageSectionGapDefault &&
		optGap == tui.SectionOptionGapDefault {
		return tui.StWhite.Render(base)
	}
	return tui.StWhite.Render(base) + " " + tui.StMuted.Render(fmt.Sprintf("[%d·%d·%d·%d]", termGap, pageGap, secGap, optGap))
}

// spacingSpec describes one of the 4 spacing layers inside [19].
type spacingSpec struct {
	num         int
	title       string
	detail      string
	description string
	minVal      int
	maxVal      int
	defVal      int
	key         string
	get         func(*tui.Model) int
	set         func(*tui.Model, int)
	preview     func(int) string
}

var themeSpacingSpecs = [4]spacingSpec{
	{
		num:         1,
		title:       "Space Between Terminal and Page",
		detail:      "Top, bottom, left, and right margin between terminal and page (0–6)",
		description: "Adjusts the space on all 4 sides (top, bottom, left, right) between the terminal window edge and the dashboard page.",
		minVal:      tui.TerminalPageGapMin,
		maxVal:      tui.TerminalPageGapMax,
		defVal:      tui.TerminalPageGapDefault,
		key:         tui.SetTerminalPageGap,
		get:         (*tui.Model).TerminalPageGap,
		set:         (*tui.Model).SetTerminalPageGap,
		preview: func(val int) string {
			dots := strings.Repeat("·", val)
			return tui.StMuted.Render("║") + dots + tui.StBorder.Render("╭─ Page ─╮") + dots + tui.StMuted.Render("║") + tui.StMuted.Render(fmt.Sprintf(" (↕↔ %d)", val))
		},
	},
	{
		num:         2,
		title:       "Space Between Page and Section",
		detail:      "Top, bottom, left, and right inset between page and sections (0–6)",
		description: "Adjusts the space on all 4 sides (top, bottom, left, right) between the page boundary and the section panels inside it.",
		minVal:      tui.PageSectionGapMin,
		maxVal:      tui.PageSectionGapMax,
		defVal:      tui.PageSectionGapDefault,
		key:         tui.SetPageSectionGap,
		get:         (*tui.Model).PageSectionGap,
		set:         (*tui.Model).SetPageSectionGap,
		preview: func(val int) string {
			dots := strings.Repeat("·", val)
			return tui.StMuted.Render("│Page│") + dots + tui.StBorder.Render("╭─ Section ─╮") + dots + tui.StMuted.Render("│") + tui.StMuted.Render(fmt.Sprintf(" (↕↔ %d)", val))
		},
	},
	{
		num:         3,
		title:       "Space Between Sections",
		detail:      "Horizontal gap between side-by-side section panels (0–10)",
		description: "Adjusts the horizontal gap between side-by-side panels on Monitor and Quick Actions & Settings.",
		minVal:      tui.SectionGapMin,
		maxVal:      tui.SectionGapMax,
		defVal:      tui.SectionGapDefault,
		key:         tui.SetSectionGap,
		get:         (*tui.Model).SectionGap,
		set:         (*tui.Model).SetSectionGap,
		preview: func(val int) string {
			return tui.StBorder.Render("──╮") + strings.Repeat("·", val) + tui.StBorder.Render("╭──")
		},
	},
	{
		num:         4,
		title:       "Space Between Section and Option",
		detail:      "Top, bottom, left, and right padding between section and options (0–6)",
		description: "Adjusts the inner space on all 4 sides (top, bottom, left, right) between a section panel's border and the options/add-ons inside it.",
		minVal:      tui.SectionOptionGapMin,
		maxVal:      tui.SectionOptionGapMax,
		defVal:      tui.SectionOptionGapDefault,
		key:         tui.SetSectionOptionGap,
		get:         (*tui.Model).SectionOptionGap,
		set:         (*tui.Model).SetSectionOptionGap,
		preview: func(val int) string {
			return tui.StBorder.Render("│ ") + strings.Repeat("·", val) + tui.StKey.Render("❯ [1]") + " Option" + tui.StMuted.Render(fmt.Sprintf(" (↕↔ %d)", val))
		},
	},
}

// SectionGapModal is the two-step pop-up for [19]:
// Step 0 lists the 4 spacing options; Step 1 shows the interactive slider for the chosen option.
type SectionGapModal struct {
	Step   int // 0 = 4-option menu, 1 = slider for themeSpacingSpecs[Cursor]
	Cursor int // 0..3
	Value  int // current slider value in Step 1
}

func (s *SectionGapModal) Kind() tui.ModalKind { return tui.ModalSectionGap }

// OpenSectionGap opens the [19] spacing selector pop-up on Step 0.
func OpenSectionGap(m *tui.Model) tea.Cmd {
	m.OpenModal(&SectionGapModal{
		Step:   0,
		Cursor: 0,
		Value:  m.TerminalPageGap(),
	})
	return nil
}

func (s *SectionGapModal) enterSlider(m *tui.Model, idx int) {
	idx = min(max(idx, 0), len(themeSpacingSpecs)-1)
	s.Cursor = idx
	s.Step = 1
	s.Value = themeSpacingSpecs[idx].get(m)
}

// HandleKey handles navigation in Step 0 (4 options) and slider movement/saving in Step 1.
func (s *SectionGapModal) HandleKey(m *tui.Model, msg tea.KeyPressMsg) tea.Cmd {
	key := tui.KeyName(msg)

	if s.Step == 0 {
		n := len(themeSpacingSpecs)
		switch key {
		case "up", "k", "shift+tab":
			s.Cursor = (s.Cursor - 1 + n) % n
		case "down", "j", "tab":
			s.Cursor = (s.Cursor + 1) % n
		case "1", "2", "3", "4":
			s.enterSlider(m, int(key[0]-'1'))
		case "enter", "space":
			s.enterSlider(m, s.Cursor)
		case "esc", "q":
			m.CloseModal()
		}
		return nil
	}

	// Step 1: Slider for themeSpacingSpecs[s.Cursor]
	spec := themeSpacingSpecs[min(max(s.Cursor, 0), len(themeSpacingSpecs)-1)]
	switch key {
	case "left", "h", "down", "j", "-":
		s.Value = max(s.Value-1, spec.minVal)
	case "right", "l", "up", "k", "+", "=":
		s.Value = min(s.Value+1, spec.maxVal)
	case "home":
		s.Value = spec.minVal
	case "end":
		s.Value = spec.maxVal
	case "r":
		s.Value = spec.defVal
	case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9":
		v := int(key[0] - '0')
		s.Value = min(max(v, spec.minVal), spec.maxVal)
	case "b", "backspace":
		s.Step = 0
	case "esc", "q":
		m.CloseModal()
	case "enter", "space":
		val := min(max(s.Value, spec.minVal), spec.maxVal)
		m.CloseModal()
		spec.set(m, val)
		return m.Set(spec.key, strconv.Itoa(val))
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

// Render renders Step 0 (the 4 spacing options) or Step 1 (the slider for the selected option).
func (s *SectionGapModal) Render(m *tui.Model, cols, rows int) []string {
	w := tui.ModalWidth(cols, 70)
	inner := max(w-4, 1)

	if s.Step == 0 {
		topBadge := tui.StGreen.Render(fmt.Sprintf("%d · %d · %d · %d",
			m.TerminalPageGap(), m.PageSectionGap(), m.SectionGap(), m.SectionOptionGap()))

		body := tui.Wrap("Choose which dashboard spacing layer to adjust:", inner)
		body = append(body, "")

		for i, spec := range themeSpacingSpecs {
			sel := i == s.Cursor
			mark := "  "
			label := spec.title
			if sel {
				mark = tui.StKey.Render("❯") + " "
				label = tui.StWhite.Render(label)
			}
			curVal := spec.get(m)
			badge := tui.StGreen.Render("[" + formatSpaceCount(curVal) + "]")
			line := mark + tui.StKey.Render(fmt.Sprintf("[%d]", spec.num)) + " " + label
			if tui.Width(line)+1+tui.Width(badge) <= inner {
				line += " " + badge
			}
			body = append(body, tui.Trunc(line, inner))
			body = append(body, tui.StMuted.Render(tui.Trunc("      "+spec.detail, inner)))
			if i < len(themeSpacingSpecs)-1 {
				body = append(body, "")
			}
		}

		body = append(body, "", tui.Trunc(tui.StMuted.Render("↑↓")+" Move    "+tui.StMuted.Render("1-4/Enter")+" Open Slider    "+tui.StMuted.Render("Esc")+" Cancel", inner))
		return tui.ClipHeight(tui.Popup("Section Gap & Layout Spacing", topBadge, w, body), rows)
	}

	// Step 1: Slider for the selected option
	spec := themeSpacingSpecs[min(max(s.Cursor, 0), len(themeSpacingSpecs)-1)]
	valWord := formatSpaceCount(s.Value)
	topBadge := tui.StGreen.Render(valWord)

	body := tui.Wrap(spec.description, inner)
	body = append(body, "")

	slider := sliderBar(s.Value, spec.minVal, spec.maxVal, inner)
	body = append(body, tui.Center(slider, inner))

	var notes []string
	if s.Value == spec.defVal {
		notes = append(notes, "default")
	}
	if s.Value == spec.minVal {
		if spec.num == 3 {
			notes = append(notes, "panels touch")
		} else {
			notes = append(notes, "minimum")
		}
	} else if s.Value == spec.maxVal {
		notes = append(notes, "maximum")
	}
	note := ""
	if len(notes) > 0 {
		note = " (" + strings.Join(notes, ", ") + ")"
	}
	valLine := tui.StMuted.Render("Selected: ") + tui.StWhite.Render(valWord) + tui.StMuted.Render(note)
	body = append(body, tui.Center(valLine, inner))

	// Visual spacing preview
	body = append(body, "", tui.Center(tui.StMuted.Render("Preview: ")+spec.preview(s.Value), inner))

	defHint := fmt.Sprintf("Default (%d)", spec.defVal)
	body = append(body, "", tui.Trunc(tui.StMuted.Render("←→")+" Slide    "+tui.StMuted.Render("r")+" "+defHint+"    "+tui.StMuted.Render("Enter")+" Save    "+tui.StMuted.Render("b")+" Back    "+tui.StMuted.Render("Esc")+" Cancel", inner))
	return tui.ClipHeight(tui.Popup(spec.title, topBadge, w, body), rows)
}
