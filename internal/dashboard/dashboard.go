// Package dashboard is the frame of CloudVault's terminal dashboard: the state
// it shows, the poll that fills it, the header, how a row stands and what rights
// an action needs, and the short type names the feature files use. What the dashboard
// contains, and where, is the map in addons/addons.go; main passes it in.
// This package never imports addons, and it holds no application logic: what
// CloudVault knows and does lives in the domain packages, reached through the
// services on State.
package dashboard

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/chart"
	"github.com/CeeSmag/dashygotui/logs"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/stdaddons"
	"github.com/CeeSmag/dashygotui/steps"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/diag"
	"cloudvault/internal/release"
	"cloudvault/internal/rows"
	"cloudvault/internal/system"
	"cloudvault/internal/tailscale"
)

// The library's types for this State, and what the lists of the features are made of:
// short names for the feature files and the map.
type (
	Map          = dashygotui.Map[State]
	Page         = dashygotui.Page[State] // a tab, or a window when it is a row of a panel
	Panel        = dashygotui.Panel[State]
	Hotkey       = dashygotui.Hotkey[State]
	Addon        = dashygotui.Addon[State]
	Ctx          = dashygotui.Context[State]
	Option       = dashygotui.Option[State]
	Job          = stdaddons.Job[State] // work that takes a while, or must not be stopped halfway
	Steps        = steps.List[State]    // things to be done in order, in a window of their own
	Widget       = dashygotui.Widget[State]
	View         = dashygotui.View[State]
	Modal        = dashygotui.Modal[State]
	Shortcut     = dashygotui.Shortcut[State]
	Table[R any] = dashygotui.Table[State, R]

	Place    = system.Place // a folder that the files could be kept in
	LogEntry = diag.LogEntry
	Check    = diag.DoctorCheckItem
	Stream   = diag.ActiveStreamInfo
	Advice   = system.Advice // one thing to tell the owner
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
	Diag      diag.Snapshot        // filled only while Health and Logs is open
}

// State is what every feature sees: the latest snapshot, and the services
// whose methods the features call.
type State struct {
	Snap      Snapshot
	Advice    []Advice // what to do, as Snap says
	Service   Service
	Tailscale Tailscale
	Diag      Diag
	Settings  Settings
	Read      func(context.Context) (Snapshot, error) // looks again, for what cannot wait for the next Snap
	Installed string                                  // what a new version says first, only before the first Snap
}

// Service starts, stops and configures the CloudVault service.
type Service interface {
	Start(context.Context) (string, error)
	Stop(context.Context) (string, error)
	StopForExit(context.Context) (string, error)
	Restart(context.Context) (string, error)
	SetBoot(ctx context.Context, on bool) (string, error)
	OpenWeb(context.Context) (string, error)
	AllowPort(context.Context) (string, error)
	BlockPort(context.Context) (string, error)
	SetListen(context.Context, string) (string, error)
	InstallTools(context.Context, system.Tools) (string, error)
	KeepAwake(ctx context.Context, on bool) (string, error)
	LookForUpdate(context.Context) (string, error)
	InstallUpdate(ctx context.Context, version string) (string, error)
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
	OpenLoginLink(context.Context) (string, error)
	Forget(context.Context) (string, error)
	SetAuthKey(context.Context, string) (string, error)
	ReplaceAuthKey(context.Context, string) (string, error)
	SetName(context.Context, string) (string, error)
}

// Diag runs the window Health and Logs.
type Diag interface {
	Want(on bool)
	ToggleDebug(context.Context) (string, error)
	ExportReport(context.Context) (string, error)
}

// Settings saves and checks the settings.
type Settings interface {
	SetPassword(context.Context, string) (string, error)
	SetStorageFolder(context.Context, string) (string, error)
	MakeStorageFolder(context.Context, string) (string, error)
	StoragePlaces() []system.Place
	SetStorageLimit(context.Context, string) (string, error)
	SetDiskReserve(context.Context, string) (string, error)
	SetTranscode(context.Context, string) (string, error)
	SetJunk(context.Context, string) (string, error)
	SetWebapp(context.Context, string) (string, error)
	InstallWebapp(context.Context) (string, error)
	RemoveWebapp(context.Context) (string, error)
	SetUpdateCheck(context.Context, string) (string, error)
	SetWorkers(context.Context, string) (string, error)
	SetTrashDays(context.Context, string) (string, error)
	EmptyTrash(context.Context) (string, error)
	ResetAll(context.Context) (string, error)
	TranscodeChoices() []system.TranscodeChoice
}

// Setter is a method of Settings that saves a value, such as Settings.SetJunk. Its
// Save is what the row of a setting takes.
type Setter func(Settings, context.Context, string) (string, error)

// Save saves value with set.
func (set Setter) Save(ctx context.Context, s State, value string) (string, error) {
	return set(s.Settings, ctx, value)
}

