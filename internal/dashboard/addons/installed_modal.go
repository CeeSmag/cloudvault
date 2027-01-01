package addons

import (
	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// installedModal says once that the new version is installed, which the dashboard of the one
// before could not do any more.
func installedModal() func(*dashboard.Ctx) func() {
	said := false
	return func(c *dashboard.Ctx) func() {
		if news := c.State().Installed; news != "" && !said {
			said = true
			c.PushModal(&modal.Notice[dashboard.State]{Title: "Update Installed", Lines: []string{news}})
		}
		return nil
	}
}
