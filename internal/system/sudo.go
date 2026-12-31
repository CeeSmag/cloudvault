package system

import (
	"bytes"
	"errors"
	"io"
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
		cmd := asRoot(nil, args)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return sudoError(cmd.Run(), nil)
	}

	runPrivilegedQuiet = func(args ...string) error {
		out, err := detached(asRoot([]string{"-n"}, args)).CombinedOutput()
		return sudoError(err, out)
	}

	// runPrivilegedTo is runPrivilegedQuiet for a command that takes a while: what it says
	// goes to out as it comes.
	runPrivilegedTo = func(out io.Writer, args ...string) (said string, err error) {
		var all bytes.Buffer
		cmd := detached(asRoot([]string{"-n"}, args))
		cmd.Stdout = io.MultiWriter(out, &all)
		cmd.Stderr = cmd.Stdout
		err = cmd.Run()
		return all.String(), sudoError(err, all.Bytes())
	}

	// sudoReady reports whether sudo can run without asking for a password.
	// Without a sudo there is none to ask for: the action itself says so.
	sudoReady = func() bool {
		err := asRoot([]string{"-n"}, []string{"true"}).Run()
		return err == nil || errors.Is(err, exec.ErrNotFound)
	}

	// systemctlQuery runs an unprivileged `systemctl <verb> --quiet cloudvault`
	// check (is-active, is-failed, is-enabled).
	systemctlQuery = func(verb string) bool {
		return exec.Command("systemctl", verb, "--quiet", "cloudvault").Run() == nil
	}
)

// geteuid is a variable for tests.
var geteuid = os.Geteuid

// asRoot is the command args with the rights of root: with sudo and its flags, or, for root,
// as it is.
func asRoot(flags, args []string) *exec.Cmd {
	if geteuid() == 0 {
		return exec.Command(args[0], args[1:]...)
	}
	cmd := exec.Command("sudo", append(flags, args...)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C") // sudoError reads what it says
	return cmd
}

// detached has cmd run in a process group of its own. A closed terminal ends what
// runs in the group of the dashboard, and a change of the system that is stopped
// halfway may leave a server that nobody can start.
func detached(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

// sudoPrompt is what sudo asks with when the dashboard needs the password. %p is whose it is:
// on openSUSE that of root.
const sudoPrompt = "CloudVault needs administrator rights (sudo) for this action.\nPassword for %p: "

// SudoCommand is `sudo -v`: run in the terminal, it asks for the password once
// and caches the credentials for the privileged action that follows.
func SudoCommand() *exec.Cmd {
	return exec.Command("sudo", "-v", "-p", sudoPrompt)
}

// ErrNoRights is that sudo -v has failed. It does not tell which of the two it was.
var ErrNoRights = errors.New("the password of this computer was not given, or this account may not use sudo")

var errAsksAgain = errors.New("this computer wants its password again, which cannot be typed here. If it asks for it every time, " +
	"use a terminal: cloudvault start and cloudvault service boot on do the same there, and ask each time")

// sudoError turns a failed command's output into a one-line error.
func sudoError(err error, out []byte) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, exec.ErrNotFound) && geteuid() != 0 {
		return errors.New("sudo is not installed, and CloudVault needs it to change this computer: install it first")
	}
	lines := strings.Split(strings.TrimSpace(string(bytes.TrimSpace(out))), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	switch {
	case last == "":
		return err
	case strings.HasPrefix(last, "sudo: ") && strings.HasSuffix(last, " is required"): // a password, or that somebody types it
		return errAsksAgain
	}
	return errors.New(last)
}
