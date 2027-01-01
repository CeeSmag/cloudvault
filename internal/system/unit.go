package system

// Installing the systemd unit, and the low-level service control the
// dashboard's actions build on: stop and check, boot on/off, the sudo-free
// restart (SIGUSR1), and stopping stray server processes.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/rows"
	"cloudvault/internal/termstyle"
)

// Reading and signalling the service (variables so tests never touch the
// real one; TestMain stubs them).
var (
	serviceStatus = CloudVaultServiceStatus
	serviceOnline = func(addr string) bool { online, _ := CloudVaultOnline(addr); return online }
	// serviceVersion is the version of the CloudVault of this account that answers, "" for none.
	serviceVersion = func(addr string) string {
		version, _ := cloudVaultAnswers(addr)
		if anothersPort(ListenPort(addr)) {
			return ""
		}
		return version
	}
	signalProcess = func(pid int, sig syscall.Signal) error { return syscall.Kill(pid, sig) }
	// serverPIDs lists standalone `cloudvault --server` or `serve` processes of the current user.
	serverPIDs = func() []int {
		return listServerPIDs("/proc", os.Getpid(), uint32(os.Geteuid()))
	}
)

// listServerPIDs scans procRoot for `cloudvault ... --server` processes owned
// by wantUID (pure Go, no external pgrep dependency).
func listServerPIDs(procRoot string, self int, wantUID uint32) []int {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 1 || pid == self {
			continue
		}
		procDir := filepath.Join(procRoot, e.Name())
		info, err := os.Stat(procDir)
		if err != nil {
			continue
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid != wantUID {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(procDir, "cmdline"))
		if err != nil {
			continue
		}
		args := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
		if len(args) >= 2 && filepath.Base(args[0]) == "cloudvault" && (args[1] == "serve" || slices.Contains(args[1:], "--server")) {
			pids = append(pids, pid)
		}
	}
	return pids
}

// installUnit writes the cloudvault unit (running the installed copy),
// reloads systemd and adds the tray to the user's login.
func installUnit(cfg config.Config, run func(...string) error, out io.Writer) error {
	if err := cmp.Or(othersService(), portProblem(cfg)); err != nil {
		return err
	}
	currentUser, err := resolveTargetUser()
	if err != nil {
		return err
	}
	if _, err := SyncInstalledBinary(CurrentExecutable()); err != nil {
		paintf(out, termstyle.Yellow, "Warning: %v", err)
	}
	realExe := installedOrCurrent()
	if realExe == "" {
		return errors.New("unable to detect the executable path")
	}

	chownUnderSudo(currentUser, config.ConfigFilePath(), realExe)

	unit := ServiceUnit(buildServiceUnitParams(currentUser, realExe))
	tmpFile, err := writeTempServiceUnit(unit)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmpFile) }()

	userHome := config.GetUserHome()
	if os.Geteuid() == 0 && os.Getenv("SUDO_USER") != "" {
		userHome = currentUser.HomeDir
	}
	if err := finalizeUnitInstall(tmpFile, userHome, realExe, currentUser, run, out); err != nil {
		return err
	}
	if os.Geteuid() != 0 || os.Getenv("SUDO_USER") == "" { // else it would be root's
		if err := addCommand(out); err != nil {
			paintf(out, termstyle.Yellow, "Warning: could not add the command cloudvault: %v", err)
		}
	}
	return nil
}

func resolveTargetUser() (*user.User, error) {
	currentUser, err := user.Current()
	if err != nil {
		return nil, fmt.Errorf("unable to detect current user: %w", err)
	}
	if sudoUser := os.Getenv("SUDO_USER"); sudoUser != "" {
		u, err := user.Lookup(sudoUser)
		if err != nil {
			return nil, fmt.Errorf("this computer does not say who %s is. Start CloudVault without sudo: %w", sudoUser, err)
		}
		return u, nil
	}
	return currentUser, nil
}

