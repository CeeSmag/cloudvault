package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

// Pixmap represents an image pixmap in StatusNotifierItem specification.
// Format is ARGB32 network byte order (big-endian).
type Pixmap struct {
	Width  int32
	Height int32
	Data   []byte
}

// ToolTip represents the StatusNotifierItem ToolTip struct: (sa(iiay)ss)
type ToolTip struct {
	IconName    string
	IconPixmap  []Pixmap
	Title       string
	Description string
}

// TailscaleStatusJSON models relevant fields from `tailscale status --json`.
type TailscaleStatusJSON struct {
	BackendState string   `json:"BackendState"`
	CertDomains  []string `json:"CertDomains"`
	Self         struct {
		DNSName      string   `json:"DNSName"`
		TailscaleIPs []string `json:"TailscaleIPs"`
		Online       bool     `json:"Online"`
	} `json:"Self"`
}

// TrayItem implements the org.kde.StatusNotifierItem D-Bus interface.
type TrayItem struct {
	conn       *dbus.Conn
	props      *prop.Properties
	listenAddr string
	busName    string

	mu        sync.RWMutex
	cvOnline  bool
	cvURL     string
	tsOnline  bool
	tsURL     string
	allOnline bool
}

// Activate handles left-click on the tray icon.
func (t *TrayItem) Activate(x, y int32) *dbus.Error {
	log.Printf("[Tray] Left-click Activate received at (%d, %d)", x, y)
	go t.refreshAndNotify()
	return nil
}

// ContextMenu handles right-click on the tray icon.
func (t *TrayItem) ContextMenu(x, y int32) *dbus.Error {
	log.Printf("[Tray] ContextMenu click received at (%d, %d)", x, y)
	go t.refreshAndNotify()
	return nil
}

// SecondaryActivate handles middle-click on the tray icon (opens web UI).
func (t *TrayItem) SecondaryActivate(x, y int32) *dbus.Error {
	log.Printf("[Tray] SecondaryActivate (middle-click) received at (%d, %d)", x, y)
	t.mu.RLock()
	targetURL := t.cvURL
	if targetURL == "" {
		targetURL = "http://" + formatListenAddr(t.listenAddr)
	}
	t.mu.RUnlock()

	go func() {
		_ = exec.Command("xdg-open", targetURL).Start()
	}()
	return nil
}

// Scroll handles scroll wheel events.
func (t *TrayItem) Scroll(delta int32, orientation string) *dbus.Error {
	return nil
}

// isKDEPlasma checks whether the current desktop environment is KDE Plasma or supports StatusNotifierItem.
func isKDEPlasma() bool {
	// Check standard desktop environment variables
	envVars := []string{
		os.Getenv("XDG_CURRENT_DESKTOP"),
		os.Getenv("DESKTOP_SESSION"),
		os.Getenv("XDG_SESSION_DESKTOP"),
	}
	for _, val := range envVars {
		v := strings.ToLower(val)
		if strings.Contains(v, "kde") || strings.Contains(v, "plasma") {
			return true
		}
	}

	if os.Getenv("KDE_FULL_SESSION") == "true" || os.Getenv("KDE_SESSION_VERSION") != "" {
		return true
	}

	// Fallback check: plasmashell process running
	out, err := exec.Command("pgrep", "-x", "plasmashell").Output()
	if err == nil && len(strings.TrimSpace(string(out))) > 0 {
		return true
	}

	// If session bus is active, allow StatusNotifierItem connection attempt
	return true
}

