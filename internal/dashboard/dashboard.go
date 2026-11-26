// Package dashboard is the frame of CloudVault's terminal dashboard: the state
// it shows, the poll that fills it, the header, the one way privileged actions
// run, and the short type names the feature files use. What the dashboard
// contains, and where, is the map in addons/addons.go; main passes it in.
// This package never imports addons, and it holds no application logic: what
// CloudVault knows and does lives in the domain packages, reached through the
// services on State.
package dashboard

import (
	"context"
	"fmt"
	"os/exec"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/logs"
	"github.com/CeeSmag/dashygotui/panel"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/system"
	"cloudvault/internal/tailscale"
)

// Short names for the generic types, so the feature files and the map stay terse.
type (
	// Map is what the dashboard contains and where: addons/addons.go.
	Map = dashygotui.Map[State]
	// Page is a tab, or a window when it is a row of a panel.
	Page = dashygotui.Page[State]
	// Panel is one panel of a page: a widget, or a list of rows.
	Panel = dashygotui.Panel[State]
	// Hotkey gives a row of the map a key that runs it.
	Hotkey = dashygotui.Hotkey[State]
	// Addon is anything a panel's rows take.
	Addon = dashygotui.Addon[State]
	// Ctx is the handle every feature callback receives.
	Ctx = dashygotui.Context[State]
	// Option is a numbered row.
	Option = dashygotui.Option[State]
	// Widget is a read-only panel.
	Widget = dashygotui.Widget[State]
	// View is a full-screen view.
	View = dashygotui.View[State]
	// Modal is a pop-up.
	Modal = dashygotui.Modal[State]
	// Shortcut is a key that works on every page, or everywhere.
	Shortcut = dashygotui.Shortcut[State]
	// Hook reacts to ticks, messages and task results.
	Hook = dashygotui.Hook[State]
	// SpaceCheck is the verdict on a typed storage limit or reserve.
	SpaceCheck = system.SpaceCheck
)

// Logs collects this program's log output while the dashboard owns the
// terminal. main diverts the standard logger into it before the dashboard
// starts.
var Logs = logs.NewBuffer(2000)

// Snapshot is everything the dashboard shows, read by Poll on every refresh.
type Snapshot struct {
	Host      system.Host          // CPU, memory, network and disk throughput
	Service   system.ServiceState  // the service, the firewall, the storage folder
	Settings  system.SettingsState // what the settings rows show
	Setup     system.Setup         // the first-time setup checklist
	Tailscale tailscale.Status     // remote access
	Diag      diag.Snapshot        // filled only while the Diagnostics window is open
}

// State is what every feature sees: the latest snapshot, and the services
// whose methods the features call.
type State struct {
	Snap      Snapshot
	Service   Service
	Tailscale Tailscale
	Diag      Diag
	Settings  Settings
}

// Service starts, stops and configures the CloudVault service.
type Service interface {
	Start(context.Context) (string, error)
	Stop(context.Context) (string, error)
	StopForExit(context.Context) (string, error)
	Restart(context.Context) (string, error)
	ToggleBoot(context.Context) (string, error)
	OpenWeb(context.Context) (string, error)
	AllowPort(context.Context) (string, error)
	BlockPort(context.Context) (string, error)
	SetListen(context.Context, string) (string, error)
	SudoReady() bool
	SudoCommand() *exec.Cmd
	JournalCommand() *exec.Cmd
}

// Tailscale runs the remote-access actions.
type Tailscale interface {
	Toggle(context.Context) (string, error)
	ToggleHTTPS(context.Context) (string, error)
	Login(context.Context) (string, error)
	LoginAgain(context.Context) (string, error)
	CancelLogin(context.Context) (string, error)
	OpenLoginLink(context.Context) (string, error)
	Forget(context.Context) (string, error)
	SetAuthKey(context.Context, string) (string, error)
	ReplaceAuthKey(context.Context, string) (string, error)
	SetName(context.Context, string) (string, error)
}

// Diag runs the Diagnostics window.
type Diag interface {
	Want(on bool)
	ToggleDebug(context.Context) (string, error)
	ExportReport(context.Context) (string, error)
}

// Settings saves and checks the settings.
type Settings interface {
	SetPassword(context.Context, string) (string, error)
	SetStorageFolder(context.Context, string) (string, error)
	SetStorageLimit(context.Context, string) (string, error)
	SetDiskReserve(context.Context, string) (string, error)
	SetTranscode(context.Context, string) (string, error)
	SetJunk(context.Context, string) (string, error)
	SetWebapp(context.Context, string) (string, error)
	SetWorkers(context.Context, string) (string, error)
	EmptyTrash(context.Context) (string, error)
	ResetAll(context.Context) (string, error)
	CheckStorageLimit(string) (system.SpaceCheck, error)
	CheckReserve(string) (system.SpaceCheck, error)
	Limits() (system.StorageLimits, error)
	CheckWorkers(string) error
	Evaluate() system.SystemProfile
	TranscodeChoices() []system.TranscodeChoice
}

// Deps are the services, and Read, which fills the snapshot on every poll.
type Deps struct {
	Service   Service
	Tailscale Tailscale
	Diag      Diag
	Settings  Settings
	Read      func(context.Context) Snapshot
}

