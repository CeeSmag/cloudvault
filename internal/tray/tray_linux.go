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
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"fyne.io/systray"
	"github.com/godbus/dbus/v5"

	"cloudvault/internal/config"
)

//go:embed trayicons/tray-on.png
var trayIconOn []byte

//go:embed trayicons/tray-off.png
var trayIconOff []byte

// The two with a yellow dot, for a new version.
//
//go:embed trayicons/tray-on-new.png
var trayIconOnNew []byte

//go:embed trayicons/tray-off-new.png
var trayIconOffNew []byte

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
	LogDebug    func(format string, args ...any)
	NewVersion  func() string // the one that waits to be installed, "" for none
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

func (u *systrayUI) setIcon(data []byte)         { systray.SetIcon(data) }
func (u *systrayUI) setTooltip(tip string)       { systray.SetTooltip(tip) }
func (u *systrayUI) setStatusTitle(title string) { u.statusItem.SetTitle(title) }
func (u *systrayUI) quit()                       { systray.Quit() }

// trayRunner owns the tray's icons, context, background goroutines, and D-Bus
// ownership for a single Run invocation (zero mutable package globals).
type trayRunner struct {
	cb           Callbacks
	pix          map[trayState][]byte // by whether it is online, and whether there is a new version
	pollInterval time.Duration
	notify       func(version string) error // shows a notification
	told         string                     // the version of the last one

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// trayState is what the icon shows.
type trayState struct{ online, isNew bool }

func newTrayRunner(parent context.Context, cb Callbacks) *trayRunner {
	ctx, cancel := context.WithCancel(parent)
	return &trayRunner{
		cb: cb,
		pix: map[trayState][]byte{
			{true, false}: SystrayIcon(trayIconOn), {false, false}: SystrayIcon(trayIconOff),
			{true, true}: SystrayIcon(trayIconOnNew), {false, true}: SystrayIcon(trayIconOffNew),
		},
		pollInterval: trayPollInterval,
		ctx:          ctx,
		cancel:       cancel,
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
	r.notify = func(version string) error { return notify(sigCtx, conn, version) }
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

// notify has the desktop show that there is a new version.
func notify(ctx context.Context, conn *dbus.Conn, version string) error {
	ctx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	return conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications").CallWithContext(ctx, "org.freedesktop.Notifications.Notify", 0,
		"CloudVault", uint32(0), "cloudvault", "CloudVault "+version, "There is a new version. The dashboard says what is new.",
		[]string{}, map[string]dbus.Variant{}, int32(-1)).Err
}

// ToldPath is the note of the version that a notification was shown for.
func ToldPath() string { return filepath.Join(config.StateDir(), "update-told") }

// tell shows a notification for version, one for each, also when the icon comes and goes. Where
// nobody shows any, it tries again only at the next login.
func (r *trayRunner) tell(version string) {
	if version == "" || version == r.told {
		return
	}
	r.told = version
	if told, _ := os.ReadFile(ToldPath()); string(told) == version {
		return
	}
	err := r.notify(version)
	if err == nil {
		err = config.WriteFileAtomic(ToldPath(), []byte(version), 0o600)
	}
	if err != nil {
		r.logDebug("No notification of version %s: %v", version, err)
	}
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
	systray.SetIcon(r.pix[trayState{}])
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

	last, lastVersion := false, ""
	for tick := 0; ; tick++ {
		online := false
		if r.cb.CheckStatus != nil {
			ok, err := r.cb.CheckStatus()
			if err != nil {
				r.logDebug("Tray status check failed: %v", err)
			}
			online = ok
		}
		version := ""
		if r.cb.NewVersion != nil {
			version = r.cb.NewVersion()
		}
		if tick < 3 || tick%10 == 0 || online != last || version != lastVersion {
			last, lastVersion = online, version
			r.applyStatus(ui, online, version)
		}
		r.tell(version)
		select {
		case <-r.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *trayRunner) applyStatus(ui trayUI, online bool, version string) {
	ui.setIcon(r.pix[trayState{online, version != ""}])
	says := map[bool]string{true: "running", false: "stopped"}[online]
	if version != "" {
		says += ". There is a new version: " + version // which is the yellow dot
	}
	ui.setTooltip("CloudVault: server is " + says)
	ui.setStatusTitle("● Server is " + says)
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