// getSessionBusAddress discovers the active user D-Bus session bus socket path.
func getSessionBusAddress() string {
	if addr := os.Getenv("DBUS_SESSION_BUS_ADDRESS"); addr != "" {
		if strings.HasPrefix(addr, "unix:path=") {
			sock := strings.TrimPrefix(addr, "unix:path=")
			if _, err := os.Stat(sock); err == nil {
				return addr
			}
		} else {
			return addr
		}
	}

	uid := os.Getuid()
	if uid >= 1000 {
		cand := fmt.Sprintf("/run/user/%d/bus", uid)
		if _, err := os.Stat(cand); err == nil {
			return "unix:path=" + cand
		}
	}

	if sudoUser := os.Getenv("SUDO_USER"); sudoUser != "" {
		if u, err := user.Lookup(sudoUser); err == nil {
			cand := fmt.Sprintf("/run/user/%s/bus", u.Uid)
			if _, err := os.Stat(cand); err == nil {
				return "unix:path=" + cand
			}
		}
	}

	// Scan /run/user/ for any active user session bus (UID >= 1000)
	if entries, err := os.ReadDir("/run/user"); err == nil {
		for _, entry := range entries {
			if entry.IsDir() && entry.Name() != "0" {
				cand := fmt.Sprintf("/run/user/%s/bus", entry.Name())
				if _, err := os.Stat(cand); err == nil {
					return "unix:path=" + cand
				}
			}
		}
	}

	return ""
}

// generateTrayPixmap renders a 32x32 ARGB icon of CloudVault with a dynamic status dot.
func generateTrayPixmap(isGreen bool) Pixmap {
	const size = 32
	img := image.NewRGBA(image.Rect(0, 0, size, size))

	outlineColor := color.RGBA{R: 30, G: 41, B: 59, A: 220}      // #1e293b dark outline
	bodyColor := color.RGBA{R: 56, G: 189, B: 248, A: 255}       // #38bdf8 sky blue
	highlightColor := color.RGBA{R: 224, G: 242, B: 254, A: 255} // #e0f2fe top highlight

	drawCircle := func(cx, cy, r float64, col color.RGBA) {
		r2 := r * r
		minX := int(math.Floor(cx - r))
		maxX := int(math.Ceil(cx + r))
		minY := int(math.Floor(cy - r))
		maxY := int(math.Ceil(cy + r))

		for y := minY; y <= maxY; y++ {
			if y < 0 || y >= size {
				continue
			}
			for x := minX; x <= maxX; x++ {
				if x < 0 || x >= size {
					continue
				}
				dx := float64(x) - cx
				dy := float64(y) - cy
				dist2 := dx*dx + dy*dy
				if dist2 <= r2 {
					img.Set(x, y, col)
				}
			}
		}
	}

	// 1. Cloud Outline
	drawCircle(9.5, 16.5, 6.5, outlineColor)
	drawCircle(16.0, 12.0, 7.8, outlineColor)
	drawCircle(22.0, 16.0, 6.2, outlineColor)
	for y := 15; y <= 23; y++ {
		for x := 6; x <= 25; x++ {
			img.Set(x, y, outlineColor)
		}
	}

	// 2. Cloud Body
	drawCircle(9.5, 16.5, 5.5, bodyColor)
	drawCircle(16.0, 12.0, 6.8, bodyColor)
	drawCircle(22.0, 16.0, 5.2, bodyColor)
	for y := 16; y <= 22; y++ {
		for x := 7; x <= 24; x++ {
			img.Set(x, y, bodyColor)
		}
	}

	// 3. Highlight reflection
	drawCircle(15.5, 10.5, 3.5, highlightColor)
	drawCircle(9.0, 14.5, 2.5, highlightColor)

	// 4. Status indicator dot in bottom-right corner (center 23.5, 23.5)
	var badgeColor color.RGBA
	var badgeGlow color.RGBA
	if isGreen {
		badgeColor = color.RGBA{R: 34, G: 197, B: 94, A: 255}  // Green #22c55e
		badgeGlow = color.RGBA{R: 134, G: 239, B: 172, A: 255} // Light Green #86efac
	} else {
		badgeColor = color.RGBA{R: 239, G: 68, B: 68, A: 255}  // Red #ef4444
		badgeGlow = color.RGBA{R: 252, G: 165, B: 165, A: 255} // Light Red #fca5a5
	}
	badgeBorder := color.RGBA{R: 15, G: 23, B: 42, A: 255} // Dark #0f172a

	// Outer border for indicator dot
	drawCircle(23.5, 23.5, 5.5, badgeBorder)
	// Badge body
	drawCircle(23.5, 23.5, 4.2, badgeColor)
	// Inner reflection dot
	drawCircle(22.5, 22.5, 1.5, badgeGlow)

	// Convert RGBA to ARGB network byte order (big-endian)
	data := make([]byte, size*size*4)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			c := img.RGBAAt(x, y)
			idx := (y*size + x) * 4
			data[idx+0] = c.A
			data[idx+1] = c.R
			data[idx+2] = c.G
			data[idx+3] = c.B
		}
	}

	return Pixmap{
		Width:  size,
		Height: size,
		Data:   data,
	}
}

