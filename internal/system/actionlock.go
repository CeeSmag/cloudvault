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
	"syscall"
	"time"

	"cloudvault/internal/config"
)

// errBusy refuses an action while another one is under way.
var errBusy = errors.New("CloudVault is still busy with another action; try again in a moment")

const (
	// lockPoll is how often a waiting action looks again.
	lockPoll = 200 * time.Millisecond
	// lockLimit outlasts the slowest action, a restart that ends up with sudo.
	lockLimit = 90 * time.Second
)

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
// The lock is a flock on the state folder itself: it holds between the
// dashboard and the command line, leaves no file behind, and ends with the
// program that holds it, however that ends. Without a usable folder there is
// no lock: that must not keep anybody from stopping the service.
func lockActions(ctx context.Context, wait bool) (unlock func(), err error) {
	dir := config.StateDir()
	_ = os.MkdirAll(dir, 0o700) // when it fails, so does opening it
	f, err := os.Open(dir)
	if err != nil {
		debugf("Acting without the lock: %v", err)
		return func() {}, nil
	}
	unlock = func() { _ = f.Close() } // closing gives the lock back
	ctx, cancel := context.WithTimeout(ctx, lockLimit)
	defer cancel()
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return unlock, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			debugf("Acting without the lock: %v", err)
			return unlock, nil
		}
		if !wait {
			unlock()
			return nil, errBusy
		}
		select {
		case <-ctx.Done():
			unlock()
			return nil, errBusy
		case <-time.After(lockPoll):
		}
	}
}
