package system

// How the steps of the setup stand: each done, still to do, done once and wrong now, or
// deliberately not used.

import (
	"path/filepath"
	"strings"
	"unicode"

	"cloudvault/internal/config"
	"cloudvault/internal/release"
)

// RemoteStatus is the narrow remote-access view ReadSetup evaluates,
// decoupling internal/system from internal/tailscale.
type RemoteStatus struct {
	Err          string
	LoginPending bool
	Connected    bool
	ServeActive  bool
}

// StepState is how far one setup step has got.
type StepState int

// The step states.
const (
	StepDone     StepState = iota // finished
	StepTodo                      // still to do
	StepWrong                     // done once, and something is off now
	StepOptional                  // deliberately not used
	StepUnknown                   // nobody can tell; not a step that is left to do
)

// Step is one setup step with its current state.
type Step struct {
	State  StepState
	Detail string // a few words: "On", "Open", "Not set"
}

// IsDone reports whether the step is finished.
func (s Step) IsDone() bool { return s.State == StepDone }

// IsTodo reports whether the step is still to do.
func (s Step) IsTodo() bool { return s.State == StepTodo }

// IsWrong reports whether the step was done but something is off.
func (s Step) IsWrong() bool { return s.State == StepWrong }

// IsOptional reports whether the step is deliberately not used.
func (s Step) IsOptional() bool { return s.State == StepOptional }

// IsUnknown reports whether nobody can tell how the step stands.
func (s Step) IsUnknown() bool { return s.State == StepUnknown }

// Setup is the checklist.
type Setup struct {
	Password, Storage, Server, Boot, Network, Web, Tools, Remote, Awake Step
}

// ReadSetup works out the checklist from the config and what was probed. fresh says that
// CloudVault had not been set up when the program was started: then nothing was done once,
// and the video tools belong to the setup.
func ReadSetup(cfg config.Config, svc ServiceState, remote RemoteStatus, fresh bool) Setup {
	return Setup{
		Password: passwordStep(cfg),
		Storage:  storageStep(cfg, svc),
		Server:   serverStep(svc),
		Boot:     bootStep(svc),
		Network:  networkStep(svc, fresh),
		Web:      WebStep(cfg.WebappEnabled, svc.Web),
		Tools:    toolsStep(svc.Tools, fresh),
		Remote:   remoteStep(cfg, svc, remote),
		Awake:    awakeStep(svc),
	}
}

// NotSetUp reports whether CloudVault was never set up on this computer: there is no
// password, or neither a service nor a server that was started by hand. It asks nobody who
// may take their time.
func NotSetUp(cfg config.Config) bool {
	service := systemService() || fileExists(packagedUnitPath) || DetectServiceScope() == ScopeUser
	return cfg.MasterPassword == "" || !service && len(serverPIDs()) == 0
}

func passwordStep(cfg config.Config) Step {
	if cfg.MasterPassword == "" {
		return Step{StepTodo, "Not set"}
	}
	return Step{StepDone, "Set"}
}

func storageStep(cfg config.Config, svc ServiceState) Step {
	switch svc.StorageProblem {
	case "":
		return Step{StepDone, ShortPath(cfg.StorageDir, 12)}
	case "not set", "folder missing":
		if !svc.Installed {
			return Step{StepTodo, "Not chosen"} // nothing is missing on a new computer
		}
		return Step{StepTodo, capitalize(svc.StorageProblem)}
	}
	return Step{StepWrong, capitalize(svc.StorageProblem)}
}

func serverStep(svc ServiceState) Step {
	switch {
	case svc.Online && svc.Unit.Active && svc.Pending.Any():
		return Step{StepWrong, "Restart"}
	case svc.Online:
		return Step{StepDone, "On"}
	case svc.StorageGone != "":
		return storageStep(config.Config{}, svc) // it cannot start: say why
	case svc.Unit.Active:
		return Step{StepWrong, "No answer"}
	case svc.Installed:
		return Step{StepWrong, "Off"}
	}
	return Step{StepTodo, "Not installed"}
}

func bootStep(svc ServiceState) Step {
	if svc.Unit.Enabled {
		return Step{StepDone, "On"}
	}
	return Step{StepTodo, "Off"}
}

func networkStep(svc ServiceState, fresh bool) Step {
	switch fw := svc.Firewall; {
	case !svc.OnNetwork:
		return Step{StepOptional, "This PC only"}
	case len(svc.LAN) == 0: // as on a rented server, whose address is not one of a home
		return Step{StepOptional, "No home network"}
	case fw.Blocked() && !fresh:
		return Step{StepWrong, "Firewall closed"}
	case fw.Blocked(), fresh && fw.Ours() != "" && len(fw.Allowed) == 0: // on many systems only root may read that it is shut
		return Step{StepTodo, "Not opened yet"}
	case fw.OtherNetwork:
		return Step{StepWrong, "Other network"}
	case fw.Noted:
		return Step{StepUnknown, "Opened, not checked"}
	case fw.Unknown():
		return Step{StepUnknown, "Not checked"}
	}
	return Step{StepDone, "Open"}
}

// WebStep is how the web app stands: on says whether browsers are let in, and installed is the
// version that is there.
func WebStep(on bool, installed string) Step {
	step := Step{StepTodo, "Not installed"}
	switch installed {
	case release.Web.Version:
		return Step{StepDone, "Installed"}
	case "":
	default:
		step = Step{StepWrong, "Update"} // the one of the CloudVault before
	}
	if !on {
		step.State = StepOptional // nobody uses it
	}
	return step
}

func toolsStep(t Tools, fresh bool) Step {
	switch {
	case len(t.Missing) == 0:
		return Step{StepDone, "Installed"}
	case t.Manager == "":
		return Step{StepOptional, "By hand"}
	case fresh:
		return Step{StepTodo, "Missing"}
	}
	return Step{StepOptional, "Missing"}
}

func awakeStep(svc ServiceState) Step {
	if svc.Awake {
		return Step{StepDone, "Never sleeps"}
	}
	return Step{StepOptional, "Sleeps"}
}

func remoteStep(cfg config.Config, svc ServiceState, remote RemoteStatus) Step {
	switch {
	case remote.Err != "" && svc.Online: // it may run, whatever is saved
		return Step{StepUnknown, "Unknown"}
	case !cfg.TailscaleEnabled:
		return Step{StepOptional, "Off"}
	case remote.Err != "":
		return Step{StepTodo, "Stopped"}
	case !remote.Connected && !remote.LoginPending && cfg.TailscaleLoginMethod != "":
		return Step{StepWrong, "Log in again"} // it was logged in before
	case remote.LoginPending, !remote.Connected:
		return Step{StepTodo, "Log in"}
	case cfg.TailscaleHTTPS && !remote.ServeActive:
		return Step{StepWrong, "No HTTPS"}
	}
	return Step{StepDone, "On"}
}

// ShortPath shortens a path for a badge: the home folder becomes ~, and anything still
// longer than n keeps only its last element, with the disk or folder before it.
func ShortPath(path string, n int) string {
	if path == "" {
		return "not set"
	}
	if home := filepath.Clean(config.GetUserHome()); home != "" && home != "." && home != string(filepath.Separator) {
		if path == home {
			path = "~"
		} else if strings.HasPrefix(path, home+string(filepath.Separator)) {
			path = "~" + strings.TrimPrefix(path, home)
		}
	}
	if len([]rune(path)) <= n {
		return path
	}
	return strings.TrimPrefix(filepath.Join(filepath.Base(filepath.Dir(path)), filepath.Base(path)), "~/")
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}
