package addons

import (
	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [13] Video Transcoding: the encoder, chosen automatically or picked.
var transcodeOpt = stdaddons.Pick[dashboard.State]{
	ID: "transcode", Label: "Video Transcoding",
	Help: "How CloudVault transcodes videos that browsers cannot play (.mkv, .avi, HEVC), for on-the-fly playback. " +
		"Only what this machine has is listed. Saving restarts the server.",
	Rows: func(c *dashboard.Ctx) []modal.Item {
		items := []modal.Item{{Label: "Automatic (Recommended)", Value: "auto", Detail: "Prefers a discrete GPU, then an integrated GPU, then the CPU"}}
		for _, d := range c.State().Settings.TranscodeChoices() {
			items = append(items, modal.Item{Label: d.Name, Value: d.ID, Detail: d.Detail})
		}
		return items
	},
	Status: func(s dashboard.State) dashygotui.Status {
		name := s.Snap.Settings.TranscodeName
		if s.Snap.Settings.TranscodeAuto {
			name = "Auto - " + name
		}
		return s.Applied(name, s.Snap.Service.Pending.Transcode)
	},
	Get:  func(s dashboard.State) string { return s.Snap.Settings.TranscodeID },
	Save: dashboard.Setter(dashboard.Settings.SetTranscode).Save,
}