// Deps are the services, and Read, which fills the snapshot on every poll.
type Deps struct {
	Version   string
	Service   Service
	Tailscale Tailscale
	Diag      Diag
	Settings  Settings
	Read      func(context.Context) (Snapshot, error)
	Installed string // what a new version says first, "" for any other
}

// Config is the dashboard's configuration: st keeps the user's dashboard
// settings, deps are the services, mp is what the dashboard contains
// (addons.Map() in the application) and startView the views to open at start.
func Config(st dashygotui.Store, deps Deps, mp Map, startView ...string) dashygotui.Config[State] {
	return dashygotui.Config[State]{
		Title:     "CloudVault",
		Map:       mp,
		Store:     st,
		Initial:   State{Advice: []Advice{{What: "Looking..."}}, Service: deps.Service, Tailscale: deps.Tailscale, Diag: deps.Diag, Settings: deps.Settings, Read: deps.Read, Installed: deps.Installed},
		Poll:      poll(deps),
		Interval:  time.Second,
		Header:    header(deps.Version),
		StartView: startView,
		AltScroll: true,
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
		snap, err := deps.Read(ctx)
		if err != nil {
			return State{}, err // the dashboard keeps what it shows, and says why
		}
		if snap.Service.StorageGone != "" { // what was measured is not how it is
			snap.Settings.Vault, snap.Settings.Disk, snap.Settings.RoomBytes = system.Vault{}, system.Disk{}, -1
		}
		return State{
			Snap:      snap,
			Advice:    system.ReadAdvice(snap.Service, snap.Settings, snap.Setup),
			Service:   deps.Service,
			Tailscale: deps.Tailscale,
			Diag:      deps.Diag,
			Settings:  deps.Settings,
			Read:      deps.Read,
		}, nil
	}
}

// header is the top line: whether the cloud runs, host, version and clock. A new version stands
// beside the one of now, and at 80 columns the host makes room for it.
func header(version string) func(*Ctx) []panel.Segment {
	if version == "" {
		version = "dev"
	}
	return func(c *Ctx) []panel.Segment {
		th, u, prio := c.Theme(), c.State().Snap.Service.Update, 40
		versions := th.Muted.Render("v" + cmp.Or(u.Now, version))
		if u.Told() != "" {
			versions, prio = versions+th.Muted.Render(", ")+th.Amber.Render("new: "+u.New), 85
		}
		return slices.DeleteFunc([]panel.Segment{
			{Text: th.White.Render("CloudVault"), Prio: 100},
			{Text: c.StatusBadge(c.State().Running(c)), Prio: 90},
			{Text: th.Cyan.Render(c.State().Snap.Host.Hostname), Prio: 60},
			{Text: versions, Prio: prio},
			{Text: th.Green.Render(c.Now().Format("15:04:05")), Prio: 80},
		}, func(s panel.Segment) bool { return text.Width(s.Text) == 0 }) // not known yet
	}
}

// IsRoot reports whether root runs the dashboard, who has all rights (a variable for tests).
var IsRoot = func() bool { return os.Geteuid() == 0 }

// The rest is what the rows ask of the state.

// Rights is nil when action (system.Act...) needs no password now. Otherwise it has
// sudo ask for one in the terminal, and the action comes after that.
func (s State) Rights(action string) error {
	if !s.Snap.Service.NeedsSudo[action] || s.Service.SudoReady() {
		return nil
	}
	return &dashygotui.RunFirst{Cmd: s.Service.SudoCommand(), Refused: "Nothing was changed: " + system.ErrNoRights.Error() + "."}
}

// Running says whether the cloud runs. Before the first look, and when the last
// one failed, nobody knows.
func (s State) Running(c *Ctx) dashygotui.Status {
	if !c.Ready() || c.Err() != nil {
		return dashygotui.Status{}
	}
	if s.Snap.Service.Online {
		return dashygotui.Status{Tone: dashygotui.ToneGood, Text: "Running"} // also when it waits for a restart
	}
	if s.Stopped() && s.Snap.Setup.Server.Detail == "Off" {
		return dashygotui.Status{Tone: dashygotui.ToneDanger, Text: "Stopped"} // the row is a switch, and has less room
	}
	return s.Step(s.Snap.Setup.Server)
}

