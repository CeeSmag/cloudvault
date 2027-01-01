package addons

import (
	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [13] Transcoding: the encoder, chosen automatically or picked.
var transcodeOpt = stdaddons.Pick[dashboard.State]{
	ID: "transcode", Label: "Transcoding",
	Help: "Encoder for live transcoding of formats that browsers cannot play (MKV, AVI): GPU (hardware) or CPU (software). " +
		"Default: automatic. Saving restarts the service.",
	Rows: func(c *dashboard.Ctx) []modal.Item {
		items := []modal.Item{{Label: "Automatic (recommended)", Value: "auto", Detail: "GPU if supported, otherwise CPU"}}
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
