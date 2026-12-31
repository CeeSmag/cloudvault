package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [9] Stop CloudVault.
var stopOpt = dashboard.Job{
	ID: "stop", Label: "Stop CloudVault",
	Help: "Switches your cloud off for everybody until you start it again. Your files stay as they are.",
	Status: func(s dashboard.State) dashygotui.Status {
		if s.Stopped() {
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "Stopped"}
		}
		return dashygotui.Status{}
	},
	Ask: func(c *dashboard.Ctx) dashboard.Modal {
		if c.State().Stopped() {
			return nil // nothing to ask: Work says so
		}
		return &modal.Confirm[dashboard.State]{
			Title: "Stop CloudVault?",
			Lines: []string{
				"Your cloud stops for everybody. Your files stay as they are.",
				"",
				"Nobody can open them, at home or away, until you start it again with " + c.RowRef("start") + ". What is being uploaded now is cut off.",
			},
			Accept: "Stop",
		}
	},
	Rights: func(_ context.Context, s dashboard.State) error {
		if s.Stopped() {
			return nil
		}
		return s.Rights("stop")
	},
	Pending: "Stopping CloudVault...",
	Work: func(ctx context.Context, s dashboard.State) (string, error) {
		if s.Stopped() {
			return "Your cloud is off already. Start it with {row:start}.", nil
		}
		return s.Service.Stop(ctx)
	},
	MustFinish: true,
}
