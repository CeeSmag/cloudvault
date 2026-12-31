package tailscale

// What the dashboard shows about remote access, and its Tailscale actions.
// The server process owns the embedded node, so status and actions go
// through its local API (/api/system/tailscale*); changes made while the
// service is stopped are saved and apply when it starts.

import (
	"context"
	"errors"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
)

// ServiceStatus is GET /api/system/tailscale, shared with localapi.
type ServiceStatus = localapi.TailscaleStatus

// Mesh is what the Monitor page shows of the node. It is empty while that is off, or the
// server does not answer: then nobody is connected, and no address leads to the cloud.
type Mesh struct {
	Connected        bool
	ServeURL         string
	ServeActive      bool
	PeersCount       int
	PeersList        []string
	ActivePeersCount int
	ActivePeersList  []string
}

// Status is everything the dashboard shows about remote access.
type Status struct {
	// Service is what the running server reports; Err says why it is not
	// available (the service is not running, it refused the password...).
	Service ServiceStatus
	Err     string
	// StalePassword: the server refused the dashboard's password, so it
	// still uses an older master password.
	StalePassword bool

	Mesh Mesh

	// The saved settings, but for Enabled: a server that answers knows better.
	Enabled  bool
	HTTPS    bool
	Hostname string
	KeySaved bool

	LoggedIn    bool
	LoginMethod string // how the server logged in, in words
}

// Read asks the running server for the node's state and adds the saved
// settings.
func Read(ctx context.Context, cfg config.Config) Status {
	return ReadWith(ctx, cfg, localapi.NewClient())
}

// ReadWith queries the running server using client and merges the saved settings.
func ReadWith(ctx context.Context, cfg config.Config, client *localapi.Client) Status {
	if client == nil {
		client = localapi.NewClient()
	}
	st := Status{
		Enabled:  cfg.TailscaleEnabled,
		HTTPS:    cfg.TailscaleHTTPS,
		Hostname: cfg.TailscaleHostname,
		KeySaved: cfg.TailscaleAuthKey != "",
	}
	svc, err := client.GetTailscale(ctx, cfg)
	if err == nil {
		st.Service, st.Enabled = svc, svc.Enabled || svc.Connected // whatever the file says by now
	} else {
		st.Err = err.Error()
		st.StalePassword = errors.Is(err, localapi.ErrStalePassword)
	}
	st.LoggedIn = err == nil && st.Service.LoggedIn()
	if st.LoggedIn {
		st.LoginMethod = loginMethodText(st.Service.LoginMethod, st.Service.HasAuthKey)
	}
	if svc.Enabled || svc.Connected {
		st.Mesh = Mesh{
			Connected: svc.Connected, ServeURL: svc.ServeURL, ServeActive: svc.ServeActive,
			PeersCount: svc.PeersCount, PeersList: svc.PeersList,
			ActivePeersCount: svc.ActivePeersCount, ActivePeersList: svc.ActivePeersList,
		}
	}
	return st
}

// loginMethodText describes how the server logged in. Tailscale does not tell
// whether a link was scanned as a QR code or opened, so those share a label.
func loginMethodText(method string, hasKey bool) string {
	switch method {
	case "auth_key":
		return "Auth key"
	case "interactive":
		return "QR code / web link"
	case "web_link":
		return "Web link (opened from the dashboard)"
	}
	if hasKey {
		return "Not recorded (logged in before CloudVault recorded this; an auth key is saved)"
	}
	return "Not recorded (logged in before CloudVault recorded this)"
}
