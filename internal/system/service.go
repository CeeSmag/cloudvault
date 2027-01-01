package system

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cloudvault/internal/config"
)

// ServiceStatus represents systemctl status information.
type ServiceStatus struct {
	Active      bool
	Enabled     bool
	UptimeStr   string
	PID         int
	ActiveEnter time.Time
}

// CloudVaultServiceStatus reads the state of the cloudvault unit, that of the
// user's own account when CloudVault runs as one, with `systemctl show` (no sudo needed).
func CloudVaultServiceStatus() ServiceStatus {
	st := ServiceStatus{
		UptimeStr: "Inactive",
	}
	if DetectServiceScope() == ScopeSystem && othersService() != nil {
		return st
	}
	out, err := serviceCommand("systemctl", "show", "cloudvault",
		"-p", "ActiveState",
		"-p", "UnitFileState",
		"-p", "MainPID",
		"-p", "ActiveEnterTimestamp",
	).Output()
	if err != nil {
		return st
	}

	lines := strings.Split(string(out), "\n")
	var rawTimestamp string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "ActiveState=") {
			st.Active = (strings.TrimPrefix(l, "ActiveState=") == "active")
		} else if strings.HasPrefix(l, "UnitFileState=") {
			st.Enabled = (strings.TrimPrefix(l, "UnitFileState=") == "enabled")
		} else if strings.HasPrefix(l, "MainPID=") {
			if pid, err := strconv.Atoi(strings.TrimPrefix(l, "MainPID=")); err == nil {
				st.PID = pid
			}
		} else if strings.HasPrefix(l, "ActiveEnterTimestamp=") {
			rawTimestamp = strings.TrimPrefix(l, "ActiveEnterTimestamp=")
		}
	}

	if st.Active && rawTimestamp != "" {
		layouts := []string{
			"Mon 2006-01-02 15:04:05 MST",
			"2006-01-02 15:04:05 MST",
			time.ANSIC,
		}
		for _, layout := range layouts {
			t, err := time.Parse(layout, rawTimestamp)
			if err == nil {
				st.ActiveEnter = t
				st.UptimeStr = "Active (running) - Uptime: " + uptimeText(time.Since(t))
				break
			}
		}
		if st.UptimeStr == "Inactive" {
			st.UptimeStr = "Active (running)"
		}
	}

	return st
}

func uptimeText(d time.Duration) string {
	hours, minutes := int(d.Hours()), int(d.Minutes())%60
	switch {
	case hours == 0:
		return fmt.Sprintf("%dm", minutes)
	case hours < 24:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	}
	return fmt.Sprintf("%dd %dh", hours/24, hours%24)
}

var onlineProbeClient = &http.Client{
	Timeout: 1500 * time.Millisecond,
	Transport: &http.Transport{
		MaxIdleConns:        4,
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     30 * time.Second,
	},
}

// CloudVaultOnline reports whether the CloudVault of this account answers at its listen
// address; the URL is returned too.
func CloudVaultOnline(addr string) (bool, string) {
	_, answers := cloudVaultAnswers(addr)
	return answers && !anothersPort(ListenPort(addr)), "http://" + config.DialListenAddr(addr) + "/"
}

