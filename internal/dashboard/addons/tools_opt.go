package addons

import (
	"context"
	"strings"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [25] Video Tools: ffmpeg and poppler, from the packages of the system.
var toolsOpt = dashboard.Job{
	ID: "tools", Label: "Video Tools",
	Help:   "Without them videos and PDF files have no preview, and some videos do not play in the browser.",
	Status: func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Tools) },
	Changes: func(s dashboard.State) []string {
		if t := s.Snap.Service.Tools; t.Manager != "" && len(t.Packages) > 0 {
			return []string{"Installs " + strings.Join(t.Packages, " and ") + " with " + t.Manager + ", and what they need."}
		}
		return nil
	},
	Rights:  func(_ context.Context, s dashboard.State) error { return s.Rights("tools") },
	Pending: "Installing the video tools...",
	Work: func(ctx context.Context, s dashboard.State) (string, error) {
		return s.Service.InstallTools(ctx, s.Snap.Service.Tools)
	},
	MustFinish: true,
}
