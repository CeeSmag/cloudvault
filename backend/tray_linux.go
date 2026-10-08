//go:build linux

package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"os"
	"time"

	"fyne.io/systray"
	"github.com/godbus/dbus/v5"
)

// System tray icon (StatusNotifierItem over D-Bus). KDE Plasma shows it out
// of the box; GNOME shows it with the "AppIndicator and KStatusNotifierItem
// Support" extension (enabled by default on Ubuntu). The icon's dot is green
// while the server answers and red while it does not; clicking it opens the
// terminal dashboard. Whether a desktop is available is decided once at
// start: without one the tray exits and is not retried until relaunched.

//go:embed trayicons/tray-on.png
var trayIconOn []byte

//go:embed trayicons/tray-off.png
var trayIconOff []byte

const (
	trayBusName      = "io.cloudvault.Tray"
	trayPollInterval = 3 * time.Second
	// At login the tray can start a moment before the panel's tray host.
	trayWatcherWait = 20 * time.Second
)

// Icons as handed to systray (see systrayIcon); converted once at startup.
var trayPixOn, trayPixOff []byte

func runTray() {
	if reason := trayUnavailableReason(); reason != "" {
		fmt.Fprintf(os.Stderr, "CloudVault tray disabled: %s\n", reason)
		return
	}
	trayPixOn, trayPixOff = systrayIcon(trayIconOn), systrayIcon(trayIconOff)
	systray.Run(onTrayReady, func() {})
}

// trayUnavailableReason returns why the tray cannot run here, or "" when it
// can. It also claims a D-Bus name so only one tray runs per session.
func trayUnavailableReason() string {
	if !hasGraphicalSession() {
		return "no desktop session ($DISPLAY and $WAYLAND_DISPLAY are unset)"
	}
	conn, err := dbus.SessionBus()
	if err != nil {
		return "no D-Bus session bus"
	}
	reply, err := conn.RequestName(trayBusName, dbus.NameFlagDoNotQueue)
	if err != nil {
		return "could not register on D-Bus"
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return "already running"
	}
	deadline := time.Now().Add(trayWatcherWait)
	for {
		var owned bool
		err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, "org.kde.StatusNotifierWatcher").Store(&owned)
		if err == nil && owned {
			return ""
		}
		if time.Now().After(deadline) {
			return "the desktop has no system tray (on GNOME, enable the AppIndicator extension)"
		}
		time.Sleep(time.Second)
	}
}

func onTrayReady() {
	systray.SetTitle("CloudVault")
	systray.SetIcon(trayPixOff)
	systray.SetTooltip("CloudVault: checking…")

	status := systray.AddMenuItem("Checking server…", "")
	status.Disable()
	systray.AddSeparator()
	openDash := systray.AddMenuItem("Open dashboard", "Open the CloudVault terminal dashboard")
	openWeb := systray.AddMenuItem("Open web app", "Open CloudVault in the browser")
	systray.AddSeparator()
	quit := systray.AddMenuItem("Quit tray icon", "Hide this icon until the next login")

	systray.SetOnTapped(launchDashboard)

	go func() {
		for {
			select {
			case <-openDash.ClickedCh:
				launchDashboard()
			case <-openWeb.ClickedCh:
				if err := openWebAppInBrowser(); err != nil {
					log.Printf("tray: open web app: %v", err)
				}
			case <-quit.ClickedCh:
				systray.Quit()
				return
			}
		}
	}()

	go func() {
		last := false
		for tick := 0; ; tick++ {
			online, _ := checkCloudVaultStatus(loadConfig().ListenAddr)
			// Re-send the state for the first few ticks (the library may still
			// be exporting the icon to D-Bus when onReady runs) and every 30s
			// (the panel may have restarted); otherwise only on change.
			if tick < 3 || tick%10 == 0 || online != last {
				last = online
				if online {
					systray.SetIcon(trayPixOn)
					systray.SetTooltip("CloudVault: server is running")
					status.SetTitle("● Server is running")
				} else {
					systray.SetIcon(trayPixOff)
					systray.SetTooltip("CloudVault: server is stopped")
					status.SetTitle("● Server is stopped")
				}
			}
			time.Sleep(trayPollInterval)
		}
	}()
}

func launchDashboard() {
	if err := openDashboardInTerminal(); err != nil {
		log.Printf("tray: open dashboard: %v", err)
	}
}

// systrayIcon works around a bug in fyne.io/systray (v1.12.2, still on its
// main branch): it builds the StatusNotifierItem pixmap with
//
//	r, g, b, a := img.At(x, y).RGBA()
//	data = byte(a), byte(r), byte(g), byte(b)
//
// RGBA() returns 16-bit premultiplied values and byte() keeps only their
// low 8 bits, so almost every anti-aliased edge pixel becomes noise (the
// glitchy outline around the icon). We re-encode the icon as a 16-bit PNG
// whose premultiplied 16-bit values are exactly the straight 8-bit ARGB
// the panel expects:
//
//	A16 = A*257, so RGBA()'s alpha is A*257 and its low byte is A;
//	R16 = ceil(R*255/A), so RGBA()'s red is R16*A16/65535 = R16*A/255 = R.
//
// Remove this workaround if systray ever converts to 8-bit straight ARGB
// correctly (TestTrayIconPixmap fails then, as the original icons would
// already convert cleanly).
func systrayIcon(data []byte) []byte {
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
				continue // transparent: leave zero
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
