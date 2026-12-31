package addons

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [98] Reset All Settings: clears the config and the Tailscale identity, then
// asks for a new master password: the server locks itself until it has one.
var resetOpt = dashboard.Job{
	ID: "reset", Label: "Reset All Settings",
	Help: "Forgets the password, the login for remote access and every setting, and starts over. Your files stay.",
	Ask: func(c *dashboard.Ctx) dashboard.Modal {
		return &modal.Typed[dashboard.State]{
			Title: "Reset All Settings?",
			Lines: []string{
				"Lost: the master password, the login for remote access and every setting. Every device has to log in again.",
				"",
				"Kept: all your files and the trash, in " + c.State().Snap.Settings.StorageDir + ". If you chose that folder yourself, choose it again afterwards: until then your cloud looks empty.",
				"",
				"Nobody gets in until there is a new password. You are asked for it next.",
			},
			Word: "reset", Prompt: "Type reset and press Enter:",
		}
	},
	Pending:    "Resetting all settings...",
	Work:       func(ctx context.Context, s dashboard.State) (string, error) { return s.Settings.ResetAll(ctx) },
	MustFinish: true,
	OnSuccess:  func(c *dashboard.Ctx, _ string) tea.Cmd { return c.RunRow("password") },
}
