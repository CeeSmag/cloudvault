package addons

import (
	"errors"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [1] Set Master Password: the password for the web app, typed twice. A running
// server uses the old one until it restarts, so that is offered next.
var passwordOpt = stdaddons.Text[dashboard.State]{
	ID: "password", Label: "Set Master Password",
	Help:   "The password for the web app, at least 8 characters. Without one, as after Reset All Settings, the server is locked and lets nobody in. The running server uses a new one after a restart.",
	Secret: true, Repeat: true,
	AllowEmpty: true, // nothing typed is refused by Validate, and does not close with "Nothing was changed."
	Status:     func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Password) },
	// The server's own rule, said before the password has been typed a second time.
	Validate: func(password string) error {
		if utf8.RuneCountInString(password) < 8 {
			return errors.New("the password needs at least 8 characters")
		}
		return nil
	},
	Save: dashboard.Setter(dashboard.Settings.SetPassword).Save,
	OnChange: func(c *dashboard.Ctx, _ string) tea.Cmd {
		if !c.State().Snap.Service.Online {
			return nil
		}
		return c.Ask(&modal.Confirm[dashboard.State]{
			Title:  "Restart CloudVault?",
			Lines:  []string{"The new password is saved. The running server still uses the old one until it restarts."},
			Accept: "Restart now",
		}, func(c *dashboard.Ctx) tea.Cmd { return c.RunRow("restart") })
	},
}
