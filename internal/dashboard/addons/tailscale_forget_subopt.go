package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// Forget This Device.
var tailscaleForgetSubopt = dashboard.Job{
	ID: "tailscale.forget", Label: "Forget This Device (log in fresh)",
	Ask: func(*dashboard.Ctx) dashboard.Modal {
		return &modal.Confirm[dashboard.State]{
			Title: "Forget This Device?",
			Lines: []string{
				"This deletes the Tailscale identity this server logged in with, so it has to log in again and may appear under a new name in your tailnet.",
				"",
				"VaultDrive clients lose remote access until the new login is done.",
			},
			Accept: "Forget it",
		}
	},
	Pending:    "Resetting the node...",
	Work:       func(ctx context.Context, s dashboard.State) (string, error) { return s.Tailscale.Forget(ctx) },
	MustFinish: true, // half an identity logs in nowhere
}
