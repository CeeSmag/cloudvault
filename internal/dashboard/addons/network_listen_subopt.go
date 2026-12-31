package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// Who Can Connect: the listen address.
var networkListenSubopt = stdaddons.Text[dashboard.State]{
	ID: "network.listen", Label: "Who Can Connect (listen address)",
	Help: "0.0.0.0:8080 = reachable from your local network (the default); 127.0.0.1:8080 = only from this computer. The server uses a new address after a restart.",
	Warn: func(s dashboard.State) string {
		if s.Snap.Service.Pending.Listen {
			return "not applied"
		}
		return ""
	},
	Get: func(s dashboard.State) string { return s.Snap.Service.Listen },
	Save: func(ctx context.Context, s dashboard.State, address string) (string, error) {
		return s.Service.SetListen(ctx, address)
	},
}
