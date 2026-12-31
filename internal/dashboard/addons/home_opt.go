package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// Let Phones at Home In: the firewall, as a step of the setup. It only opens; to close the
// port again is for the row in the window At Home.
var homeOpt = dashboard.Job{
	ID: "home", Label: "Let Phones at Home In",
	Help: "Phones and computers in your home network can then open your cloud. It opens nothing to the internet.",
	Status: func(s dashboard.State) dashygotui.Status {
		step := s.Snap.Setup.Network
		st := s.Step(step)
		switch {
		case !step.IsUnknown():
		case s.Snap.Service.Firewall.Noted:
			st.Text = step.Detail // the list ticks it, and one sign is enough
		default:
			st.Tone = dashygotui.ToneMuted
		}
		return st
	},
	Changes: func(s dashboard.State) []string {
		if firewall := s.Snap.Service.Firewall.Ours(); firewall != "" {
			return []string{"Opens port " + s.Snap.Service.Port + " in the firewall (" + firewall + "), only for the home network you are in."}
		}
		return nil
	},
	Rights:     func(_ context.Context, s dashboard.State) error { return s.Rights("firewall") },
	Pending:    "Opening the firewall for your home network...",
	Work:       func(ctx context.Context, s dashboard.State) (string, error) { return s.Service.AllowPort(ctx) },
	MustFinish: true, // one rule for each network of this computer
}
