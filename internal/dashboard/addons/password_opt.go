package addons

import (
	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [1] Set Master Password: the password for the web app. The running server
// uses a new one after a restart.
var passwordOpt = dashboard.Option{
	Label: "Set Master Password",
	Badge: func(c *dashboard.Ctx) string {
		th, st := c.Theme(), c.State().Snap.Setup.Password
		switch {
		case st.IsDone():
			return th.Green.Render("[" + th.G.Check + " " + st.Detail + "]")
		case st.IsWrong():
			return th.Amber.Render("[! " + st.Detail + "]")
		}
		return th.Red.Render("[" + th.G.Cross + " " + st.Detail + "]")
	},
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		return &modal.Edit[dashboard.State]{
			Title:   "Set Master Password",
			Secret:  true,
			Help:    "The password for the web app (any length, not empty). The running server uses it after a restart ([8] Restart Server).",
			Pending: "Saving the password...",
			Save:    c.State().Settings.SetPassword,
		}
	},
}
