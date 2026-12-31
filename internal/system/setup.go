package system

// The first-time setup checklist: six steps, each done, still to do, done but
// wrong, or deliberately not used.

import (
	"path/filepath"
	"strings"
	"unicode"

	"cloudvault/internal/config"
)

// RemoteStatus is the narrow remote-access view ReadSetup evaluates,
// decoupling internal/system from internal/tailscale.
type RemoteStatus struct {
	Err           string
	StalePassword bool
	LoginPending  bool
	Connected     bool
	ServeActive   bool
}

// StepState is how far one setup step has got.
type StepState int

// The step states.
const (
	StepDone     StepState = iota // finished
	StepTodo                      // still to do
	StepWrong                     // done, but something is off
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
	Password, Storage, Server, Boot, Network, Remote Step
}

// Steps lists the steps in order.
func (s Setup) Steps() []Step {
	return []Step{s.Password, s.Storage, s.Server, s.Boot, s.Network, s.Remote}
}

// Ready counts the steps that need no further attention, out of all of which that is known.
func (s Setup) Ready() (ok, total int) {
	for _, st := range s.Steps() {
		if st.IsDone() || st.IsOptional() {
			ok++
		}
		if !st.IsUnknown() {
			total++
		}
	}
	return ok, total
}

// ReadSetup works out the checklist from the config and what was probed.
func ReadSetup(cfg config.Config, svc ServiceState, remote RemoteStatus) Setup {
	return Setup{
		Password: passwordStep(cfg, remote),
		Storage:  storageStep(cfg, svc),
		Server:   serverStep(svc),
		Boot:     bootStep(svc),
		Network:  networkStep(svc),
		Remote:   remoteStep(cfg, svc, remote),
	}
}

func passwordStep(cfg config.Config, remote RemoteStatus) Step {
	switch {
	case cfg.MasterPassword == "":
		return Step{StepTodo, "Not set"}
	case remote.StalePassword:
		return Step{StepWrong, "Restart"}
	}
	return Step{StepDone, "Set"}
}

func storageStep(cfg config.Config, svc ServiceState) Step {
	switch svc.StorageProblem {
	case "":
		return Step{StepDone, ShortPath(cfg.StorageDir, 12)}
	case "not set", "folder missing":
		return Step{StepTodo, capitalize(svc.StorageProblem)}
	}
	return Step{StepWrong, capitalize(svc.StorageProblem)}
}

func serverStep(svc ServiceState) Step {
	switch {
	case svc.Online:
		return Step{StepDone, "On"}
	case svc.StorageGone != "":
		return storageStep(config.Config{}, svc) // it cannot start: say why
	case svc.Unit.Active:
		return Step{StepWrong, "No answer"}
	}
	return Step{StepTodo, "Off"}
}

func bootStep(svc ServiceState) Step {
	if svc.Unit.Enabled {
		return Step{StepDone, "On"}
	}
	return Step{StepTodo, "Off"}
}

func networkStep(svc ServiceState) Step {
	switch {
	case !svc.OnNetwork:
		return Step{StepOptional, "This PC only"}
	case svc.Firewall.Blocked() && len(svc.LAN) == 0: // on purpose, as on a rented server
		return Step{StepOptional, "Firewall closed"}
	case svc.Firewall.Blocked():
		return Step{StepWrong, "Firewall closed"}
	case svc.Firewall.Unknown():
		return Step{StepUnknown, "Not checked"}
	case svc.Firewall.OtherNetwork:
		return Step{StepWrong, "Other network"}
	}
	return Step{StepDone, "Open"}
}

func remoteStep(cfg config.Config, svc ServiceState, remote RemoteStatus) Step {
	switch {
	case remote.Err != "" && svc.Online: // it may run, whatever is saved
		return Step{StepUnknown, "Unknown"}
	case !cfg.TailscaleEnabled:
		return Step{StepOptional, "Off"}
	case remote.Err != "":
		return Step{StepTodo, "Stopped"}
	case remote.LoginPending, !remote.Connected:
		return Step{StepTodo, "Log in"}
	case cfg.TailscaleHTTPS && !remote.ServeActive:
		return Step{StepWrong, "No HTTPS"}
	}
	return Step{StepDone, "On"}
}

// ShortPath shortens a path for a badge: the home folder becomes ~, and
// anything still longer than n keeps only its last element.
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
	return filepath.Base(path)
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}
