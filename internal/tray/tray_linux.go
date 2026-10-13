//go:build linux

package tray

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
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

var trayPixOn, trayPixOff []byte

type Callbacks struct {
	CheckStatus func() (bool, error)
	LaunchDash  func()
	LaunchWeb   func()
}

func Run(cb Callbacks) {
	if reason := TrayUnavailableReason(); reason != "" {
		fmt.Fprintf(os.Stderr, "CloudVault tray disabled: %s\n", reason)
		return
	}
	trayPixOn, trayPixOff = SystrayIcon(trayIconOn), SystrayIcon(trayIconOff)
	systray.Run(func() {
		onTrayReady(cb)
	}, func() {})
}

func TrayUnavailableReason() string {
	if !HasGraphicalSession() {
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

func onTrayReady(cb Callbacks) {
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

	if cb.LaunchDash != nil {
		systray.SetOnTapped(cb.LaunchDash)
	}

	go func() {
		for {
			select {
			case <-openDash.ClickedCh:
				if cb.LaunchDash != nil {
					cb.LaunchDash()
				}
			case <-openWeb.ClickedCh:
				if cb.LaunchWeb != nil {
					cb.LaunchWeb()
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
			online := false
			if cb.CheckStatus != nil {
				ok, _ := cb.CheckStatus()
				online = ok
			}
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
