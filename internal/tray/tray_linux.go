package tray

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"fyne.io/systray"
	"github.com/godbus/dbus/v5"
)

//go:embed trayicons/tray-on.png
var trayIconOn []byte

//go:embed trayicons/tray-off.png
var trayIconOff []byte

const (
	trayBusName      = "io.cloudvault.Tray"
	trayPollInterval = 3 * time.Second
	trayWatcherWait  = 20 * time.Second
)

// Callbacks connects the desktop tray icon to the application's status probe
// and launch actions.
type Callbacks struct {
	CheckStatus func() (bool, error)
	LaunchDash  func()
	LaunchWeb   func()
	LogWarn     func(format string, args ...any)
	LogDebug    func(format string, args ...any)
}

// trayUI abstracts systray operations so the polling and menu state machine
// can be tested without a live StatusNotifierHost.
type trayUI interface {
	setIcon(data []byte)
	setTooltip(tip string)
	setStatusTitle(title string)
	quit()
}

type systrayUI struct {
	statusItem *systray.MenuItem
}

func (u *systrayUI) setIcon(data []byte)        { systray.SetIcon(data) }
func (u *systrayUI) setTooltip(tip string)      { systray.SetTooltip(tip) }
func (u *systrayUI) setStatusTitle(title string) { u.statusItem.SetTitle(title) }
func (u *systrayUI) quit()                      { systray.Quit() }

// trayRunner owns the tray's icons, context, background goroutines, and D-Bus
// ownership for a single Run invocation (zero mutable package globals).
type trayRunner struct {
	cb           Callbacks
	pixOn        []byte
	pixOff       []byte
	pollInterval time.Duration

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func newTrayRunner(parent context.Context, cb Callbacks) *trayRunner {
	ctx, cancel := context.WithCancel(parent)
	return &trayRunner{
		cb:           cb,
		pixOn:        SystrayIcon(trayIconOn),
		pixOff:       SystrayIcon(trayIconOff),
		pollInterval: trayPollInterval,
		ctx:          ctx,
		cancel:       cancel,
	}
}

func (r *trayRunner) logWarn(format string, args ...any) {
	if r.cb.LogWarn != nil {
		r.cb.LogWarn(format, args...)
	}
}

func (r *trayRunner) logDebug(format string, args ...any) {
	if r.cb.LogDebug != nil {
		r.cb.LogDebug(format, args...)
	}
}

// Run starts the desktop system tray and blocks until the user quits via the
// tray menu or the process receives SIGTERM/SIGINT.
func Run(cb Callbacks) {
	sigCtx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSig()

	conn, reason := acquireTrayBus(sigCtx, trayWatcherWait, time.Second)
	if reason != "" {
		fmt.Fprintf(os.Stderr, "CloudVault tray disabled: %s\n", reason)
		return
	}
	defer releaseTrayBus(conn)

	r := newTrayRunner(sigCtx, cb)
	done := make(chan struct{})
	go func() {
		select {
		case <-sigCtx.Done():
			r.logDebug("Received termination signal; shutting down system tray")
			systray.Quit()
		case <-done:
		}
	}()

	systray.Run(r.onReady, func() {
		r.onExit()
		close(done)
	})
}

// TrayUnavailableReason checks whether a desktop tray can be registered right
// now, releasing any temporarily acquired bus name before returning.
func TrayUnavailableReason() string {
	conn, reason := acquireTrayBus(context.Background(), trayWatcherWait, time.Second)
	if conn != nil {
		releaseTrayBus(conn)
	}
	return reason
}

func acquireTrayBus(ctx context.Context, wait, interval time.Duration) (*dbus.Conn, string) {
	if !HasGraphicalSession() {
		return nil, "no desktop session ($DISPLAY and $WAYLAND_DISPLAY are unset)"
	}
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, "no D-Bus session bus"
	}
	reply, err := conn.RequestName(trayBusName, dbus.NameFlagDoNotQueue)
	if err != nil {
		return nil, "could not register on D-Bus"
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return nil, "already running"
	}
	if err := waitForWatcher(ctx, wait, interval, func() (bool, error) {
		var owned bool
		callErr := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, "org.kde.StatusNotifierWatcher").Store(&owned)
		return owned, callErr
	}); err != nil {
		releaseTrayBus(conn)
		return nil, err.Error()
	}
	return conn, ""
}