// checkCloudVaultStatus checks if the CloudVault HTTP server is online.
func checkCloudVaultStatus(addr string) (bool, string) {
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	hostAddr := formatListenAddr(addr)
	targetURL := "http://" + hostAddr + "/"

	req, err := http.NewRequest(http.MethodGet, targetURL, nil)
	if err != nil {
		return false, targetURL
	}

	resp, err := client.Do(req)
	if err != nil {
		return false, targetURL
	}
	_ = resp.Body.Close()

	// Any response means CloudVault server is actively listening and answering
	return true, targetURL
}

// checkTailscaleStatus queries Tailscale status (checking embedded node first, then system daemon).
func checkTailscaleStatus() (bool, string, string) {
	// 1. Check embedded in-process node status if running
	if isOnline, desc, urlStr, ok := checkEmbeddedTailscaleStatus(); ok && isOnline {
		return isOnline, desc, urlStr
	}

	// 2. Query running CloudVault server for embedded status
	cfg := loadConfig()
	client := http.Client{Timeout: 800 * time.Millisecond}
	resp, err := client.Get(fmt.Sprintf("http://%s/api/system/tailscale", formatListenAddr(cfg.ListenAddr)))
	if err == nil && resp.StatusCode == http.StatusOK {
		var tsData struct {
			Enabled   bool   `json:"enabled"`
			Connected bool   `json:"connected"`
			IP        string `json:"ip"`
			ServeURL  string `json:"serve_url"`
			AuthURL   string `json:"auth_url"`
		}
		if json.NewDecoder(resp.Body).Decode(&tsData) == nil && tsData.Enabled {
			_ = resp.Body.Close()
			desc := "Tailscale is offline"
			if tsData.Connected {
				desc = "Tailscale is connected (embedded)"
			} else if tsData.AuthURL != "" {
				desc = "Tailscale pending login"
			}
			return tsData.Connected, desc, tsData.ServeURL
		}
		_ = resp.Body.Close()
	}

	// 3. Fallback to system-level Tailscale if installed on host OS
	if _, err := exec.LookPath("tailscale"); err != nil {
		return false, "Tailscale is not installed", ""
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "tailscale", "status", "--json")
	out, err := cmd.Output()
	if err != nil {
		return false, "Tailscale service is unreachable", ""
	}

	var status TailscaleStatusJSON
	if err := json.Unmarshal(out, &status); err != nil {
		return false, "Unable to parse Tailscale status", ""
	}

	isOnline := status.BackendState == "Running"
	var urlStr string
	if len(status.CertDomains) > 0 && status.CertDomains[0] != "" {
		urlStr = "https://" + status.CertDomains[0]
	} else if status.Self.DNSName != "" {
		urlStr = "https://" + strings.TrimSuffix(status.Self.DNSName, ".")
	} else if len(status.Self.TailscaleIPs) > 0 {
		urlStr = "http://" + status.Self.TailscaleIPs[0] + ":8080"
	}

	var desc string
	if isOnline {
		desc = "Tailscale is connected"
	} else {
		desc = fmt.Sprintf("Tailscale is %s", status.BackendState)
	}

	return isOnline, desc, urlStr
}

