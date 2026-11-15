package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"time"

	"cloudvault/internal/auth"
	"cloudvault/internal/system"
)

// killLingeringServerProcesses terminates any lingering standalone server processes.
func killLingeringServerProcesses() {
	currentPID := os.Getpid()
	out, err := exec.Command("pgrep", "-f", "cloudvault.*--server").Output()
	if err == nil {
		lines := strings.Fields(string(out))
		for _, pStr := range lines {
			if p, err := strconv.Atoi(pStr); err == nil && p != currentPID && p > 1 {
				_ = runPrivileged("kill", "-15", strconv.Itoa(p))
			}
		}
	}
}

// createAndInstallSystemdUnit generates and installs the systemd unit file to /etc/systemd/system/cloudvault.service.
func createAndInstallSystemdUnit(cfg *Config, out io.Writer) error {
	currentUser, err := user.Current()
	if err != nil {
		return fmt.Errorf("unable to detect current user: %w", err)
	}
	if sudoUser := os.Getenv("SUDO_USER"); sudoUser != "" {
		if u, err := user.Lookup(sudoUser); err == nil && u != nil {
			currentUser = u
		}
	}

	// The service runs the fixed installed copy, never a build inside a
	// project or download folder that may move (see selfheal.go).
	if _, err := syncInstalledBinary(currentExecutable()); err != nil {
		fmt.Fprintf(out, "%sWarning: %v%s\n", colYellow, err, ansiReset)
	}
	realExe := installedOrCurrent()
	if realExe == "" {
		return errors.New("unable to detect the executable path")
	}
	// The tray entry belongs to the invoking user ($HOME, or SUDO_USER's home under sudo).
	userHome := getUserHome()
	if os.Geteuid() == 0 && os.Getenv("SUDO_USER") != "" {
		userHome = currentUser.HomeDir
	}
	workDir := currentUser.HomeDir
	if workDir == "" {
		workDir = getUserHome()
	}
	if workDir == "" || workDir == "/home" {
		workDir = "/home/" + currentUser.Username
	}
	groupName := currentUser.Username
	if g, err := user.LookupGroupId(currentUser.Gid); err == nil && g.Name != "" {
		groupName = g.Name
	}

	desktopEnv := os.Getenv("XDG_CURRENT_DESKTOP")
	if desktopEnv == "" {
		desktopEnv = "KDE"
	}

	// Ensure config file exists in user's ~/.config before service starts
	if err := saveConfig(cfg); err != nil {
		return fmt.Errorf("could not save the config file: %w", err)
	}

	serviceContent := system.ServiceUnit(system.ServiceUnitParams{
		User:       currentUser.Username,
		Group:      groupName,
		WorkDir:    workDir,
		Home:       currentUser.HomeDir,
		Desktop:    desktopEnv,
		UID:        currentUser.Uid,
		Executable: realExe,
	})

	// A private temporary file (not a fixed name in the shared /tmp).
	tmp, err := os.CreateTemp("", "cloudvault-*.service")
	if err != nil {
		return fmt.Errorf("error writing temporary service file: %w", err)
	}
	tmpFile := tmp.Name()
	defer os.Remove(tmpFile)
	if _, err := tmp.WriteString(serviceContent); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("error writing temporary service file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("error writing temporary service file: %w", err)
	}

	fmt.Fprintf(out, "Configuring systemd service for user '%s' (UID %s)...\n", currentUser.Username, currentUser.Uid)
	if err := runPrivileged("cp", tmpFile, serviceUnitPath); err != nil {
		return fmt.Errorf("failed to install service file: %w", err)
	}
	if err := runPrivileged("systemctl", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload failed: %w", err)
	}

	// Desktop users get a tray icon showing whether the server is running.
	uid, gid := -1, -1
	if os.Geteuid() == 0 {
		uid, _ = strconv.Atoi(currentUser.Uid)
		gid, _ = strconv.Atoi(currentUser.Gid)
	}
	if err := installTrayAutostart(userHome, realExe, uid, gid); err != nil {
		fmt.Fprintf(out, "%sWarning: could not add the tray to your login: %v%s\n", colYellow, err, ansiReset)
	} else if os.Geteuid() != 0 {
		startTrayNow(realExe)
	}
	return nil
}

// installOrEnableSystemdService dynamically configures and enables systemd service for any user and host.
func installOrEnableSystemdService(cfg *Config) {
	fmt.Printf("\n%s[8] Enable CloudVault Run on Startup (systemd)%s\n", ansiBrightCyan, ansiReset)
	if err := createAndInstallSystemdUnit(cfg, os.Stdout); err != nil {
		fmt.Printf("Error installing systemd unit: %v\n", err)
		return
	}

	enableCmd := exec.Command("sudo", "systemctl", "enable", "--now", "cloudvault")
	enableCmd.Stdout = os.Stdout
	enableCmd.Stderr = os.Stderr
	enableCmd.Stdin = os.Stdin
	_ = enableCmd.Run()

	fmt.Printf("%sCloudVault service configured and enabled on startup!%s\n", ansiBrightGreen, ansiReset)
	time.Sleep(2 * time.Second)
}

// Talking to the running service: the dashboard's requests to the local
// CloudVault server's API (/api/system/*, /api/fs/*) go through callService.

// errStalePassword means the service still runs with an older master password.
var errStalePassword = errors.New("the running service did not accept the dashboard's password (it may still use an old one); restart it with [r]")

var errServiceDown = errors.New("CloudVault service is not running; start it on the dashboard with [3] Start the Server first")

// callService sends a request to the local CloudVault service with the
// dashboard's credentials. Errors are written for the user: not running,
// no answer in time, wrong password, or the server's own message.
func callService(cfg *Config, method, path string, payload any, timeout time.Duration) ([]byte, int, error) {
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, err
		}
		body = bytes.NewReader(data)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://"+dialListenAddr(cfg.ListenAddr)+path, body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.MasterPassword != "" {
		mgr := auth.NewManager()
		if err := mgr.Init(); err == nil {
			tok, _ := mgr.CreateSessionToken(5*time.Minute, cfg.MasterPassword)
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		var opErr *net.OpError
		switch {
		case errors.Is(err, syscall.ECONNREFUSED), errors.As(err, &opErr) && opErr.Op == "dial":
			return nil, 0, errServiceDown
		case errors.Is(err, context.DeadlineExceeded):
			return nil, 0, fmt.Errorf("the CloudVault service did not answer within %s", timeout)
		}
		return nil, 0, fmt.Errorf("could not reach the CloudVault service: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		switch {
		case resp.StatusCode == http.StatusUnauthorized:
			return data, resp.StatusCode, errStalePassword
		case e.Error != "":
			return data, resp.StatusCode, errors.New(e.Error)
		default:
			return data, resp.StatusCode, fmt.Errorf("the service answered %s", resp.Status)
		}
	}
	return data, resp.StatusCode, nil
}

// syncDebugWithRunningServer sends a notification to the background server to update debug mode.
func syncDebugWithRunningServer(enabled bool) {
	cfg := loadConfig()
	// Best effort: nothing is shown either way, and a server that is not
	// running has no debug mode to update.
	_, _, _ = callService(cfg, http.MethodPost, "/api/system/debug", map[string]bool{"verbose": enabled}, 500*time.Millisecond)
}
