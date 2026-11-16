package addons

import (
	"context"
	"fmt"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [18] Upload Workers: how many files upload at the same time: tuned
// automatically on every start, a number of your own, or the one an
// evaluation of this machine recommends. Saving restarts a running server.
var workersOpt = dashboard.Option{
	Label: "Upload Workers",
	Badge: func(c *dashboard.Ctx) string {
		th, s := c.Theme(), c.State().Snap
		set := s.Settings
		badge := th.White.Render(fmt.Sprintf("[%d / %d threads]", set.Workers, set.Threads))
		if set.WorkersAuto {
			badge = th.White.Render("[Auto - ") + th.Green.Render(strconv.Itoa(set.Workers)) + th.White.Render(fmt.Sprintf(" / %d threads]", set.Threads))
		}
		if s.Service.Pending.Workers {
			badge += " " + th.Amber.Render("[not applied]")
		}
		return badge
	},
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		set := c.State().Snap.Settings
		autoBadge, manualBadge, cursor := "[active]", "", 1
		if !set.WorkersAuto {
			autoBadge, manualBadge, cursor = "", "[active]", 2
		}
		return &modal.Choice[dashboard.State]{
			Title: "Upload Workers",
			Help:  "Sets how many files can upload simultaneously. More workers speed up multi-file batch transfers on fast networks; fewer workers reduce disk and Wi-Fi contention.",
			Items: []modal.Item{
				{Label: "Evaluate System", Detail: "Inspect CPU, storage drive, and network to check optimal tuning"},
				{Label: "Automatic (Recommended)", Badge: autoBadge, Detail: "Auto-tune upload workers on every server start"},
				{Label: "Manual Input", Badge: manualBadge, Detail: "Set a custom worker count, up to what this system can take"},
			},
			Cursor: cursor,
			OnSelect: func(c *dashboard.Ctx, i int) tea.Cmd {
				switch i {
				case 0:
					workersEvaluate(c)
				case 1:
					return workersSave(c, "auto")
				default:
					set := c.State().Settings
					c.OpenModal(&modal.Edit[dashboard.State]{
						Title:    "Manual Upload Workers",
						Current:  fmt.Sprintf("%d (evaluator limit: %d on this system)", c.State().Snap.Settings.Workers, set.Evaluate().CeilingWorkers),
						Help:     "Enter the number of simultaneous upload workers. More workers speed up multi-file transfers on fast networks; fewer workers reduce disk and Wi-Fi contention. Blank keeps the current value.",
						Validate: set.CheckWorkers,
						Pending:  "Saving the upload workers...",
						Save:     set.SetWorkers,
					})
				}
				return nil
			},
		}
	},
}

// workersEvaluate shows what this machine can take and offers the optimum.
func workersEvaluate(c *dashboard.Ctx) {
	p := c.State().Settings.Evaluate()
	cpu := fmt.Sprintf("CPU:      %d hardware threads", p.CPUThreads)
	if p.HasHardwareSHA {
		cpu += " (SHA-NI hardware accelerated)"
	}
	optimal := strconv.Itoa(p.OptimalWorkers)
	c.OpenModal(&modal.Choice[dashboard.State]{
		Title: "System Hardware Evaluation",
		Badge: func(c *dashboard.Ctx) string { return c.Theme().Green.Render("Optimal: " + optimal) },
		Intro: func(c *dashboard.Ctx, _ int) []string {
			th := c.Theme()
			return []string{
				th.Key.Render("Hardware evaluation and bottleneck analysis:"),
				"",
				"Storage:  " + p.DriveDescription,
				"Network:  " + p.NetworkDesc,
				cpu,
				"",
				"Recommended optimal: " + th.Green.Render(optimal+" workers"),
				"Safe system ceiling: " + th.White.Render(strconv.Itoa(p.CeilingWorkers)+" workers"),
				th.Muted.Render("Tuning reason: " + p.Reason),
			}
		},
		Items:        []modal.Item{{Label: "Apply Optimal (" + optimal + " workers)", Detail: "Save and apply this evaluated optimal worker count"}},
		FooterSelect: "Apply",
		FooterCancel: "Back",
		OnSelect:     func(c *dashboard.Ctx, _ int) tea.Cmd { return workersSave(c, optimal) },
	})
}

// workersSave saves "auto" or a worker count.
func workersSave(c *dashboard.Ctx, value string) tea.Cmd {
	save := c.State().Settings.SetWorkers
	return c.RunTask("workers", "Saving the upload workers...", func(ctx context.Context) (string, error) { return save(ctx, value) })
}