// showStatusNotification displays the CloudVault & Tailscale status in KDE.
func (t *TrayItem) showStatusNotification(cvOnline bool, cvURL string, tsOnline bool, tsURL string) {
	cvStatus := "Offline"
	if cvOnline {
		cvStatus = "Online (" + cvURL + ")"
	}

	tsStatus := "Offline"
	if tsOnline {
		if tsURL != "" {
			tsStatus = "Online (" + tsURL + ")"
		} else {
			tsStatus = "Online"
		}
	}

	title := "CloudVault Status"
	body := fmt.Sprintf("● CloudVault: %s\n● Tailscale: %s", cvStatus, tsStatus)

	// Attempt D-Bus desktop notification
	obj := t.conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications")
	hints := map[string]dbus.Variant{
		"urgency": dbus.MakeVariant(byte(1)),
	}

	var iconName string
	if cvOnline && tsOnline {
		iconName = "security-high"
	} else {
		iconName = "security-low"
	}

	log.Printf("[Tray] Showing status notification: CloudVault=%s, Tailscale=%s", cvStatus, tsStatus)

	call := obj.Call(
		"org.freedesktop.Notifications.Notify", 0,
		"CloudVault",
		uint32(0),
		iconName,
		title,
		body,
		[]string{},
		hints,
		int32(5000),
	)

	if call.Err != nil {
		log.Printf("[Tray] D-Bus Notify returned: %v, falling back to desktop notifier", call.Err)
		if _, err := exec.LookPath("notify-send"); err == nil {
			_ = exec.Command("notify-send", "-a", "CloudVault", "-u", "normal", title, body).Run()
		} else if _, err := exec.LookPath("kdialog"); err == nil {
			_ = exec.Command("kdialog", "--title", title, "--passivepopup", body, "5").Run()
		}
	}
}

// refreshAndNotify queries current statuses, updates tray icon/tooltip, and displays popup.
func (t *TrayItem) refreshAndNotify() {
	cvOnline, cvURL := checkCloudVaultStatus(t.listenAddr)
	tsOnline, _, tsURL := checkTailscaleStatus()
	allOnline := cvOnline && tsOnline

	t.mu.Lock()
	t.cvOnline = cvOnline
	t.cvURL = cvURL
	t.tsOnline = tsOnline
	t.tsURL = tsURL
	t.allOnline = allOnline
	t.mu.Unlock()

	t.updateTrayProperties(allOnline, cvOnline, tsOnline)
	t.showStatusNotification(cvOnline, cvURL, tsOnline, tsURL)
}

// updateTrayProperties updates D-Bus IconPixmap and ToolTip.
func (t *TrayItem) updateTrayProperties(allOnline, cvOnline, tsOnline bool) {
	if t.props == nil {
		return
	}

	pix := generateTrayPixmap(allOnline)

	var cvDesc, tsDesc string
	if cvOnline {
		cvDesc = "CloudVault: Online"
	} else {
		cvDesc = "CloudVault: Offline"
	}

	if tsOnline {
		tsDesc = "Tailscale: Online"
	} else {
		tsDesc = "Tailscale: Offline"
	}

	tooltipDesc := cvDesc + "\n" + tsDesc
	tooltip := ToolTip{
		IconName:    "",
		IconPixmap:  []Pixmap{pix},
		Title:       "CloudVault",
		Description: tooltipDesc,
	}

	path := dbus.ObjectPath("/StatusNotifierItem")

	t.props.SetMust("org.kde.StatusNotifierItem", "IconPixmap", []Pixmap{pix})
	t.props.SetMust("org.kde.StatusNotifierItem", "ToolTip", tooltip)

	// Emit StatusNotifierItem signals
	_ = t.conn.Emit(path, "org.kde.StatusNotifierItem.NewIcon")
	_ = t.conn.Emit(path, "org.kde.StatusNotifierItem.NewToolTip")
}

// TrayManager controls the lifecycle of the StatusNotifierItem tray icon with an auto-reconnecting supervisor.
type TrayManager struct {
	mu             sync.Mutex
	tray           *TrayItem
	conn           *dbus.Conn
	props          *prop.Properties
	stopChan       chan struct{}
	listenAddr     string
	running        bool
	desiredState   bool
	supervisorOnce sync.Once
	wakeChan       chan struct{}
}

var (
	GlobalTrayManager = &TrayManager{
		wakeChan: make(chan struct{}, 1),
	}
)

// IsRunning reports whether the KDE StatusNotifierItem tray icon is actively running.
func (tm *TrayManager) IsRunning() bool {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return tm.running
}

