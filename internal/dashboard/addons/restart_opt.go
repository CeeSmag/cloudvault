package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [8] Restart CloudVault: applies the settings that the server only reads when it starts.
var restartOpt = dashboard.Job{
	ID: "restart", Label: "Restart CloudVault",
	Help: "Stops your cloud and starts it again, which takes some seconds. New settings, such as another password, are in use afterwards.",
	Status: func(s dashboard.State) dashygotui.Status {
		if s.Snap.Service.Pending.Any() {
			return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: "Needed for your changes"}
		}
		return dashygotui.Status{}
	},
	Rights:     func(_ context.Context, s dashboard.State) error { return s.Rights("restart") },
	Pending:    "Restarting CloudVault...",
	Work:       func(ctx context.Context, s dashboard.State) (string, error) { return s.Service.Restart(ctx) },
	MustFinish: true, // a stopped server is what is left of half a restart
}