// cloudVaultAnswers tells a CloudVault from another program. Every version with a ping names
// itself there, and says which one it is.
func cloudVaultAnswers(addr string) (version string, answers bool) {
	resp, err := onlineProbeClient.Get("http://" + config.DialListenAddr(addr) + "/api/ping")
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	var ping struct {
		App     string `json:"app"`
		Version string `json:"version"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&ping)
	return ping.Version, err == nil && ping.App == "cloudvault"
}

// procNet has the tables of who listens where (a variable for tests).
var procNet = "/proc/net"

// anothersPort reports whether another account than this one listens on port. Where nobody
// can tell it is ours.
func anothersPort(port string) (anothers bool) {
	me, err := resolveTargetUser()
	number, perr := strconv.Atoi(port)
	if err != nil || perr != nil {
		return false
	}
	for _, table := range []string{"tcp", "tcp6"} {
		data, _ := os.ReadFile(filepath.Join(procNet, table))
		for line := range strings.Lines(string(data)) {
			f := strings.Fields(line) // [1] is the address, [3] is 0A for one who listens, and [7] the account
			if len(f) > 7 && f[3] == "0A" && strings.HasSuffix(f[1], fmt.Sprintf(":%04X", number)) {
				if f[7] == me.Uid {
					return false
				}
				anothers = true
			}
		}
	}
	return anothers
}

// ServiceUnitParams are the values written into the cloudvault systemd unit.
type ServiceUnitParams struct {
	User          string
	Group         string
	WorkDir       string
	Home          string
	XDGConfigHome string // optional absolute XDG_CONFIG_HOME
	XDGDataHome   string // optional absolute XDG_DATA_HOME, where the web app is
	XDGStateHome  string // optional absolute XDG_STATE_HOME
	XDGRuntimeDir string // optional absolute XDG_RUNTIME_DIR
	Executable    string
}

func sanitizeUnitValue(s string) string {
	s = strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(s)
	return strings.TrimSpace(s)
}

func escapeUnitSpecifiers(s string) string {
	return strings.ReplaceAll(sanitizeUnitValue(s), "%", "%%")
}

// viaEnv stands before the program in ExecStart, and has to stay: SELinux (Fedora) forbids
// systemd to run a program from a home folder, but not to run env, which then runs it.
const viaEnv = "/usr/bin/env "

func quoteUnitPath(p string) string {
	clean := escapeUnitSpecifiers(p)
	if strings.ContainsAny(clean, " \t\"\\") {
		r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
		return `"` + r.Replace(clean) + `"`
	}
	return clean
}

func formatOptionalEnvLines(p ServiceUnitParams) string {
	var b strings.Builder
	if xdg := escapeUnitSpecifiers(p.XDGConfigHome); xdg != "" {
		fmt.Fprintf(&b, "Environment=XDG_CONFIG_HOME=%s\n", xdg)
	}
	if xdg := escapeUnitSpecifiers(p.XDGDataHome); xdg != "" {
		fmt.Fprintf(&b, "Environment=XDG_DATA_HOME=%s\n", xdg)
	}
	if xdg := escapeUnitSpecifiers(p.XDGStateHome); xdg != "" {
		fmt.Fprintf(&b, "Environment=XDG_STATE_HOME=%s\n", xdg)
	}
	if xdg := escapeUnitSpecifiers(p.XDGRuntimeDir); xdg != "" {
		fmt.Fprintf(&b, "Environment=XDG_RUNTIME_DIR=%s\n", xdg)
	}
	return b.String()
}

// ServiceUnit is the text of /etc/systemd/system/cloudvault.service. The start is tried
// for five minutes, as the disk with the files may come late when the computer starts.
func ServiceUnit(p ServiceUnitParams) string {
	envLines := formatOptionalEnvLines(p)
	return fmt.Sprintf(`[Unit]
Description=CloudVault Personal Cloud Storage & Web File Manager
Documentation=man:cloudvault(1)
After=network.target network-online.target
Wants=network-online.target
StartLimitIntervalSec=600s
StartLimitBurst=60

[Service]
Type=notify
User=%s
Group=%s
WorkingDirectory=%s
Environment=HOME=%s
%sExecStart=%s%s --server
ExecReload=/bin/kill -HUP $MAINPID
WatchdogSec=30s
Restart=on-failure
RestartSec=5s
TimeoutStartSec=30s
TimeoutStopSec=15s
# Exit 75 is a restart the dashboard asked for (SIGUSR1, no sudo needed):
# started again, and not logged as a failure.
SuccessExitStatus=75
RestartForceExitStatus=75
LimitNOFILE=65536
StandardOutput=journal
StandardError=journal
SyslogIdentifier=cloudvault
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=full
ProtectClock=true
ProtectHostname=true
ProtectControlGroups=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectKernelLogs=true
LockPersonality=true
MemoryDenyWriteExecute=true
RestrictNamespaces=true
RestrictRealtime=true
RestrictSUIDSGID=true
SystemCallArchitectures=native

[Install]
WantedBy=multi-user.target
`, sanitizeUnitValue(p.User), sanitizeUnitValue(p.Group), escapeUnitSpecifiers(p.WorkDir), escapeUnitSpecifiers(p.Home), envLines, viaEnv, quoteUnitPath(p.Executable))
}

// UserServiceUnit is the text of ~/.config/systemd/user/cloudvault.service
// (rootless systemd user unit requiring zero sudo).
func UserServiceUnit(p ServiceUnitParams) string {
	envLines := formatOptionalEnvLines(p)
	return fmt.Sprintf(`[Unit]
Description=CloudVault Personal Cloud Storage & Web File Manager (User Service)
Documentation=man:cloudvault(1)
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=600s
StartLimitBurst=60

[Service]
Type=notify
WorkingDirectory=%s
%sExecStart=%s%s --server
ExecReload=/bin/kill -HUP $MAINPID
WatchdogSec=30s
Restart=on-failure
RestartSec=5s
TimeoutStartSec=30s
TimeoutStopSec=15s
SuccessExitStatus=75
RestartForceExitStatus=75
LimitNOFILE=65536
StandardOutput=journal
StandardError=journal
SyslogIdentifier=cloudvault
NoNewPrivileges=true
PrivateTmp=true
LockPersonality=true
MemoryDenyWriteExecute=true
RestrictRealtime=true
RestrictSUIDSGID=true
SystemCallArchitectures=native

[Install]
WantedBy=default.target
`, escapeUnitSpecifiers(p.WorkDir), envLines, viaEnv, quoteUnitPath(p.Executable))
}