// Start initializes the tray manager and starts the background reconnection supervisor.
func (tm *TrayManager) Start(listenAddr string) bool {
	tm.mu.Lock()
	tm.listenAddr = listenAddr
	tm.desiredState = true
	if tm.wakeChan == nil {
		tm.wakeChan = make(chan struct{}, 1)
	}
	tm.mu.Unlock()

	tm.supervisorOnce.Do(func() {
		go tm.runSupervisor()
	})

	select {
	case tm.wakeChan <- struct{}{}:
	default:
	}

	return true
}

// cleanupActiveTray closes the existing D-Bus connection and resets exported objects.
func (tm *TrayManager) cleanupActiveTray() {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	if tm.stopChan != nil {
		close(tm.stopChan)
		tm.stopChan = nil
	}

	if tm.conn != nil {
		if tm.props != nil {
			path := dbus.ObjectPath("/StatusNotifierItem")
			_ = tm.props.Set("org.kde.StatusNotifierItem", "Status", dbus.MakeVariant("Passive"))
			_ = tm.conn.Emit(path, "org.kde.StatusNotifierItem.NewStatus", "Passive")
		}
		_, _ = tm.conn.ReleaseName("org.kde.StatusNotifierItem-cloudvault")
		_ = tm.conn.Close()
		tm.conn = nil
	}

	tm.props = nil
	tm.tray = nil
	tm.running = false
}

// runSupervisor runs a persistent background loop that auto-attaches to the KDE Plasma session
// as soon as the user logs in after boot, and auto-recovers if plasmashell restarts.
func (tm *TrayManager) runSupervisor() {
	var loggedWaiting bool

	for {
		tm.mu.Lock()
		desired := tm.desiredState
		listenAddr := tm.listenAddr
		running := tm.running
		conn := tm.conn
		tm.mu.Unlock()

		if !desired {
			loggedWaiting = false
			select {
			case <-tm.wakeChan:
			case <-time.After(10 * time.Second):
			}
			continue
		}

		if running && conn != nil {
			if !conn.Connected() {
				log.Println("[Tray] D-Bus session bus disconnected. Cleaning up tray...")
				tm.cleanupActiveTray()
				loggedWaiting = false
				continue
			}

			// Active and healthy: wait before next check
			select {
			case <-tm.wakeChan:
			case <-time.After(5 * time.Second):
			}
			continue
		}

		// Not running: discover session bus socket
		busAddr := getSessionBusAddress()
		if busAddr == "" {
			if !loggedWaiting {
				log.Println("[Tray] Waiting for desktop user session bus to become available...")
				loggedWaiting = true
			}
			select {
			case <-tm.wakeChan:
			case <-time.After(3 * time.Second):
			}
			continue
		}

		// Configure D-Bus environment
		_ = os.Setenv("DBUS_SESSION_BUS_ADDRESS", busAddr)

		if !isKDEPlasma() {
			select {
			case <-tm.wakeChan:
			case <-time.After(5 * time.Second):
			}
			continue
		}

		success := tm.attemptRegister(listenAddr)
		if success {
			loggedWaiting = false
			log.Println("[Tray] CloudVault StatusNotifierItem registered successfully with KDE Plasma.")
		}

		select {
		case <-tm.wakeChan:
		case <-time.After(3 * time.Second):
		}
	}
}

