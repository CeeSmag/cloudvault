package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [9] Stop Service.
var stopOpt = dashboard.Job{
	ID: "stop", Label: "Stop Service",
	Help: "Stops the service. All clients are disconnected until it is started again. Stored files are not affected.",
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
			Title: "Stop Service?",
			Lines: []string{
				"All clients are disconnected and active uploads are aborted. Stored files are not affected.",
				"",
				"The server is unreachable through LAN and Tailscale until you start it with " + c.RowRef("start") + ".",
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
	Pending: "Stopping the service...",
	Work: func(ctx context.Context, s dashboard.State) (string, error) {
		if s.Stopped() {
			return "Service is already stopped. To start it: {row:start}.", nil
		}
		return s.Service.Stop(ctx)
	},
	MustFinish: true,
}
