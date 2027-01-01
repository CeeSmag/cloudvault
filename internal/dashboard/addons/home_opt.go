package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// Open LAN Firewall Port: the firewall, as a step of the setup. It only opens; to close the
// port again is for the row in the window LAN Access.
var homeOpt = dashboard.Job{
	ID: "home", Label: "Open LAN Firewall Port",
	Help: "Adds a firewall rule (ufw or firewalld) that allows the HTTP port from your LAN subnet. Does not expose the server to the internet.",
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
			return []string{"Opens port " + s.Snap.Service.Port + " in the firewall (" + firewall + "), only for your LAN subnet."}
		}
		return nil
	},
	Rights:     func(_ context.Context, s dashboard.State) error { return s.Rights("firewall") },
	Pending:    "Adding the firewall rule...",
	Work:       func(ctx context.Context, s dashboard.State) (string, error) { return s.Service.AllowPort(ctx) },
	MustFinish: true, // one rule for each network of this computer
}