// attemptRegister connects to the session bus, exports StatusNotifierItem, and registers with StatusNotifierWatcher.
func (tm *TrayManager) attemptRegister(listenAddr string) bool {
	tm.mu.Lock()
	if !tm.desiredState || tm.running {
		tm.mu.Unlock()
		return tm.running
	}
	tm.mu.Unlock()

	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return false
	}

	busName := "org.kde.StatusNotifierItem-cloudvault"
	reply, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		log.Printf("[Tray] Bus name %s is already claimed by another instance; skipping duplicate registration.", busName)
		_ = conn.Close()
		return false
	}

	tray := &TrayItem{
		conn:       conn,
		listenAddr: listenAddr,
		busName:    busName,
	}

	path := dbus.ObjectPath("/StatusNotifierItem")
	if err := conn.Export(tray, path, "org.kde.StatusNotifierItem"); err != nil {
		_ = conn.Close()
		return false
	}

	initialPix := generateTrayPixmap(true)
	propsSpec := prop.Map{
		"org.kde.StatusNotifierItem": {
			"Category":            {Value: "ApplicationStatus", Emit: prop.EmitTrue},
			"Id":                  {Value: "CloudVault", Emit: prop.EmitTrue},
			"Title":               {Value: "CloudVault", Emit: prop.EmitTrue},
			"Status":              {Value: "Active", Emit: prop.EmitTrue},
			"WindowId":            {Value: int32(0), Emit: prop.EmitTrue},
			"IconName":            {Value: "", Emit: prop.EmitTrue},
			"IconPixmap":          {Value: []Pixmap{initialPix}, Writable: true, Emit: prop.EmitTrue},
			"OverlayIconName":     {Value: "", Emit: prop.EmitTrue},
			"OverlayIconPixmap":   {Value: []Pixmap{}, Emit: prop.EmitTrue},
			"AttentionIconName":   {Value: "", Emit: prop.EmitTrue},
			"AttentionIconPixmap": {Value: []Pixmap{}, Emit: prop.EmitTrue},
			"AttentionMovieName":  {Value: "", Emit: prop.EmitTrue},
			"ItemIsMenu":          {Value: false, Emit: prop.EmitTrue},
			"Menu":                {Value: dbus.ObjectPath("/NO_DBUSMENU"), Emit: prop.EmitTrue},
			"ToolTip": {
				Value: ToolTip{
					IconName:    "",
					IconPixmap:  []Pixmap{initialPix},
					Title:       "CloudVault",
					Description: "CloudVault: Checking...\nTailscale: Checking...",
				},
				Writable: true,
				Emit:     prop.EmitTrue,
			},
		},
	}

	props, err := prop.Export(conn, path, propsSpec)
	if err != nil {
		_ = conn.Close()
		return false
	}
	tray.props = props

	// Export Introspection Data for KDE Plasma
	node := &introspect.Node{
		Name: string(path),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name: "org.kde.StatusNotifierItem",
				Methods: []introspect.Method{
					{
						Name: "ContextMenu",
						Args: []introspect.Arg{
							{Name: "x", Type: "i", Direction: "in"},
							{Name: "y", Type: "i", Direction: "in"},
						},
					},
					{
						Name: "Activate",
						Args: []introspect.Arg{
							{Name: "x", Type: "i", Direction: "in"},
							{Name: "y", Type: "i", Direction: "in"},
						},
					},
					{
						Name: "SecondaryActivate",
						Args: []introspect.Arg{
							{Name: "x", Type: "i", Direction: "in"},
							{Name: "y", Type: "i", Direction: "in"},
						},
					},
					{
						Name: "Scroll",
						Args: []introspect.Arg{
							{Name: "delta", Type: "i", Direction: "in"},
							{Name: "orientation", Type: "s", Direction: "in"},
						},
					},
				},
				Signals: []introspect.Signal{
					{Name: "NewTitle"},
					{Name: "NewIcon"},
					{Name: "NewAttentionIcon"},
					{Name: "NewOverlayIcon"},
					{Name: "NewToolTip"},
					{Name: "NewStatus", Args: []introspect.Arg{{Name: "status", Type: "s"}}},
				},
			},
		},
	}
	_ = conn.Export(introspect.NewIntrospectable(node), path, "org.freedesktop.DBus.Introspectable")

	// Call RegisterStatusNotifierItem on StatusNotifierWatcher using the full bus name
	watcher := conn.Object("org.kde.StatusNotifierWatcher", "/StatusNotifierWatcher")
	call := watcher.Call("org.kde.StatusNotifierWatcher.RegisterStatusNotifierItem", 0, tray.busName)
	if call.Err != nil {
		_ = conn.Close()
		return false
	}

	// Subscribe to StatusNotifierWatcher signals so when a host (KDE Plasma system tray)
	// appears after boot, login, or shell restart, we re-register immediately.
	sigChan := make(chan *dbus.Signal, 20)
	conn.Signal(sigChan)

	_ = conn.AddMatchSignal(
		dbus.WithMatchInterface("org.kde.StatusNotifierWatcher"),
		dbus.WithMatchMember("StatusNotifierHostRegistered"),
	)
	_ = conn.AddMatchSignal(
		dbus.WithMatchInterface("org.kde.StatusNotifierWatcher"),
		dbus.WithMatchMember("StatusNotifierHostUnregistered"),
	)
	_ = conn.AddMatchSignal(
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, "org.kde.StatusNotifierWatcher"),
	)

	stopChan := make(chan struct{})

	tm.mu.Lock()
	if !tm.desiredState {
		tm.mu.Unlock()
		_ = conn.Close()
		return false
	}
	tm.tray = tray
	tm.conn = conn
	tm.props = props
	tm.stopChan = stopChan
	tm.listenAddr = listenAddr
	tm.running = true
	tm.mu.Unlock()

	// Launch status polling and host watcher worker
	go tm.runStatusPoller(tray, conn, stopChan, sigChan)

	return true
}

