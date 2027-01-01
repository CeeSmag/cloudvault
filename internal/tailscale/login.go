package tailscale

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	"cloudvault/internal/config"
)

// interactiveLoginTimeout is how long a login waits for its approval (a variable so tests
// do not).
var interactiveLoginTimeout = 15 * time.Minute

// loginController tracks an in-flight interactive Tailscale login goroutine
// with generation fencing and WaitGroup ownership.
type loginController struct {
	mu         sync.Mutex
	gen        int
	active     bool
	err        string
	cancel     context.CancelFunc
	openedLink bool
	wg         sync.WaitGroup
}

// LoginProgress reports whether an interactive login is running and its last error.
func (m *Manager) LoginProgress() (bool, string) {
	if m == nil {
		return false, ""
	}
	m.login.mu.Lock()
	defer m.login.mu.Unlock()
	return m.login.active, m.login.err
}

// MarkLoginLinkOpened records that the dashboard opened the interactive login
// URL in the user's browser.
func (m *Manager) MarkLoginLinkOpened() {
	if m == nil {
		return
	}
	m.login.mu.Lock()
	if m.login.active {
		m.login.openedLink = true
	}
	m.login.mu.Unlock()
}

// Login starts the node for somebody to approve it, without a saved key; force throws its
// login away before that. save is called once it is approved, unless the login was cancelled.
func (m *Manager) Login(handler http.Handler, getCfg func() *config.Config, force bool, save func(method string) error) error {
	m.op.Lock()
	defer m.op.Unlock()
	m.cancelLogin()
	m.stop()
	if force {
		if err := os.RemoveAll(m.stateDir); err != nil {
			return fmt.Errorf("deleting the old Tailscale identity: %w", err)
		}
	}
	cfg := *getCfg()
	cfg.TailscaleEnabled, cfg.TailscaleAuthKey = true, ""
	if err := m.start(handler, &cfg, false); err != nil {
		return err
	}
	m.beginLogin(save)
	return nil
}

// CancelLogin gives up a login that waits, and leaves the node as the settings have it.
func (m *Manager) CancelLogin(handler http.Handler, getCfg func() *config.Config) {
	m.op.Lock()
	defer m.op.Unlock()
	if !m.cancelLogin() {
		return
	}
	cfg := getCfg()
	if cfg.TailscaleEnabled && m.Status().BackendState == StateRunning {
		return // approved just then
	}
	m.stop()
	if cfg.TailscaleEnabled {
		_ = m.start(handler, cfg, false) // best effort
	}
}

// cancelLogin reports whether a login was waiting. Who calls it holds m.op, and decides what
// becomes of the node.
func (m *Manager) cancelLogin() (waited bool) {
	m.login.mu.Lock()
	defer m.login.mu.Unlock()
	waited = m.login.active
	if m.login.cancel != nil {
		m.login.cancel()
	}
	m.login.gen++
	m.login.active, m.login.err, m.login.cancel = false, "", nil
	return waited
}

// beginLogin waits in the background until somebody approves the node. Who calls it holds m.op.
func (m *Manager) beginLogin(save func(method string) error) {
	m.login.mu.Lock()
	defer m.login.mu.Unlock()
	m.login.gen++
	ctx, cancel := context.WithTimeout(context.Background(), interactiveLoginTimeout)
	m.login.active, m.login.err, m.login.cancel, m.login.openedLink = true, "", cancel, false
	l := currentLogin{m, m.login.gen}
	m.login.wg.Go(func() {
		defer cancel()
		err := RunLoginFlow(ctx, l, DefaultLoginTimings, func() error {
			return l.do(func() error {
				m.login.mu.Lock()
				method := map[bool]string{false: "interactive", true: "web_link"}[m.login.openedLink]
				m.login.mu.Unlock()
				if err := save(method); err != nil {
					return fmt.Errorf("logged in, but the configuration could not be saved: %w", err)
				}
				if m.logInfo != nil {
					m.logInfo("Tailscale login completed")
				}
				return nil
			})
		})
		_ = l.do(func() error {
			if m.endLogin(err) {
				m.stop()
			}
			return nil
		})
	})
}

// currentLogin is the node as login gen sees it: once that is cancelled, it leaves the node
// and the settings alone.
type currentLogin struct {
	*Manager
	gen int
}

// do does something for the login, unless it was cancelled. Nobody else starts or stops the
// node meanwhile, or changes the settings it follows.
func (l currentLogin) do(what func() error) error {
	l.op.Lock()
	defer l.op.Unlock()
	if l.gen != l.login.gen {
		return context.Canceled
	}
	return what()
}

// RestartForceLogin starts the node again, for a login that got no link.
func (l currentLogin) RestartForceLogin() error {
	return l.do(func() error {
		l.stop()
		return l.start(l.handler, l.cfg, true)
	})
}

// endLogin notes how a login has ended, and reports whether the node is to stop: it is
// logged in, or its link still would, and the settings do not know of it.
func (m *Manager) endLogin(err error) (stop bool) {
	m.login.mu.Lock()
	defer m.login.mu.Unlock()
	m.login.active, m.login.cancel = false, nil
	switch {
	case err == nil:
		return false
	case errors.Is(err, context.DeadlineExceeded):
		m.login.err = "login timed out: the node was not authorized within 15 minutes; start the login again"
	default:
		m.login.err = err.Error()
	}
	if m.logWarn != nil {
		m.logWarn("Tailscale login failed: %s", m.login.err)
	}
	return true
}
