package addons

import (
	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [28] Look for Updates.
var updatecheckOpt = stdaddons.Pick[dashboard.State]{
	ID: "updatecheck", Label: "Look for Updates",
	Help: "Whether your cloud asks github.com once a day if there is a new version. It sends nothing about you or this computer; github.com sees the internet address, as every website does.",
	Items: []modal.Item{
		{Label: "On (recommended)", Value: "on", Detail: "You are told of a new one, and asked before it is installed"},
		{Label: "Off", Value: "off", Detail: "You are told nothing. New Version looks when you open it"},
	},
	Status: func(s dashboard.State) dashygotui.Status { return s.OnOff(s.Snap.Service.Update.On, false) },
	Get:    func(s dashboard.State) string { return s.Word(s.Snap.Service.Update.On) },
	Save:   dashboard.Setter(dashboard.Settings.SetUpdateCheck).Save,
}
