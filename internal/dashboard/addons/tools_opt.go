package addons

import (
	"context"
	"strings"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [25] FFmpeg Tools: ffmpeg and poppler, from the packages of the system.
var toolsOpt = dashboard.Job{
	ID: "tools", Label: "FFmpeg Tools",
	Help:   "Installs FFmpeg (video thumbnails and transcoding) and Poppler (PDF thumbnails) with the package manager.",
	Status: func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Tools) },
	Changes: func(s dashboard.State) []string {
		if t := s.Snap.Service.Tools; t.Manager != "" && len(t.Packages) > 0 {
			return []string{"Installs " + strings.Join(t.Packages, " and ") + " with " + t.Manager + ", and dependencies."}
		}
		return nil
	},
	Rights:  func(_ context.Context, s dashboard.State) error { return s.Rights("tools") },
	Pending: "Installing FFmpeg and Poppler...",
	Work: func(ctx context.Context, s dashboard.State) (string, error) {
		return s.Service.InstallTools(ctx, s.Snap.Service.Tools)
	},
	MustFinish: true,
}
