package addons

import (
	"cmp"
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// Who Can Connect: the listen address.
var networkListenSubopt = stdaddons.Pick[dashboard.State]{
	ID: "network.listen", Label: "Who Can Connect",
	Help: "Everybody in your home network who has the password, or nobody but this computer. Away from home it makes no difference.",
	Rows: func(c *dashboard.Ctx) []modal.Item {
		port := ":" + cmp.Or(c.State().Snap.Service.Port, "8080") // one that cannot be read has none
		return []modal.Item{
			{Label: "Home network (recommended)", Value: "0.0.0.0" + port, Detail: "Phones and computers at home, with the password"},
			{Label: "This PC only", Value: "127.0.0.1" + port, Detail: "Nobody else in your home network"},
		}
	},
	Own: modal.Item{Label: "Another address or port...", Detail: "For experts: 0.0.0.0:8090, if another program has port 8080"},
	Status: func(s dashboard.State) dashygotui.Status {
		who := "This PC only"
		if s.Snap.Service.OnNetwork {
			who = "Home network"
		}
		if own := s.Snap.Service.Listen; own != "0.0.0.0:8080" && own != "127.0.0.1:8080" {
			who += ", " + own
		}
		return s.Applied(who, s.Snap.Service.Pending.Listen)
	},
	Get: func(s dashboard.State) string { return s.Snap.Service.Listen },
	Save: func(ctx context.Context, s dashboard.State, address string) (string, error) {
		return s.Service.SetListen(ctx, address)
	},
	OnChange: func(c *dashboard.Ctx, _ string) tea.Cmd { return c.State().RestartNow(c, "network.listen") },
}
