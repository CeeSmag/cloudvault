package addons

import (
	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [13] Video Playback: the encoder, chosen automatically or picked.
var transcodeOpt = stdaddons.Pick[dashboard.State]{
	ID: "transcode", Label: "Video Playback",
	Help: "Movies that a browser cannot play (mkv, avi) are converted while you watch, by the processor or the graphics card (GPU). " +
		"Automatic is right for nearly everybody. Saving restarts your cloud.",
	Rows: func(c *dashboard.Ctx) []modal.Item {
		items := []modal.Item{{Label: "Automatic (recommended)", Value: "auto", Detail: "The graphics card if it can, else the processor"}}
		for _, d := range c.State().Settings.TranscodeChoices() {
			items = append(items, modal.Item{Label: d.Name, Value: d.ID, Detail: d.Detail})
		}
		return items
	},
	Status: func(s dashboard.State) dashygotui.Status {
		name := s.Snap.Settings.TranscodeName
		if s.Snap.Settings.TranscodeAuto {
			name = "Automatic"
		}
		return s.Applied(name, s.Snap.Service.Pending.Transcode)
	},
	Get:  func(s dashboard.State) string { return s.Snap.Settings.TranscodeID },
	Save: dashboard.Setter(dashboard.Settings.SetTranscode).Save,
}