// runStatusPoller updates tray icon colors, tooltip, listens for StatusNotifierHost signals,
// and ensures the tray icon stays attached across KDE Plasma logins, logouts, and restarts.
func (tm *TrayManager) runStatusPoller(tray *TrayItem, conn *dbus.Conn, stopChan chan struct{}, sigChan chan *dbus.Signal) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	var lastAllOnline *bool

	// Initialize host status
	watcher := conn.Object("org.kde.StatusNotifierWatcher", "/StatusNotifierWatcher")
	var lastHostRegistered bool
	if v, err := watcher.GetProperty("org.kde.StatusNotifierWatcher.IsStatusNotifierHostRegistered"); err == nil {
		if b, ok := v.Value().(bool); ok {
			lastHostRegistered = b
		}
	}

	updateLoop := func() {
		if !conn.Connected() {
			return
		}

		cvOnline, cvURL := checkCloudVaultStatus(tray.listenAddr)
		tsOnline, _, tsURL := checkTailscaleStatus()
		allOnline := cvOnline && tsOnline

		tray.mu.Lock()
		tray.cvOnline = cvOnline
		tray.cvURL = cvURL
		tray.tsOnline = tsOnline
		tray.tsURL = tsURL
		tray.allOnline = allOnline
		tray.mu.Unlock()

		if lastAllOnline == nil || *lastAllOnline != allOnline {
			tray.updateTrayProperties(allOnline, cvOnline, tsOnline)
			val := allOnline
			lastAllOnline = &val
			log.Printf("[Tray] Status updated: CloudVault=%v, Tailscale=%v, AllOnline=%v", cvOnline, tsOnline, allOnline)
		}
	}

	// Run immediately once
	updateLoop()

	for {
		select {
		case <-stopChan:
			return

		case <-conn.Context().Done():
			log.Println("[Tray] D-Bus session bus disconnected. Cleaning up tray...")
			tm.cleanupActiveTray()
			select {
			case tm.wakeChan <- struct{}{}:
			default:
			}
			return

		case sig, ok := <-sigChan:
			if !ok {
				return
			}
			if strings.HasSuffix(sig.Name, "StatusNotifierHostRegistered") ||
				(strings.HasSuffix(sig.Name, "NameOwnerChanged") && len(sig.Body) > 0 && sig.Body[0] == "org.kde.StatusNotifierWatcher") {
				log.Printf("[Tray] Desktop System Tray Host registered or restarted. Re-attaching %s...", tray.busName)
				_ = watcher.Call("org.kde.StatusNotifierWatcher.RegisterStatusNotifierItem", 0, tray.busName)
				lastHostRegistered = true
			} else if strings.HasSuffix(sig.Name, "StatusNotifierHostUnregistered") {
				log.Println("[Tray] Desktop System Tray Host unregistered (desktop shell logout/restart).")
				lastHostRegistered = false
			}

		case <-ticker.C:
			if !conn.Connected() {
				tm.cleanupActiveTray()
				select {
				case tm.wakeChan <- struct{}{}:
				default:
				}
				return
			}

			// Periodic Host verification & auto-reconnect
			var hostRegistered bool
			if v, err := watcher.GetProperty("org.kde.StatusNotifierWatcher.IsStatusNotifierHostRegistered"); err == nil {
				if b, ok := v.Value().(bool); ok {
					hostRegistered = b
				}
			}

			if hostRegistered {
				shouldReRegister := !lastHostRegistered
				if !shouldReRegister {
					// Verify our busName is actually listed in RegisteredStatusNotifierItems
					if itemsV, err := watcher.GetProperty("org.kde.StatusNotifierWatcher.RegisteredStatusNotifierItems"); err == nil {
						if items, ok := itemsV.Value().([]string); ok {
							found := false
							for _, it := range items {
								if strings.Contains(it, tray.busName) || strings.Contains(it, "CloudVault") {
									found = true
									break
								}
							}
							if !found {
								shouldReRegister = true
							}
						}
					}
				}

				if shouldReRegister {
					log.Printf("[Tray] Ensuring tray registration with active desktop host (%s)...", tray.busName)
					_ = watcher.Call("org.kde.StatusNotifierWatcher.RegisterStatusNotifierItem", 0, tray.busName)
					lastHostRegistered = true
				}
			} else {
				lastHostRegistered = false
			}

			updateLoop()
		}
	}
}