func buildServiceUnitParams(currentUser *user.User, realExe string) ServiceUnitParams {
	workDir := currentUser.HomeDir
	if workDir == "" {
		workDir = config.GetUserHome()
	}
	if workDir == "" || workDir == "/home" {
		workDir = "/home/" + currentUser.Username
	}
	groupName := currentUser.Gid // an account that is not in /etc/passwd may have no group of its name
	if g, err := user.LookupGroupId(currentUser.Gid); err == nil && g.Name != "" {
		groupName = g.Name
	}
	xdg := func(name string) string {
		raw := strings.TrimSpace(os.Getenv(name))
		if !filepath.IsAbs(raw) || os.Geteuid() == 0 && os.Getenv("SUDO_USER") != "" { // else it would be root's
			return ""
		}
		return filepath.Clean(raw)
	}
	return ServiceUnitParams{
		User:          currentUser.Username,
		Group:         groupName,
		WorkDir:       workDir,
		Home:          currentUser.HomeDir,
		XDGConfigHome: xdg("XDG_CONFIG_HOME"),
		XDGDataHome:   xdg("XDG_DATA_HOME"),
		XDGStateHome:  xdg("XDG_STATE_HOME"),
		Executable:    realExe,
	}
}

func chownUnderSudo(currentUser *user.User, paths ...string) {
	if os.Geteuid() != 0 || os.Getenv("SUDO_USER") == "" {
		return
	}
	uid, uErr := strconv.Atoi(currentUser.Uid)
	gid, gErr := strconv.Atoi(currentUser.Gid)
	if uErr != nil || gErr != nil {
		return
	}
	for _, p := range paths {
		_ = os.Chown(p, uid, gid) // best effort: preserve SUDO_USER ownership
	}
}

