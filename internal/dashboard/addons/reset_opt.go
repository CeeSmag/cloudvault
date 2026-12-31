package addons

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [98] Reset All Settings: clears the config and the Tailscale identity, then
// asks for a new master password: the server locks itself until it has one.
var resetOpt = dashboard.Job{
	ID: "reset", Label: "Reset All Settings",
	Status: func(dashboard.State) dashygotui.Status {
		return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: "Caution"}
	},
	Ask: func(c *dashboard.Ctx) dashboard.Modal {
		return &modal.Typed[dashboard.State]{
			Title: "Reset All Settings",
			Lines: []string{
				"This clears " + c.State().Snap.Settings.ConfigFile + " and starts over.",
				"",
				"It deletes: the master password, the port, the storage folder setting, the upload and trash limits, every Tailscale setting and this server's Tailscale identity.",
				"",
				"It does not touch your stored files, the trash, or the installed program and its service.",
				"",
				"The server locks itself until a new master password is set.",
			},
			Word: "reset", Prompt: "Type reset and press Enter to confirm:",
		}
	},
	Pending:    "Resetting all settings...",
	Work:       func(ctx context.Context, s dashboard.State) (string, error) { return s.Settings.ResetAll(ctx) },
	MustFinish: true,
	OnSuccess:  func(c *dashboard.Ctx, _ string) tea.Cmd { return c.RunRow("password") },
}
