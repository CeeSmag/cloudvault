package addons

import (
	"context"
	"strings"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// Log In With a Key. Replacing the login of a server that is logged in asks first.
var tailscaleAuthkeySubopt = stdaddons.Text[dashboard.State]{
	ID: "tailscale.key", Label: "Log In With a Key",
	Help:   "For experts: logs in without a phone or a browser, with an auth key (tskey-auth-...) from login.tailscale.com/admin/settings/keys. Everybody else uses the row above. Type clear to remove a saved key.",
	Secret: true,
	Status: func(s dashboard.State) dashygotui.Status {
		if s.Snap.Tailscale.KeySaved {
			return dashygotui.Status{Tone: dashygotui.ToneInfo, Text: "Saved"}
		}
		return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "Not needed"}
	},
	Ask: func(c *dashboard.Ctx, key string) dashboard.Modal {
		if !tailscaleAuthkeyReplaces(c.State(), key) {
			return nil
		}
		return &modal.Typed[dashboard.State]{
			Title: "Already Logged In",
			Lines: []string{
				"This throws the login of today away: remote access is lost until the new login is done, and your cloud may then have another name and address.",
				"",
				"Nothing changes if you press Esc.",
			},
			Word: "yes", Prompt: "Type yes and press Enter:",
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
