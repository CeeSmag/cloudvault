package addons

// [13] Video Transcoding (HwAccel) self-contained add-on: registers option [13]
// in Settings, restart-required setting key, and two-step selector modal.

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

func init() {
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterRestartSettings(tui.SetHardwareAccel)
		m.RegisterAddon("settings", tui.NewItem(13, "Video Transcoding", func(m *tui.Model) string {
			return m.WithNotApplied(HwAccelBadge(m), tui.SetHardwareAccel)
		}, OpenHwAccel))
	})
}

// HwAccelModal is the two-step Video Transcoding (HLS) selector pop-up:
// step 0 chooses Automatic vs Manual; step 1 chooses from available manual encoders.
type HwAccelModal struct {
	Step   int // 0 = Automatic vs Manual, 1 = Manual encoder list
	Cursor int // highlighted row in the active step
}

func (h *HwAccelModal) Kind() tui.ModalKind { return tui.ModalHwAccel }

// HwAccelBadge shows the video transcoding mode and the short GPU/CPU name in green.
func HwAccelBadge(m *tui.Model) string {
	mode := tui.NormalizeHardwareAccel(m.Cfg().HardwareAccel)
	name := tui.HardwareAccelShortName(mode)
	prefix := "Auto"
	if mode != "auto" {
		prefix = "Manual"
	}
	return tui.StWhite.Render("["+prefix+" - ") + tui.StGreen.Render(name) + tui.StWhite.Render("]")
}

// OpenHwAccel opens the Video Transcoding mode selector pop-up.
func OpenHwAccel(m *tui.Model) tea.Cmd {
	cur := 0
	if tui.NormalizeHardwareAccel(m.Cfg().HardwareAccel) != "auto" {
		cur = 1
	}
	m.OpenModal(&HwAccelModal{Step: 0, Cursor: cur})
	return nil
}

func (h *HwAccelModal) HandleKey(m *tui.Model, msg tea.KeyPressMsg) tea.Cmd {
	key := tui.KeyName(msg)
	if h.Step == 0 {
		switch key {
		case "up", "k", "down", "j", "tab", "shift+tab":
			h.Cursor = 1 - h.Cursor
		case "1":
			h.Cursor = 0
		case "2":
			h.Cursor = 1
		case "esc", "q":
			m.CloseModal()
		case "enter", "space":
			if h.Cursor == 0 {
				return applyHwAccel(m, "auto")
			}
			h.Step = 1
			h.Cursor = currentManualEncoderIndex(m)
		}
		return nil
	}

	devs := tui.AvailableManualDevices()
	n := len(devs)
	if n == 0 {
		m.CloseModal()
		return nil
	}
	if h.Cursor < 0 || h.Cursor >= n {
		h.Cursor = 0
	}
	switch key {
	case "up", "k", "shift+tab":
		h.Cursor = (h.Cursor - 1 + n) % n
	case "down", "j", "tab":
		h.Cursor = (h.Cursor + 1) % n
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		idx := int(key[0] - '1')
		if idx >= 0 && idx < n {
			h.Cursor = idx
		}
	case "b", "backspace", "left":
		h.Step = 0
		h.Cursor = 1
	case "esc", "q":
		m.CloseModal()
	case "enter", "space":
		if h.Cursor >= 0 && h.Cursor < n {
			return applyHwAccel(m, devs[h.Cursor].ID)
		}
	}
	return nil
}

func currentManualEncoderIndex(m *tui.Model) int {
	devs := tui.AvailableManualDevices()
	curMode := tui.NormalizeHardwareAccel(m.Cfg().HardwareAccel)
	curName := tui.HardwareAccelShortName(curMode)
	for i, dev := range devs {
		if strings.EqualFold(dev.ID, curMode) || strings.EqualFold(dev.Name, curName) {
			return i
		}
	}
	return 0
}

func applyHwAccel(m *tui.Model, value string) tea.Cmd {
	norm := tui.NormalizeHardwareAccel(value)
	m.CloseModal()
	return m.Set(tui.SetHardwareAccel, norm)
}

func (h *HwAccelModal) Render(m *tui.Model, cols, rows int) []string {
	w := tui.ModalWidth(cols, 68)
	inner := max(w-4, 1)
	curMode := tui.NormalizeHardwareAccel(m.Cfg().HardwareAccel)
	curName := tui.HardwareAccelShortName(curMode)
	autoName := tui.HardwareAccelShortName("auto")

	topBadge := tui.StWhite.Render("Auto - ") + tui.StGreen.Render(autoName)
	if curMode != "auto" {
		topBadge = tui.StWhite.Render("Manual - ") + tui.StGreen.Render(curName)
	}

	devs := tui.AvailableManualDevices()
	availNames := make([]string, 0, len(devs))
	for _, dev := range devs {
		availNames = append(availNames, dev.Name)
	}

	if h.Step == 0 {
		body := tui.Wrap("Choose how CloudVault transcodes non-native videos (.mkv, .avi, HEVC) for on-the-fly browser playback:", inner)
		body = append(body, "")

		autoBadge := tui.StWhite.Render("[Auto - ") + tui.StGreen.Render(autoName) + tui.StWhite.Render("]")
		if curMode == "auto" {
			autoBadge = tui.StWhite.Render("[✓ Auto - ") + tui.StGreen.Render(autoName) + tui.StWhite.Render("]")
		}
		body = append(body, tui.ChoiceRows(
			1,
			"Automatic (Recommended)",
			autoBadge,
			"Prioritizes discrete GPU (dGPU) → integrated GPU (iGPU) → CPU",
			inner,
			h.Cursor == 0,
		)...)

		body = append(body, "")
		manBadge := tui.StCyan.Render("[Select…]")
		if curMode != "auto" {
			manBadge = tui.StWhite.Render("[✓ Manual - ") + tui.StGreen.Render(curName) + tui.StWhite.Render("]")
		}
		body = append(body, tui.ChoiceRows(
			2,
			"Manual Encoder",
			manBadge,
			"Available on this system: "+strings.Join(availNames, ", "),
			inner,
			h.Cursor == 1,
		)...)

		body = append(body, "", tui.Trunc(tui.StMuted.Render("↑↓")+" Move    "+tui.StMuted.Render("Enter")+" Select    "+tui.StMuted.Render("Esc")+" Cancel", inner))
		return tui.ClipHeight(tui.Popup("Video Transcoding Mode", topBadge, w, body), rows)
	}

	cursor := min(max(h.Cursor, 0), max(len(devs)-1, 0))
	body := tui.Wrap("Select an available encoder for on-the-fly HLS video streaming (only hardware available on this machine is shown):", inner)
	body = append(body, "")
	for i, dev := range devs {
		badge := ""
		if curMode != "auto" && (strings.EqualFold(curMode, dev.ID) || strings.EqualFold(curName, dev.Name)) {
			badge = tui.StGreen.Render("[✓ active]")
		}
		body = append(body, tui.ChoiceRows(i+1, tui.StGreen.Render(dev.Name), badge, dev.Detail, inner, cursor == i)...)
	}
	body = append(body, "", tui.Trunc(tui.StMuted.Render("↑↓")+" Move    "+tui.StMuted.Render("Enter")+" Save    "+tui.StMuted.Render("b")+" Back    "+tui.StMuted.Render("Esc")+" Cancel", inner))
	return tui.ClipHeight(tui.Popup("Manual Video Encoder", topBadge, w, body), rows)
}
