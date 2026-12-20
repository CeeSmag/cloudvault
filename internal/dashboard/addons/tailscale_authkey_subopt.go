package addons

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// Log In with an Auth Key (optional): a key that logs the node in without a
// browser. Replacing the login of a node that is logged in asks first.
var tailscaleAuthkeySubopt = dashboard.Option{
	Label: "Log In with an Auth Key (optional)",
	Badge: func(c *dashboard.Ctx) string {
		if c.State().Snap.Tailscale.KeySaved {
			return c.Theme().Cyan.Render("[saved]")
		}
		return c.Theme().Muted.Render("[not set]")
	},
	Modal: func(*dashboard.Ctx) dashboard.Modal {
		return &modal.Edit[dashboard.State]{
			Title:  "Tailscale Auth Key (optional)",
			Secret: true,
			Help:   "A key that looks like tskey-auth-... from login.tailscale.com/admin/settings/keys. It logs this machine in without a browser. Type clear to remove a saved key.",
			Submit: tailscaleAuthkeySubmit,
		}
	},
}

// tailscaleAuthkeySubmit saves the key, asking first when it would replace
// the current login.
func tailscaleAuthkeySubmit(c *dashboard.Ctx, value string) tea.Cmd {
	s := c.State()
	if !s.Snap.Tailscale.LoggedIn || strings.EqualFold(strings.TrimSpace(value), "clear") {
		return c.RunTask("ts_key", "Saving the auth key...", func(ctx context.Context) (string, error) {
			return s.Tailscale.SetAuthKey(ctx, value)
		})
	}
	c.OpenModal(&modal.Typed[dashboard.State]{
		Title: "Already logged in",
		Lines: []string{
			"This server is logged in already. Logging in with the key deletes the",
			"identity it uses now, so VaultDrive clients lose remote access until",
			"the new login is done, and the device may come back under a new name.",
			"",
			"Nothing changes if you cancel.",
		},
		Word:   "yes",
		Prompt: "Type yes to continue, Esc cancels:",
		OnConfirm: func(c *dashboard.Ctx) tea.Cmd {
			return c.RunTask("ts_key", "Saving the auth key...", func(ctx context.Context) (string, error) {
				return s.Tailscale.ReplaceAuthKey(ctx, value)
			})
		},
	})
	return nil
}
