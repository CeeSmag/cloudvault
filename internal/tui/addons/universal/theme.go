package universal

// Universal Theme & Spacing add-on for the TUI Engine.
//
// This package is completely project-independent: it imports only the Go
// standard library, Bubble Tea, and cloudvault/internal/tui, so it can be
// copied alongside the TUI engine into any other project to provide the [19]
// Section Gap option and its 4-directional spacing sliders out of the box.

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

// BuildThemeSection constructs the universal Theme section.
func BuildThemeSection(_ *tui.Model) tui.Section {
	items := ThemeOptions()
	word := "options"
	if len(items) == 1 {
		word = "option"
	}
	sec := tui.NewSection(
		"theme",
		"Theme",
		tui.CountBadge(len(items), word),
		"↑↓ move • ↵ open",
		true,
		items...,
	)
	sec.SetItemWord("option", "options")
	return sec
}

// ThemeOptions returns the universal options in the Theme section.
func ThemeOptions() []tui.Item {
	return []tui.Item{
		tui.NewItem(19, "Section Gap", SectionGapBadge, OpenSectionGap),
		tui.NewItem(20, "Color Theme", ColorThemeBadge, OpenColorTheme),
	}
}

// ColorThemeBadge shows the active color palette name on the Theme page.
func ColorThemeBadge(m *tui.Model) string {
	paletteID := m.ColorPalette()
	p := tui.LookupColorPalette(paletteID)
	return tui.StWhite.Render("[" + p.Name + "]")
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
		description: "Adjusts the horizontal gap between side-by-side section panels on the active page.",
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
			curVal := spec.get(m)
			badge := tui.StGreen.Render("[" + formatSpaceCount(curVal) + "]")
			body = append(body, tui.ChoiceRows(spec.num, spec.title, badge, spec.detail, inner, i == s.Cursor)...)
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

	slider := tui.SliderBar(s.Value, spec.minVal, spec.maxVal, inner)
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
	case "1", "2", "3", "4":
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