func writeTempServiceUnit(unit string) (string, error) {
	tmp, err := os.CreateTemp("", "cloudvault-*.service")
	if err != nil {
		return "", fmt.Errorf("writing the temporary service file: %w", err)
	}
	tmpFile := tmp.Name()
	cleanup := func(msg string, err error) (string, error) {
		_ = tmp.Close()
		_ = os.Remove(tmpFile)
		return "", fmt.Errorf(msg+": %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		return cleanup("setting permissions on temporary service file", err)
	}
	if _, err := tmp.WriteString(unit); err != nil {
		return cleanup("writing the temporary service file", err)
	}
	if err := tmp.Sync(); err != nil {
		return cleanup("syncing the temporary service file", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpFile)
		return "", fmt.Errorf("writing the temporary service file: %w", err)
	}
	return tmpFile, nil
}

func finalizeUnitInstall(tmpFile, userHome, realExe string, currentUser *user.User, run func(...string) error, out io.Writer) error {

	fmt.Fprintf(out, "Configuring systemd service for user '%s' (UID %s)...\n", currentUser.Username, currentUser.Uid)
	if err := run("install", "-m", "0644", tmpFile, serviceUnitPath); err != nil {
		return fmt.Errorf("installing the service file: %w", err)
	}
	if err := run("systemctl", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload failed: %w", err)
	}

	// Desktop users get a tray icon showing whether the server is running.
	uid, gid := -1, -1
	if os.Geteuid() == 0 {
		uid, _ = strconv.Atoi(currentUser.Uid) // numeric on Linux; -1 keeps the owner
		gid, _ = strconv.Atoi(currentUser.Gid)
	}
	if err := installTrayAutostart(userHome, realExe, uid, gid); err != nil {
		paintf(out, termstyle.Yellow, "Warning: could not add the tray to your login: %v", err)
	} else if os.Geteuid() != 0 {
		startTrayNow(realExe)
	}
	return nil
}

// InstallService installs the unit and enables and starts it, asking for the
// sudo password on the terminal. It is the installer's last step. Without a master
// password the server cannot run: the next launch, which asks for one, starts it.
func InstallService(cfg config.Config, out io.Writer) error {
	return Service{Wait: true}.withRights(func(run func(...string) error) error { return installService(cfg, run, out) })
}

func installService(cfg config.Config, run func(...string) error, out io.Writer) error {
	if err := installUnit(cfg, run, out); err != nil {
		return fmt.Errorf("installing the systemd unit: %w", err)
	}
	enable := []string{"systemctl", "enable", "--now", "cloudvault"}
	if cfg.MasterPassword == "" {
		enable = []string{"systemctl", "enable", "cloudvault"}
		if err := markResume(); err != nil {
			return err
		}
		fmt.Fprintln(out, "CloudVault starts as soon as you have chosen its password in the dashboard.")
	}
	if err := run(enable...); err != nil {
		return fmt.Errorf("enabling the service: %w", err)
	}
	return nil
}

// stopAndCheck stops the service (never disabling startup at boot) and
// reports whether CloudVault stopped answering.
func stopAndCheck(cfg config.Config, scope ServiceScope, run func(...string) error) (bool, error) {
	if err := scope.systemctl(run, "stop"); err != nil {
		return false, fmt.Errorf("systemctl stop failed: %w", err)
	}
	stopStrayServers()
	time.Sleep(stopSettle)
	return !serviceOnline(cfg.ListenAddr), nil
}

// stopSettle is how long a stopped service gets before it is checked.
var stopSettle = 500 * time.Millisecond

// stopStrayServers ends standalone `cloudvault --server` processes owned by the
// current user (started outside systemd). Signalling directly without sudo
// avoids a root PID-reuse TOCTOU race.
func stopStrayServers() {
	self := os.Getpid()
	for _, pid := range serverPIDs() {
		if pid != self && pid > 1 {
			// Best effort: a process that is already gone needs no signal.
			_ = signalProcess(pid, syscall.SIGTERM)
		}
	}
}

// setBoot turns start-at-boot on or off, installing the unit first when needed.
func setBoot(cfg config.Config, run func(...string) error, on bool) (string, error) {
	if !on {
		if err := ScopeSystem.systemctl(run, "disable"); err != nil {
			return "", fmt.Errorf("could not disable the startup service: %w", err)
		}
		return "Off: somebody has to start your cloud by hand after a reboot.", nil
	}
	if !systemService() {
		if err := installUnit(cfg, run, io.Discard); err != nil {
			return "", fmt.Errorf("could not install the service: %w", err)
		}
	}
	if err := run("systemctl", "enable", "cloudvault"); err != nil {
		return "", fmt.Errorf("could not enable the startup service: %w", err)
	}
	return "On: your cloud starts by itself when this computer does.", nil
}

// Restarting the server without sudo. The service runs as the same user as
// the dashboard, and a process may signal another of its own user, so the
// dashboard sends the server SIGUSR1: it shuts down cleanly and exits with
// code 75, and systemd (Restart=on-failure) starts it again. No password, no
// system file changed. When that cannot work (the service is stopped, the
// signal is refused, the process does not go away) the restart falls back to
// sudo systemctl restart.

// errNoSelfRestart means the server could not be asked to restart itself; the
// sudo restart is the way left.
var errNoSelfRestart = errors.New("the server cannot restart itself")

// errNotStopped is the errNoSelfRestart of a server that was asked and goes on: it is too old to
// know the request, or stuck. The sudo restart still works.
var errNotStopped = fmt.Errorf("%w: it did not stop in time", errNoSelfRestart)

// errNotBack means that a restart has ended without a server.
var errNotBack = errors.New("CloudVault stopped for the restart and has not come back: nobody can reach it now. " +
	rows.Diagnostics + " says why; " + rows.Start + " tries again")

// restartServer has the server start again with the saved settings: it asks it
// to, or uses systemctl through run when it cannot. A server that could not start again is
// left running.
func restartServer(ctx context.Context, cfg config.Config, scope ServiceScope, run func(...string) error) error {
	if err := startProblem(cfg); err != nil {
		return fmt.Errorf("CloudVault was not stopped, because it could not start again: %w", err)
	}
	ran, err := serviceOnline(cfg.ListenAddr), errNoSelfRestart
	if scope == DetectServiceScope() { // the one that serviceStatus speaks of
		err = selfRestart(cfg, TaskOutput(ctx), "Stop your cloud", "Start it again")
	}
	if !errors.Is(err, errNoSelfRestart) {
		return err
	}
	err = scope.systemctl(run, "restart")
	switch {
	case err == nil:
		return nil
	case ran && !serviceOnline(cfg.ListenAddr):
		return fmt.Errorf("%w (%w)", errNotBack, err)
	}
	return fmt.Errorf("your cloud did not restart: %w", err)
}

// startProblem says why a server would refuse to start with the saved settings,
// and is nil when nothing is known to speak against it.
func startProblem(cfg config.Config) error {
	if _, err := config.Load(); err != nil {
		return err
	}
	if cfg.MasterPassword == "" {
		return errors.New("there is no master password. Set one first: " + rows.Password)
	}
	if what := storageProblem(cfg.StorageDir); what == "not a folder" || what == "cannot be read" {
		return fmt.Errorf("the folder for your files is no use (%s). Choose another one (%s): %s", what, rows.Folder, cfg.StorageDir)
	}
	st, err := openStorage(cfg) // as the server will
	if err != nil {
		return err
	}
	_ = st.Close()
	return portProblem(cfg)
}

// portProblem says why the server could not have its port.
func portProblem(cfg config.Config) error {
	ln, err := listenProbe("tcp", cfg.ListenAddr)
	switch {
	case err == nil:
		return ln.Close()
	case errors.Is(err, syscall.EACCES) && runningListenAddr() == "":
		return nil // the service may be allowed what this program is not
	case errors.Is(err, syscall.EADDRINUSE) && (serviceStatus().Active || len(serverPIDs()) > 0) && runningListenAddr() == "":
		return nil // it is the server's own, which has not said where it listens
	}
	return CheckListenAddr(cfg.ListenAddr)
}

// restartTiming bounds the self-restart (a variable so tests do not wait).
var restartTiming = struct {
	poll time.Duration
	// stopWithin covers the server's wait in its first 15 s (so systemd does
	// not give up on a unit restarted too often) plus its clean shutdown.
	stopWithin time.Duration
	// upWithin covers systemd's RestartSec (5 s) and the start-up.
	upWithin time.Duration
	// settle is how long a new version has to serve before the one of before goes.
	settle time.Duration
}{poll: 250 * time.Millisecond, stopWithin: 25 * time.Second, upWithin: 30 * time.Second, settle: 10 * time.Second}

// canSelfRestart reports whether the running service can be asked to
// restart itself, so no sudo is needed.
func canSelfRestart(st ServiceStatus) bool { return st.Active && st.PID > 0 }

// selfRestart asks the running service to restart itself and waits until a new
// process answers. errNoSelfRestart means nothing happened. out is told of it by the
// names in steps: one for all of it, or one for the stop and one for the start.
func selfRestart(cfg config.Config, out io.Writer, steps ...string) error {
	st := serviceStatus()
	if !canSelfRestart(st) {
		return errNoSelfRestart
	}
	if err := signalProcess(st.PID, syscall.SIGUSR1); err != nil {
		return fmt.Errorf("%w: %w", errNoSelfRestart, err)
	}
	termstyle.Step(out, steps[0], steps[1:]...)
	fmt.Fprintln(out, "This takes up to a minute.")
	if !waitFor(restartTiming.stopWithin, func() bool { return serviceStatus().PID != st.PID }) {
		return errNotStopped
	}
	for _, start := range steps[1:] {
		termstyle.Step(out, start)
	}
	if !waitFor(restartTiming.upWithin, func() bool { return serviceOnline(cfg.ListenAddr) }) {
		return errNotBack
	}
	return nil
}

// waitFor polls ok until it is true or d has passed.
func waitFor(d time.Duration, ok func() bool) bool {
	deadline := time.Now().Add(d)
	for {
		if ok() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(restartTiming.poll)
	}
}
