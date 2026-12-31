package addons

import (
	"fmt"

	"cloudvault/internal/dashboard"
)

// setupBadge is how many steps are done or deliberately skipped. Before the first look it claims nothing.
func setupBadge(c *dashboard.Ctx) string {
	th := c.Theme()
	ok, total := c.State().Snap.Setup.Ready()
	switch text := fmt.Sprintf("%s %d/%d ready", th.G.Bullet, ok, total); {
	case !c.Ready():
		return th.Muted.Render("...")
	case ok == total:
		return th.Green.Render(text)
	default:
		return th.Amber.Render(text)
	}
}
