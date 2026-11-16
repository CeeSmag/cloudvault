package addons

import (
	"fmt"
	"path"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// Active Streams & Background Jobs: the videos being streamed, the
// transcodes in flight, and the trash cleaner.
var diagnosticsStreamsSubview = dashboard.View{
	ID:      "streams",
	Title:   "Active Streaming & Background Workers",
	Row:     dashboard.Option{Label: "Active Streams & Background Jobs"},
	Scroll:  true,
	Framed:  true,
	Session: diagnosticsStreamsSession,
	Badge: func(c *dashboard.Ctx) string {
		th, r := c.Theme(), c.State().Snap.Diag.Report
		if n := len(r.ActiveStreams) + len(r.ActiveOptimizations); n > 0 {
			return th.Green.Render(fmt.Sprintf("%s %d In-Flight", th.G.Bullet, n))
		}
		return th.Muted.Render(th.G.Bullet + " Idle (0 Active)")
	},
	Body: func(c *dashboard.Ctx, size dashygotui.Size) []string {
		th, s := c.Theme(), c.State().Snap
		r, inner := s.Diag.Report, max(size.Cols, 8)
		sep := th.Border.Render("|")
		lines := []string{th.Key.Render(fmt.Sprintf("ACTIVE VIDEO STREAMS (%d in flight)", len(r.ActiveStreams)))}
		if len(r.ActiveStreams) == 0 {
			lines = append(lines, th.Muted.Render("none"))
		}
		for _, st := range r.ActiveStreams {
			lines = append(lines,
				th.White.Render(text.Trunc(path.Base(st.Path), inner-2)),
				panel.Row(th, "  Path", th.Muted.Render(text.Trunc(st.Path, max(inner-14, 8)))),
				panel.Row(th, "  Client", fmt.Sprintf("%s %s %s %s %s", st.ClientIP, sep, st.Quality, sep, st.Duration)))
		}
		lines = append(lines, "", th.Key.Render(fmt.Sprintf("OPTIMIZATIONS / TRANSCODES (%d in flight)", len(r.ActiveOptimizations))))
		if len(r.ActiveOptimizations) == 0 {
			lines = append(lines, th.Muted.Render("none"))
		}
		for _, j := range r.ActiveOptimizations {
			lines = append(lines,
				th.White.Render(text.Trunc(j.DestFilename, inner-2)),
				panel.Row(th, "  Progress", fmt.Sprintf("%s %.0f%% %s %s %s ETA %ds", j.Status, j.Progress, sep, j.Speed, sep, j.ETASeconds)))
		}
		return append(lines, "", th.Key.Render("BACKGROUND WORKERS"),
			panel.Row(th, "Trash", fmt.Sprintf("Auto-cleaner active %s %s", sep,
				th.Muted.Render(fmt.Sprintf("%d items in the bin, %d-day retention", s.Diag.Trashed, s.Settings.TrashDays)))))
	},
}

// diagnosticsStreamsSession keeps the diagnostics probes running while the view is open,
// also when it was opened over the Diagnostics window, which then closes its
// own session.
func diagnosticsStreamsSession(c *dashboard.Ctx) func() {
	d := c.State().Diag
	d.Want(true)
	return func() { d.Want(false) }
}