func releaseTrayBus(conn *dbus.Conn) {
	if conn == nil {
		return
	}
	// Best effort: release bus name so a restarted tray can claim it immediately.
	_, _ = conn.ReleaseName(trayBusName)
}

func waitForWatcher(ctx context.Context, wait, interval time.Duration, hasOwner func() (bool, error)) error {
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		if owned, err := hasOwner(); err == nil && owned {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("shutdown requested while waiting for desktop tray")
		case <-deadline.C:
			return fmt.Errorf("the desktop has no system tray (on GNOME, enable the AppIndicator extension)")
		case <-ticker.C:
		}
	}
}

func (r *trayRunner) onReady() {
	systray.SetTitle("CloudVault")
	systray.SetIcon(r.pixOff)
	systray.SetTooltip("CloudVault: checking…")

	status := systray.AddMenuItem("Checking server…", "")
	status.Disable()
	systray.AddSeparator()
	openDash := systray.AddMenuItem("Open dashboard", "Open the CloudVault terminal dashboard")
	openWeb := systray.AddMenuItem("Open web app", "Open CloudVault in the browser")
	systray.AddSeparator()
	quit := systray.AddMenuItem("Quit tray icon", "Hide this icon until the next login")

	if r.cb.LaunchDash != nil {
		systray.SetOnTapped(r.cb.LaunchDash)
	}

	ui := &systrayUI{statusItem: status}

	r.wg.Add(2)
	go func() {
		defer r.wg.Done()
		r.handleMenuEvents(ui, openDash.ClickedCh, openWeb.ClickedCh, quit.ClickedCh)
	}()
	go func() {
		defer r.wg.Done()
		r.pollStatusLoop(ui)
	}()
}

func (r *trayRunner) onExit() {
	r.cancel()
	r.wg.Wait()
}

func (r *trayRunner) handleMenuEvents(ui trayUI, dashCh, webCh, quitCh <-chan struct{}) {
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-dashCh:
			if r.cb.LaunchDash != nil {
				r.cb.LaunchDash()
			}
		case <-webCh:
			if r.cb.LaunchWeb != nil {
				r.cb.LaunchWeb()
			}
		case <-quitCh:
			r.cancel()
			ui.quit()
			return
		}
	}
}

func (r *trayRunner) pollStatusLoop(ui trayUI) {
	ticker := time.NewTicker(r.pollInterval)
	defer ticker.Stop()

	last := false
	for tick := 0; ; tick++ {
		online := false
		if r.cb.CheckStatus != nil {
			ok, err := r.cb.CheckStatus()
			if err != nil {
				r.logDebug("Tray status check failed: %v", err)
			}
			online = ok
		}
		if tick < 3 || tick%10 == 0 || online != last {
			last = online
			r.applyStatus(ui, online)
		}
		select {
		case <-r.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *trayRunner) applyStatus(ui trayUI, online bool) {
	if online {
		ui.setIcon(r.pixOn)
		ui.setTooltip("CloudVault: server is running")
		ui.setStatusTitle("● Server is running")
		return
	}
	ui.setIcon(r.pixOff)
	ui.setTooltip("CloudVault: server is stopped")
	ui.setStatusTitle("● Server is stopped")
}

// SystrayIcon converts an 8-bit PNG into a 16-bit premultiplication-safe
// NRGBA64 PNG so KDE/GNOME SNI hosts preserve crisp icon colors.
func SystrayIcon(data []byte) []byte {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return data
	}
	b := img.Bounds()
	out := image.NewNRGBA64(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if c.A == 0 {
				continue
			}
			a := uint32(c.A)
			ceil := func(v uint8) uint16 { return uint16((uint32(v)*255 + a - 1) / a) }
			out.SetNRGBA64(x-b.Min.X, y-b.Min.Y, color.NRGBA64{R: ceil(c.R), G: ceil(c.G), B: ceil(c.B), A: uint16(a * 257)})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return data
	}
	return buf.Bytes()
}
