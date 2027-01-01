package addons

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// updateOpt is [27] Update: installs the new release that there is, or else checks for one.
func updateOpt() dashboard.Job {
	asked := "" // the version that the user was asked about
	return dashboard.Job{
		ID: "update", Label: "Update",
		Help: "Shows the latest release and its release notes, and installs it. When CloudVault is up to date, Enter checks again.",
		Status: func(s dashboard.State) dashygotui.Status {
			u := s.Snap.Service.Update
			if u.New != "" {
				return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: u.New}
			}
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: map[bool]string{true: "Unknown", false: "Up to date"}[u.Looked.IsZero()]}
		},
		Ask: func(c *dashboard.Ctx) dashboard.Modal {
			u := c.State().Snap.Service.Update
			asked = u.New
			switch {
			case u.New == "":
				return nil
			case u.ByHand != "":
				return &modal.Confirm[dashboard.State]{Title: "Update Available: " + u.New, Lines: u.Question(), Accept: "Back"}
			}
			return &modal.Confirm[dashboard.State]{Title: "Install " + u.New + "?", Lines: u.Question(), Accept: "Install"}
		},
		Pending: "Update: please wait...",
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
