package addons

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [17] Reset All Settings: clears the config and the Tailscale identity
// (after typing the word reset), then asks for a new master password, since
// the server locks itself until it has one, and offers to restart it.
var resetOpt = dashboard.Option{
	Label: "Reset All Settings",
	Badge: func(c *dashboard.Ctx) string { return c.Theme().Amber.Render("[Caution]") },
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		return &modal.Typed[dashboard.State]{
			Title: "Reset All Settings",
			Lines: []string{
				"This clears " + c.State().Snap.Settings.ConfigFile + " and starts over.",
				"",
				"It deletes: the master password, the port, the storage folder setting,",
				"the upload and trash limits, every Tailscale setting and this server's",
				"Tailscale identity.",
				"",
				"It does not touch your stored files, the trash, or the installed",
				"program and its service.",
				"",
				"The server locks itself until a new master password is set.",
			},
			Word:   "reset",
			Prompt: "Type reset and press Enter to confirm:",
			OnConfirm: func(c *dashboard.Ctx) tea.Cmd {
				return c.RunTask("reset_all", "Resetting all settings...", c.State().Settings.ResetAll)
			},
		}
	},
}

// resetHook carries on after the reset: it asks for the new password, and
// once that is saved offers to restart a running server with it.
var resetHook = dashboard.Hook{
	Result: func(c *dashboard.Ctx, r dashygotui.TaskResult) (bool, tea.Cmd) {
		if r.Err != nil {
			return false, nil
		}
		switch r.Tag {
		case "reset_all":
			c.FlashResult(r.Text, nil)
			c.OpenModal(&modal.Edit[dashboard.State]{
				Title:      "Set a New Master Password",
				Secret:     true,
				AllowEmpty: true,
				Help:       "The settings were cleared, so the server has no password and refuses every request. Set one now; the server uses it after a restart.",
				Submit:     resetSavePassword,
			})
			return true, c.Refresh()
		case "reset_password":
			c.FlashResult(r.Text, nil)
			if !c.State().Snap.Service.Online {
				return true, c.Refresh()
			}
			c.OpenModal(&modal.Confirm[dashboard.State]{
				Title:  "Restart CloudVault?",
				Lines:  []string{"The new password is saved. The running server still uses the old one until it restarts."},
				Accept: "Restart now",
				OnAccept: func(c *dashboard.Ctx) tea.Cmd {
					s := c.State()
					return s.Privileged(c, "restart", "Restarting CloudVault...", s.Service.Restart)
				},
			})
			return true, c.Refresh()
		}
		return false, nil
	},
}

// resetSavePassword saves the new password; none leaves the server locked.
func resetSavePassword(c *dashboard.Ctx, value string) tea.Cmd {
	if value == "" {
		c.FlashError("No password set yet: the server stays locked until [1] sets one.")
		return nil
	}
	save := c.State().Settings.SetPassword
	return c.RunTask("reset_password", "Saving the password...", func(ctx context.Context) (string, error) { return save(ctx, value) })
}
