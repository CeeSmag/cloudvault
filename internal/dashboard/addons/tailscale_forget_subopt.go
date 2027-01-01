package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// Log Out.
var tailscaleForgetSubopt = dashboard.Job{
	ID: "tailscale.forget", Label: "Log Out",
	Help: "Deletes the Tailscale node identity and the saved auth key. Remote access stops until the next login. Files and other settings are kept.",
	Ask: func(*dashboard.Ctx) dashboard.Modal {
		return &modal.Confirm[dashboard.State]{
			Title: "Log Out?",
			Lines: []string{
				"Deletes the Tailscale node identity and the saved auth key. Remote access stops until the next login, and the hostname and URL may then change. Files and other settings are kept.",
			},
			Accept: "Log out",
		}
	},
	Pending:    "Logging out...",
	Work:       func(ctx context.Context, s dashboard.State) (string, error) { return s.Tailscale.Forget(ctx) },
	MustFinish: true, // half an identity logs in nowhere
}
