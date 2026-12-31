package tailscale

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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

// CancelLogin stops any in-flight interactive login. When restore is true and
// a login was active while the node is not Running, the node is again as the saved
// config returned by getCfg has it.
func (m *Manager) CancelLogin(restore bool, handler http.Handler, getCfg func() *config.Config) {
	if m == nil {
		return
	}
	m.login.mu.Lock()
	wasActive := m.login.active
	if m.login.cancel != nil {
		m.login.cancel()
	}
	m.login.gen++
	m.login.active, m.login.err, m.login.cancel = false, "", nil
	m.login.mu.Unlock()

	if !restore || !wasActive {
		return
	}
	if st := m.Status(); st.BackendState == StateRunning {
		return
	}
	if handler == nil || getCfg == nil {
		return
	}
	if cfg := getCfg(); cfg.TailscaleEnabled {
		_ = m.Restart(handler, cfg) // best effort
	} else {
		m.Stop()
	}
}

// BeginLogin starts an interactive Tailscale login goroutine and invokes
// saveLoginMethod(method, clearAuthKey) when the node reaches StateRunning.
func (m *Manager) BeginLogin(clearAuthKey bool, saveLoginMethod func(method string, clearAuthKey bool) error) {
	m.login.mu.Lock()
	if m.login.cancel != nil {
		m.login.cancel()
	}
	m.login.gen++
	gen := m.login.gen
	ctx, cancel := context.WithTimeout(context.Background(), interactiveLoginTimeout)
	m.login.active, m.login.err, m.login.cancel, m.login.openedLink = true, "", cancel, false
	m.login.wg.Add(1)
	m.login.mu.Unlock()

	go func() {
		defer m.login.wg.Done()
		defer cancel()
		err := RunLoginFlow(ctx, m, DefaultLoginTimings, func() error {
			m.login.mu.Lock()
			method := "interactive"
			if m.login.openedLink {
				method = "web_link"
			}
			m.login.mu.Unlock()
			if saveLoginMethod != nil {
				if serr := saveLoginMethod(method, clearAuthKey); serr != nil {
					return fmt.Errorf("logged in, but setting could not be saved: %w", serr)
				}
			}
			if m.logInfo != nil {
				m.logInfo("Tailscale login completed")
			}
			return nil
		})
		if m.endLogin(gen, err) {
			m.Stop()
		}
	}()
}

// endLogin notes how login gen has ended, and reports whether the node is to stop: its
// link would still log in, to a node that the settings do not know of.
func (m *Manager) endLogin(gen int, err error) (stop bool) {
	m.login.mu.Lock()
	defer m.login.mu.Unlock()
	if gen != m.login.gen {
		return false // a newer login has the node
	}
	m.login.active, m.login.cancel = false, nil
	switch {
	case err == nil, errors.Is(err, context.Canceled):
		return false
	case errors.Is(err, context.DeadlineExceeded):
		m.login.err = "nobody approved the login within 15 minutes; start it again"
	default:
		m.login.err = err.Error()
	}
	if m.logWarn != nil {
		m.logWarn("Tailscale login failed: %s", m.login.err)
	}
	return m.Status().BackendState != StateRunning
}
