package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// Log Out.
var tailscaleForgetSubopt = dashboard.Job{
	ID: "tailscale.forget", Label: "Log Out",
	Help: "Forgets the login for remote access, and a saved key with it. Nobody gets in from outside until you log in again. Your files and settings stay.",
	Ask: func(*dashboard.Ctx) dashboard.Modal {
		return &modal.Confirm[dashboard.State]{
			Title: "Log Out?",
			Lines: []string{
				"Nobody gets in from outside until you log in again, and your cloud may then have another name and address. A saved key is removed too. Your files and the other settings stay.",
			},
			Accept: "Log out",
		}
	},
	Pending:    "Logging out...",
	Work:       func(ctx context.Context, s dashboard.State) (string, error) { return s.Tailscale.Forget(ctx) },
	MustFinish: true, // half an identity logs in nowhere
}
