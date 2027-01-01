package addons

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [98] Reset Configuration: clears the config and the Tailscale identity, then
// asks for a new master password: the server locks itself until it has one.
var resetOpt = dashboard.Job{
	ID: "reset", Label: "Reset Configuration",
	Help: "Deletes the master password, the Tailscale identity and all settings. Stored files are kept.",
	Ask: func(c *dashboard.Ctx) dashboard.Modal {
		return &modal.Typed[dashboard.State]{
			Title: "Reset Configuration?",
			Lines: []string{
				"Deleted: master password, Tailscale identity, all settings and all sessions. Every client must log in again.",
				"",
				"Kept: all files and the trash in " + c.State().Snap.Settings.StorageDir + ". If this is a custom storage directory, select it again afterwards; until then the server uses the empty default directory.",
				"",
				"All logins are rejected until a new master password is set. You are asked for it next.",
			},
			Word: "reset", Prompt: "Type reset and press Enter:",
		}
	},
	Pending:    "Resetting the configuration...",
	Work:       func(ctx context.Context, s dashboard.State) (string, error) { return s.Settings.ResetAll(ctx) },
	MustFinish: true,
	OnSuccess:  func(c *dashboard.Ctx, _ string) tea.Cmd { return c.RunRow("password") },
}
