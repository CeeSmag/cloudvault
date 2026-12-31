package addons

import (
	"fmt"

	"cloudvault/internal/dashboard"
)

// setupBadge is the First-Time Setup progress, on the tab and its panel:
// green once every step is done or deliberately skipped. Before the first look
// it claims nothing.
func setupBadge(c *dashboard.Ctx) string {
	th := c.Theme()
	if !c.Ready() {
		return th.Muted.Render("...")
	}
	ok, total := c.State().Snap.Setup.Ready()
	text := fmt.Sprintf("%s %d/%d ready", th.G.Bullet, ok, total)
	if ok == total {
		return th.Green.Render(text)
	}
	return th.Amber.Render(text)
}
