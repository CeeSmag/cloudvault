package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [8] Restart Service: applies the settings that the server only reads when it starts.
var restartOpt = dashboard.Job{
	ID: "restart", Label: "Restart Service",
	Help: "Restarts the service to apply pending configuration changes. Active uploads and streams are interrupted.",
	Status: func(s dashboard.State) dashygotui.Status {
		if s.Snap.Service.Pending.Any() {
			return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: "Pending changes"}
		}
		return dashygotui.Status{}
	},
	Rights:     func(_ context.Context, s dashboard.State) error { return s.Rights("restart") },
	Pending:    "Restarting the service...",
	Work:       func(ctx context.Context, s dashboard.State) (string, error) { return s.Service.Restart(ctx) },
	MustFinish: true, // a stopped server is what is left of half a restart
}
