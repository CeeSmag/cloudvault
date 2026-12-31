package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [9] Stop Server.
var stopOpt = dashboard.Job{
	ID: "stop", Label: "Stop Server",
	Status: func(s dashboard.State) dashygotui.Status {
		if s.Stopped() {
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "already stopped"}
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
				"This stops the CloudVault service for everybody. Your files are untouched.",
				"",
				"- The web app stops working on every device.",
				"- VaultDrive disconnects and uploads in progress fail.",
				"- Remote access over Tailscale stops.",
				"",
				"The dashboard stays open, and start at boot stays as it is set. To start CloudVault again, use " + c.RowRef("start") + ".",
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
			return "CloudVault is stopped already. Start it with {row:start}.", nil
		}
		return s.Service.Stop(ctx)
	},
	MustFinish: true,
}
