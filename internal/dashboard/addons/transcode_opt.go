package addons

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [13] Video Transcoding: which encoder turns videos browsers cannot play
// (.mkv, .avi, HEVC) into ones they can: chosen automatically, or one picked
// from the encoders this machine has. Saving restarts a running server.
var transcodeOpt = dashboard.Option{
	Label: "Video Transcoding",
	Badge: func(c *dashboard.Ctx) string {
		th, s := c.Theme(), c.State().Snap
		mode := "Manual - "
		if s.Settings.TranscodeAuto {
			mode = "Auto - "
		}
		badge := th.White.Render("["+mode) + th.Green.Render(s.Settings.TranscodeName) + th.White.Render("]")
		if s.Service.Pending.Transcode {
			badge += " " + th.Amber.Render("[not applied]")
		}
		return badge
	},
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		set := c.State().Snap.Settings
		var names []string
		for _, d := range c.State().Settings.TranscodeChoices() {
			names = append(names, d.Name)
		}
		autoBadge, manualBadge, cursor := "[current]", "[Select...]", 0
		if !set.TranscodeAuto {
			autoBadge, manualBadge, cursor = "", "[current: "+set.TranscodeName+"]", 1
		}
		return &modal.Choice[dashboard.State]{
			Title: "Video Transcoding Mode",
			Help:  "Choose how CloudVault transcodes non-native videos (.mkv, .avi, HEVC) for on-the-fly browser playback:",
			Items: []modal.Item{
				{Label: "Automatic (Recommended)", Badge: autoBadge, Detail: "Prefers a discrete GPU, then an integrated GPU, then the CPU"},
				{Label: "Manual Encoder", Badge: manualBadge, Detail: "Available on this system: " + strings.Join(names, ", ")},
			},
			Cursor: cursor,
			OnSelect: func(c *dashboard.Ctx, i int) tea.Cmd {
				if i == 0 {
					return transcodeSave(c, "auto")
				}
				transcodeManual(c)
				return nil
			},
		}
	},
}

// transcodeManual lists the encoders this machine has.
func transcodeManual(c *dashboard.Ctx) {
	set, choices := c.State().Snap.Settings, c.State().Settings.TranscodeChoices()
	items := make([]modal.Item, 0, len(choices))
	cursor := 0
	for i, d := range choices {
		badge := ""
		if !set.TranscodeAuto && (strings.EqualFold(set.TranscodeID, d.ID) || strings.EqualFold(set.TranscodeName, d.Name)) {
			badge, cursor = "[active]", i
		}
		items = append(items, modal.Item{Label: d.Name, Badge: badge, Detail: d.Detail})
	}
	c.OpenModal(&modal.Choice[dashboard.State]{
		Title:        "Manual Video Encoder",
		Help:         "Select an available encoder for on-the-fly HLS video streaming (only hardware available on this machine is shown):",
		Items:        items,
		Cursor:       cursor,
		FooterSelect: "Save",
		OnSelect:     func(c *dashboard.Ctx, i int) tea.Cmd { return transcodeSave(c, choices[i].ID) },
	})
}

// transcodeSave saves the encoder mode.
func transcodeSave(c *dashboard.Ctx, mode string) tea.Cmd {
	save := c.State().Settings.SetTranscode
	return c.RunTask("transcode", "Saving the video encoder...", func(ctx context.Context) (string, error) { return save(ctx, mode) })
}
