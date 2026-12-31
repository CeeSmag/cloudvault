package addons

import (
	"context"
	"strings"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// Log In with an Auth Key. Replacing the login of a node that is logged in asks first.
var tailscaleAuthkeySubopt = stdaddons.Text[dashboard.State]{
	ID: "tailscale.key", Label: "Log In with an Auth Key (optional)",
	Help:   "A key that looks like tskey-auth-... from login.tailscale.com/admin/settings/keys. It logs this machine in without a browser. Type clear to remove a saved key.",
	Secret: true,
	Status: func(s dashboard.State) dashygotui.Status {
		if s.Snap.Tailscale.KeySaved {
			return dashygotui.Status{Tone: dashygotui.ToneInfo, Text: "saved"}
		}
		return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "not set"}
	},
	Ask: func(c *dashboard.Ctx, key string) dashboard.Modal {
		if !tailscaleAuthkeyReplaces(c.State(), key) {
			return nil
		}
		return &modal.Typed[dashboard.State]{
			Title: "Already logged in",
			Lines: []string{
				"This server is logged in already. Logging in with the key deletes the identity it uses now, so VaultDrive clients lose remote access until the new login is done, and the device may come back under a new name.",
				"",
				"Nothing changes if you cancel.",
			},
			Word:   "yes",
			Prompt: "Type yes to continue, Esc cancels:",
		}
	},
	Save: func(ctx context.Context, s dashboard.State, key string) (string, error) {
		if tailscaleAuthkeyReplaces(s, key) {
			return s.Tailscale.ReplaceAuthKey(ctx, key)
		}
		return s.Tailscale.SetAuthKey(ctx, key)
	},
}

// tailscaleAuthkeyReplaces reports whether saving key replaces a login.
func tailscaleAuthkeyReplaces(s dashboard.State, key string) bool {
	return s.Snap.Tailscale.LoggedIn && !strings.EqualFold(strings.TrimSpace(key), "clear")
}
