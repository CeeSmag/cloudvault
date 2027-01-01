package system

// One action on the service at a time. Starting, stopping and restarting it,
// start at boot, the firewall, a setting that restarts the server, installing,
// uninstalling, and the repairs of a launch all hold one lock while they run.
// Two of them at once undo each other halfway: a stop in the middle of a start
// leaves nobody knowing which of the two won.

import (
	"context"
	"errors"
	"os"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/fsatomic"
)

// errBusy refuses an action while another one is under way.
var errBusy = errors.New("CloudVault is still busy with another action; try again in a moment")

// lockLimit outlasts the slowest action, an update that goes back to the version before.
const lockLimit = 3 * time.Minute

// alone runs action while nothing else acts on the service.
func (s Service) alone(ctx context.Context, action func(context.Context) (string, error)) (string, error) {
	unlock, err := lockActions(ctx, s.Wait)
	if err != nil {
		return "", err
	}
	defer unlock()
	return action(ctx)
}

// act is alone for an action that runs something as root. In the command line, which waits,
// sudo can ask for the password.
func (s Service) act(ctx context.Context, action func(run func(...string) error) (string, error)) (msg string, err error) {
	if !s.Wait {
		return s.alone(ctx, func(context.Context) (string, error) { return action(runPrivilegedQuiet) })
	}
	err = s.withRights(func(run func(...string) error) error {
		msg, err = action(run)
		return err
	})
	return msg, err
}

// withRights is alone for a program that owns the terminal. work runs its
// commands for the whole computer with run. When sudo has to ask for the
// password, the lock is given back for as long as the question stands: nobody
// who wants to stop the service may have to wait for an answer that is perhaps
// never given.
func (s Service) withRights(work func(run func(...string) error) error) error {
	unlock, err := lockActions(context.Background(), s.Wait)
	if err != nil {
		return err
	}
	defer func() { unlock() }()
	asked := false
	var refused error
	return work(func(args ...string) error {
		if !asked && !sudoReady() {
			unlock()
			if runPrivileged("-v", "-p", sudoPrompt) != nil { // sudo has said why
				refused = ErrNoRights
			}
			if unlock, err = lockActions(context.Background(), true); err != nil {
				unlock, refused = func() {}, err
			}
		}
		asked = true
		if refused != nil {
			return refused
		}
		return runPrivileged(args...)
	})
}

// lockActions takes the lock and returns the function that gives it back.
// While another action holds it, it waits, or refuses with errBusy.
//
// Without a usable state folder there is no lock: that must not keep anybody
// from stopping the service.
func lockActions(ctx context.Context, wait bool) (unlock func(), err error) {
	limit := lockLimit
	if !wait {
		limit = 0
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	_ = os.MkdirAll(config.StateDir(), 0o700) // when it fails, so does opening it
	unlock, err = fsatomic.LockDir(ctx, config.StateDir())
	switch {
	case err == nil:
		return unlock, nil
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return nil, errBusy
	}
	debugf("Acting without the lock: %v", err)
	return func() {}, nil
}
