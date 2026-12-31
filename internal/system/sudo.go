package system

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// Privileged commands. Two ways to run one with sudo:
//
//   - runPrivileged attaches the terminal, so sudo can ask for the password.
//     It is for code that owns the terminal: the installer, the launch checks
//     before the dashboard opens, and the uninstaller after it closed.
//   - runPrivilegedQuiet runs `sudo -n`, never asks, and captures the output.
//     It is for the dashboard's actions, which run while the dashboard owns
//     the terminal; the dashboard makes sure sudo's credentials are cached
//     first (SudoReady, SudoCommand).
//
// Both are variables so tests record or refuse them; TestMain stubs them.
var (
	runPrivileged = func(args ...string) error {
		cmd := exec.Command("sudo", args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return sudoError(cmd.Run(), nil)
	}

	runPrivilegedQuiet = func(args ...string) error {
		out, err := detached(exec.Command("sudo", append([]string{"-n"}, args...)...)).CombinedOutput()
		return sudoError(err, out)
	}

	// sudoReady reports whether sudo can run without asking for a password.
	// Without a sudo there is none to ask for: the action itself says so.
	sudoReady = func() bool {
		err := exec.Command("sudo", "-n", "true").Run()
		return err == nil || errors.Is(err, exec.ErrNotFound)
	}

	// systemctlQuery runs an unprivileged `systemctl <verb> --quiet cloudvault`
	// check (is-active, is-failed, is-enabled).
	systemctlQuery = func(verb string) bool {
		return exec.Command("systemctl", verb, "--quiet", "cloudvault").Run() == nil
	}
)

// detached has cmd run in a process group of its own. A closed terminal ends what
// runs in the group of the dashboard, and a change of the system that is stopped
// halfway may leave a server that nobody can start.
func detached(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

// sudoPrompt is what sudo asks with when the dashboard needs the password.
const sudoPrompt = "CloudVault needs administrator rights (sudo) for this action.\nPassword for %u: "

// SudoCommand is `sudo -v`: run in the terminal, it asks for the password once
// and caches the credentials for the privileged action that follows.
func SudoCommand() *exec.Cmd {
	return exec.Command("sudo", "-v", "-p", sudoPrompt)
}

// sudoError turns a failed command's output into a one-line error.
func sudoError(err error, out []byte) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("sudo is not installed, and CloudVault needs it to change this computer: install it first")
	}
	lines := strings.Split(strings.TrimSpace(string(bytes.TrimSpace(out))), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return errors.New(last)
	}
	return err
}