// Stop cleanly unregisters and destroys the StatusNotifierItem tray icon from KDE Plasma.
func (tm *TrayManager) Stop() {
	tm.mu.Lock()
	tm.desiredState = false
	tm.mu.Unlock()

	tm.cleanupActiveTray()

	select {
	case tm.wakeChan <- struct{}{}:
	default:
	}
	log.Println("[Tray] CloudVault StatusNotifierItem stopped and unregistered from KDE Plasma.")
}

// Sync starts or stops the tray icon based on enabled state.
func (tm *TrayManager) Sync(enabled bool, listenAddr string) {
	if enabled {
		tm.Start(listenAddr)
	} else {
		tm.Stop()
	}
}

// startKDETray initializes the StatusNotifierItem tray icon if running under KDE Plasma.
func startKDETray(listenAddr string) {
	GlobalTrayManager.Start(listenAddr)
}

// isUserTrayRunning checks if the standalone cloudvault --tray process is active.
func isUserTrayRunning() bool {
	currentPID := os.Getpid()
	out, err := exec.Command("pgrep", "-f", "cloudvault.*--tray").Output()
	if err != nil {
		return false
	}
	lines := strings.Fields(string(out))
	for _, pStr := range lines {
		if p, err := strconv.Atoi(pStr); err == nil && p != currentPID && p > 1 {
			return true
		}
	}
	return false
}

// ensureUserTrayService installs or removes the persistent user-level systemd service for the system tray.
func ensureUserTrayService(enabled bool) error {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return err
	}

	userSystemdDir := filepath.Join(userHome, ".config", "systemd", "user")
	servicePath := filepath.Join(userSystemdDir, "cloudvault-tray.service")

	// Ensure any stale autostart desktop file is purged so KDE Plasma does not create a duplicate
	autostartPath := filepath.Join(userHome, ".config", "autostart", "cloudvault-tray.desktop")
	_ = os.Remove(autostartPath)

	binPath := "/usr/local/bin/cloudvault"
	if _, err := os.Stat(binPath); err != nil {
		if exe, err := os.Executable(); err == nil {
			binPath = exe
		}
	}

	if enabled {
		_ = os.MkdirAll(userSystemdDir, 0755)

		serviceContent := fmt.Sprintf(`[Unit]
Description=CloudVault Desktop System Tray Status Notifier
PartOf=graphical-session.target
After=graphical-session.target

[Service]
Type=simple
ExecStart=%s --tray
Restart=always
RestartSec=3s

[Install]
WantedBy=graphical-session.target
`, binPath)
		_ = os.WriteFile(servicePath, []byte(serviceContent), 0644)

		_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
		_ = exec.Command("systemctl", "--user", "enable", "--now", "cloudvault-tray.service").Run()
	} else {
		_ = exec.Command("systemctl", "--user", "stop", "cloudvault-tray.service").Run()
		_ = exec.Command("systemctl", "--user", "disable", "cloudvault-tray.service").Run()
		_ = os.Remove(servicePath)
		_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
	}
	return nil
}


