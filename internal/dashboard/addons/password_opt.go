package addons

import (
	"errors"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [1] Master Password, typed twice.
var passwordOpt = stdaddons.Text[dashboard.State]{
	ID: "password", Label: "Master Password",
	Help: "The one password that opens your cloud, in the browser and in VaultDrive, at least 8 characters. Without one your cloud lets nobody in. " +
		"There are no separate users: share it only with people who may see, change and delete all of your files.",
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
	Save:     dashboard.Setter(dashboard.Settings.SetPassword).Save,
	OnChange: func(c *dashboard.Ctx, _ string) tea.Cmd { return c.State().RestartNow(c, "password") },
}