// RestartNow asks for the restart that a setting waits for, now that it is saved in row. A server
// that uses it already needs none, nor does a stopped one, and without its folder it would not
// start again. In the window Set Up, where no row has a number, a step of its own restarts it.
//
//dashygotui:gap GAPS.md#which-window-is-open
func (s State) RestartNow(c *Ctx, row string) tea.Cmd {
	if !strings.HasPrefix(c.RowRef(row), "[") {
		return nil
	}
	var now Snapshot
	return c.RunTask("restart.now", "", func(ctx context.Context) (_ string, err error) {
		now, err = s.Read(ctx)
		return "", err
	}, func(c *Ctx, _ dashygotui.TaskResult) tea.Cmd {
		waits := now.Service.Pending
		if svc := now.Service; !svc.Online || svc.StorageProblem != "" || !waits.Listen && !waits.StorageDir && !waits.Password && !waits.Locked {
			return nil
		}
		return c.Ask(&modal.Confirm[State]{Title: "Restart Now?", Accept: "Restart now", Lines: []string{
			"It is saved, and in use once your cloud has restarted. That takes some seconds, and cuts off what is being uploaded or watched now."}},
			func(c *Ctx) tea.Cmd { return c.RunRow("restart") })
	})
}

// Privileged is do after the Rights for action, for what is not the Work of a Job.
func (s State) Privileged(action string, do func(context.Context) (string, error)) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		err := s.Rights(action)
		if first, ok := errors.AsType[*dashygotui.RunFirst](err); ok {
			first.Then = do // and not Rights again: sudo may not remember the password
		}
		if err != nil {
			return "", err
		}
		return do(ctx)
	}
}

// Stopped reports whether the service is known to be stopped: one that runs and does
// not answer is not, and before the first look nobody knows.
func (s State) Stopped() bool {
	svc := s.Snap.Service
	return svc.NeedsSudo != nil && !svc.Online && !svc.Unit.Active
}

// Step is how a step of the setup stands. Before the first look a step has no words,
// and must not look done; one that nobody can tell about is only said.
func (State) Step(st system.Step) dashygotui.Status {
	switch {
	case st.Detail == "":
		return dashygotui.Status{}
	case st.IsUnknown():
		return dashygotui.Status{Text: "? " + st.Detail}
	}
	tones := map[system.StepState]dashygotui.Tone{system.StepDone: dashygotui.ToneGood, system.StepTodo: dashygotui.ToneDanger,
		system.StepWrong: dashygotui.ToneWarn, system.StepOptional: dashygotui.ToneMuted}
	return dashygotui.Status{Tone: tones[st.State], Text: st.Detail}
}

// Applied is how a setting with this value stands; waits says that the running server
// does not use it yet. That comes first: at 80 columns a row has room for a word.
func (State) Applied(value string, waits bool) dashygotui.Status {
	if waits {
		return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: "Restart, then " + value}
	}
	return dashygotui.Status{Text: value}
}

// OnOff is Applied for a switch.
func (s State) OnOff(on, waits bool) dashygotui.Status {
	if on && !waits {
		return dashygotui.Status{Tone: dashygotui.ToneGood, Text: "On"}
	}
	return s.Applied(map[bool]string{true: "On", false: "Off"}[on], waits)
}

// WebSource says where the web app comes from, and how large it is.
func (State) WebSource() string { return release.WebSource() }

// Word is "on" or "off", which is how a switch is saved.
func (State) Word(on bool) string { return map[bool]string{true: "on", false: "off"}[on] }

// Verdict is how the health report, or one test of it, has ended.
func (State) Verdict(word string) dashygotui.Status {
	return map[string]dashygotui.Status{
		"HEALTHY": {Tone: dashygotui.ToneGood, Text: "Healthy"}, "PASS": {Tone: dashygotui.ToneGood, Text: "Good"},
		"DEGRADED": {Tone: dashygotui.ToneWarn, Text: "Small problem"}, "WARN": {Tone: dashygotui.ToneWarn, Text: "Small problem"},
		"CRITICAL": {Tone: dashygotui.ToneDanger, Text: "Serious problem"}, "FAIL": {Tone: dashygotui.ToneDanger, Text: "Does not work"},
	}[word]
}

// Named is message with the rows in it as the user sees them, where the library does
// not see to that: in a widget or a pop-up.
func (State) Named(c *Ctx, message string) string { return rows.Named(message, c.RowRef) }

// Probe turns the diagnostics on until the function it returns is called.
func (s State) Probe() func() {
	s.Diag.Want(true)
	return func() { s.Diag.Want(false) }
}

// Busy is the badge of a widget that shows a traffic of so many bytes per second.
func (State) Busy(c *Ctx, rate float64) string {
	switch {
	case !c.Ready():
		return ""
	case rate > 1024:
		return c.StatusBadge(dashygotui.Status{Tone: dashygotui.ToneGood, Text: "Busy"})
	}
	return c.StatusBadge(dashygotui.Status{Text: "Quiet"})
}

// Graph is the history of two rates, with up above the axis and down below it.
func (State) Graph(c *Ctx, up, down string) *chart.DualStream {
	return dashygotui.LocalWith(c, "graph."+up, func() *chart.DualStream {
		return chart.NewDualStream(up, down, chart.StreamOpts{Capacity: 240, Format: text.RateShort})
	})
}
