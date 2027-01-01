package addons

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// updateOpt is [27] New Version: installs the one that there is, or else looks for one.
func updateOpt() dashboard.Job {
	asked := "" // the version that the user was asked about
	return dashboard.Job{
		ID: "update", Label: "New Version",
		Help: "Says whether there is a newer CloudVault, what is new in it, and installs it. When there is none, Enter looks again.",
		Status: func(s dashboard.State) dashygotui.Status {
			u := s.Snap.Service.Update
			if u.New != "" {
				return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: u.New}
			}
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: map[bool]string{true: "Not known", false: "None"}[u.Looked.IsZero()]}
		},
		Ask: func(c *dashboard.Ctx) dashboard.Modal {
			u := c.State().Snap.Service.Update
			asked = u.New
			switch {
			case u.New == "":
				return nil
			case u.ByHand != "":
				return &modal.Confirm[dashboard.State]{Title: "New Version " + u.New, Lines: u.Question(), Accept: "Back"}
			}
			return &modal.Confirm[dashboard.State]{Title: "Install " + u.New + "?", Lines: u.Question(), Accept: "Install it"}
		},
		Pending: "Working on the new version...",
		Work: func(ctx context.Context, s dashboard.State) (string, error) {
			if asked == "" {
				return s.Service.LookForUpdate(ctx)
			}
			return s.Service.InstallUpdate(ctx, asked)
		},
		MustFinish: true, // what is halfway puts itself right only when the server starts next
		OnSuccess: func(c *dashboard.Ctx, message string) tea.Cmd {
			if asked == "" {
				return nil
			}
			return c.Quit("update", message) // this program is the old one: main starts the new one
		},
	}
}