// Real wires the dashboard to the real system.
func Real() Deps {
	apiClient := localapi.NewClient(localapi.WithDebugLog(func(format string, args ...any) {
		if diag.IsVerboseDebug() {
			diag.LogDebug("IPC", format, args...)
		}
	}))
	var sampler system.Sampler
	center := diag.Center{API: apiClient}
	settings := system.Settings{
		Vault:             &system.VaultMeter{},
		API:               apiClient,
		ExtraCleanupPaths: []string{auth.SessionKeyPath(), tailscale.DefaultStateDir()},
	}
	return Deps{
		Service:   system.Service{},
		Tailscale: tailscale.Remote{API: apiClient, OpenURL: system.OpenBrowser},
		Diag:      &center,
		Settings:  settings,
		Read: func(ctx context.Context) Snapshot {
			cfg := *config.LoadConfig()
			svc := system.ReadServiceStateWith(ctx, cfg, apiClient)
			ts := tailscale.ReadWith(ctx, cfg, apiClient)
			remote := system.RemoteStatus{
				Err:           ts.Err,
				StalePassword: ts.StalePassword,
				LoginPending:  ts.Service.LoginActive || ts.Service.AuthURL != "",
				Connected:     ts.LoggedIn || ts.Mesh.Connected,
				ServeActive:   ts.Mesh.ServeActive,
			}
			return Snapshot{
				Host:      sampler.Sample(svc.Unit.PID),
				Service:   svc,
				Settings:  settings.ReadSettings(cfg),
				Setup:     system.ReadSetup(cfg, svc, remote),
				Tailscale: ts,
				Diag:      center.Read(ctx, cfg),
			}
		},
	}
}

// Config is the dashboard's configuration: st keeps the user's dashboard
// settings, deps are the services, mp is what the dashboard contains
// (addons.Map() in the application) and startView the views to open at start.
func Config(st dashygotui.Store, deps Deps, mp Map, startView ...string) dashygotui.Config[State] {
	mp.Hooks = append([]Hook{privilegedHook}, mp.Hooks...)
	return dashygotui.Config[State]{
		Title:     "CloudVault",
		Map:       mp,
		Store:     st,
		Initial:   State{Service: deps.Service, Tailscale: deps.Tailscale, Diag: deps.Diag, Settings: deps.Settings},
		Poll:      poll(deps),
		Interval:  time.Second,
		Header:    header,
		StartView: startView,
		AltScroll: true,
		OnUnboundKey: func(_ *Ctx, key string) string {
			return fmt.Sprintf("Nothing on [%s]. Use [Tab] to switch pages, [1-6] for setup, [7-18] for actions, [19-24] for theme, [99], or [q].", key)
		},
	}
}

// Run shows the dashboard and returns why it ended.
func Run(ctx context.Context, st dashygotui.Store, deps Deps, mp Map, startView ...string) (dashygotui.ExitInfo, error) {
	d, err := dashygotui.New(Config(st, deps, mp, startView...))
	if err != nil {
		return dashygotui.ExitInfo{}, fmt.Errorf("building the dashboard: %w", err)
	}
	info, err := d.Run(ctx)
	if err != nil {
		return info, fmt.Errorf("running the dashboard: %w", err)
	}
	return info, nil
}

// poll reads the snapshot through deps and hands the services along.
func poll(deps Deps) func(context.Context) (State, error) {
	return func(ctx context.Context) (State, error) {
		return State{
			Snap:      deps.Read(ctx),
			Service:   deps.Service,
			Tailscale: deps.Tailscale,
			Diag:      deps.Diag,
			Settings:  deps.Settings,
		}, nil
	}
}

// header is the top line: version, host, OS, load and clock.
func header(c *Ctx) []panel.Segment {
	th, h := c.Theme(), c.State().Snap.Host
	return []panel.Segment{
		{Text: th.White.Render("CloudVault v" + config.Version), Prio: 100},
		{Text: th.Cyan.Render(h.Hostname), Prio: 60},
		{Text: th.Muted.Render(fmt.Sprintf("%s (%d Cores)", h.OSName, max(h.Cores, 1))), Prio: 20},
		{Text: th.Muted.Render(fmt.Sprintf("Load: %.2f", h.Load1)), Prio: 40},
		{Text: th.Green.Render(c.Now().Format("15:04:05")), Prio: 80},
	}
}

// sudoTag tags the `sudo -v` run, so privilegedHook knows its result.
const sudoTag = "dashboard.sudo"

// privilegedJob is the action waiting for sudo's password.
type privilegedJob struct {
	tag, pending string
	action       func(context.Context) (string, error)
}

// Privileged runs action as a task tagged tag. When the action needs
// administrator rights (Snap.Service.NeedsSudo) and sudo's credentials are not
// cached, it first hands the terminal to `sudo -v` for the password;
// privilegedHook then runs the action, or reports that sudo was refused.
func (s State) Privileged(c *Ctx, tag, pending string, action func(context.Context) (string, error)) tea.Cmd {
	if !s.Snap.Service.NeedsSudo[tag] || s.Service.SudoReady() {
		return c.RunTask(tag, pending, action)
	}
	*dashygotui.Local[privilegedJob](c, sudoTag) = privilegedJob{tag: tag, pending: pending, action: action}
	return c.Exec(s.Service.SudoCommand(), sudoTag)
}

// privilegedHook continues the action Privileged left waiting for sudo.
var privilegedHook = Hook{
	Result: func(c *Ctx, r dashygotui.TaskResult) (bool, tea.Cmd) {
		if r.Tag != sudoTag {
			return false, nil
		}
		job := dashygotui.Local[privilegedJob](c, sudoTag)
		next := *job
		*job = privilegedJob{}
		switch {
		case next.action == nil:
			return true, nil
		case r.Err != nil:
			c.FlashError("Administrator rights (sudo) were not granted; nothing was changed.")
			return true, nil
		}
		return true, c.RunTask(next.tag, next.pending, next.action)
	},
}
