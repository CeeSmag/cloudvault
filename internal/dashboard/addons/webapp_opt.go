package addons

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [15] Web App: serves the browser file manager, or turns it off (browsers
// get 404) while the API and VaultDrive keep working.
var webappOpt = dashboard.Option{
	Label: "Web App",
	Badge: func(c *dashboard.Ctx) string {
		s := c.State().Snap
		badge := c.OnOff(s.Settings.Webapp)
		if s.Service.Pending.Webapp {
			badge += " " + c.Theme().Amber.Render("[not applied]")
		}
		return badge
	},
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		on := c.State().Snap.Settings.Webapp
		onBadge, offBadge, cursor := "[current]", "", 0
		if !on {
			onBadge, offBadge, cursor = "", "[current]", 1
		}
		return &modal.Choice[dashboard.State]{
			Title: "Web App",
			Badge: func(c *dashboard.Ctx) string { return c.OnOff(c.State().Snap.Settings.Webapp) },
			Help: "The web app is the browser file manager, served over HTTP and Tailscale. " +
				"ON serves it to browsers. OFF disables the web UI entirely (browsers get 404 Not Found). " +
				"Desktop and mobile clients (such as VaultDrive) keep working either way.",
			Items: []modal.Item{
				{Label: "ON (Recommended)", Badge: onBadge, Detail: "Serve the web app to browsers"},
				{Label: "OFF", Badge: offBadge, Detail: "Disable the web UI; the API and VaultDrive keep working"},
			},
			Cursor: cursor,
			OnSelect: func(c *dashboard.Ctx, i int) tea.Cmd {
				value := "on"
				if i == 1 {
					value = "off"
				}
				save := c.State().Settings.SetWebapp
				return c.RunTask("webapp", "Saving the web app setting...", func(ctx context.Context) (string, error) { return save(ctx, value) })
			},
		}
	},
}
