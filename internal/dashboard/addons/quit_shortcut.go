package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// Ctrl+Q: stop CloudVault and exit, after asking. The next launch of the
// dashboard starts the service and the tray again. q leaves the dashboard
// and keeps CloudVault running.
var quitShortcut = dashboard.Shortcut{
	Key:     "ctrl+q",
	Display: "Ctrl+Q",
	Label:   "Stop & Exit",
	Tone:    dashygotui.ToneDanger,
	Prio:    25,
	Scope:   dashygotui.ScopeEverywhere,
	Modal: func(*dashboard.Ctx) dashboard.Modal {
		return &modal.Confirm[dashboard.State]{
			Title: "Stop CloudVault and Exit?",
			Lines: []string{
				"This stops the CloudVault service for everybody, not just this dashboard. Your files are untouched.",
				"",
				"- The web app stops working on every device.",
				"- VaultDrive disconnects and uploads in progress fail.",
				"- Remote access over Tailscale stops.",
				"- The tray icon closes.",
				"",
				"Start at boot stays as it is set. The next time you open the dashboard, the service and the tray icon start again.",
				"",
				"To leave the dashboard and keep CloudVault running, press q instead.",
			},
			Accept: "Stop & exit",
			OnAccept: func(c *dashboard.Ctx) tea.Cmd {
				s := c.State()
				return s.Privileged(c, "stop_for_exit", "Stopping CloudVault...", s.Service.StopForExit)
			},
			OnCancel: func(c *dashboard.Ctx) tea.Cmd { c.Flash("Cancelled. CloudVault keeps running."); return nil },
		}
	},
}

// quitHook leaves once the service was stopped, or says why it was not.
var quitHook = dashboard.Hook{
	Result: func(c *dashboard.Ctx, r dashygotui.TaskResult) (bool, tea.Cmd) {
		if r.Tag != "stop_for_exit" {
			return false, nil
		}
		if r.Err != nil {
			return true, c.Quit("stop", "CloudVault could not be stopped: "+r.Err.Error())
		}
		return true, c.Quit("stop", r.Text)
	},
}
