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
	Help: "Password for the web app and the API (VaultDrive), at least 8 characters. All logins are rejected until it is set. " +
		"CloudVault has a single account: everyone with this password has full read, write and delete access.",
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
