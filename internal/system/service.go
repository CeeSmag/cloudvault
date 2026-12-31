package system

import (
	"fmt"
	"io"
	"net/http"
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
				dur := time.Since(t)
				if dur < time.Hour {
					st.UptimeStr = fmt.Sprintf("Active (running) - Uptime: %dm", int(dur.Minutes()))
				} else if dur < 24*time.Hour {
					st.UptimeStr = fmt.Sprintf("Active (running) - Uptime: %dh %dm", int(dur.Hours()), int(dur.Minutes())%60)
				} else {
					days := int(dur.Hours()) / 24
					hours := int(dur.Hours()) % 24
					st.UptimeStr = fmt.Sprintf("Active (running) - Uptime: %dd %dh", days, hours)
				}
				break
			}
		}
		if st.UptimeStr == "Inactive" {
			st.UptimeStr = "Active (running)"
		}
	}

	return st
}

var onlineProbeClient = &http.Client{
	Timeout: 1500 * time.Millisecond,
	Transport: &http.Transport{
		MaxIdleConns:        4,
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     30 * time.Second,
	},
}

// CloudVaultOnline checks if the CloudVault HTTP server answers on its listen
// address. Any HTTP answer counts; the URL that was tried is returned too.
func CloudVaultOnline(addr string) (bool, string) {
	hostAddr := config.DialListenAddr(addr)
	targetURL := "http://" + hostAddr + "/"

	req, err := http.NewRequest(http.MethodGet, targetURL, nil)
	if err != nil {
		return false, targetURL
	}

	resp, err := onlineProbeClient.Do(req)
	if err != nil {
		return false, targetURL
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	return true, targetURL
}

// ServiceUnitParams are the values written into the cloudvault systemd unit.
type ServiceUnitParams struct {
	User          string
	Group         string
	WorkDir       string
	Home          string
	XDGConfigHome string // optional absolute XDG_CONFIG_HOME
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
%sExecStart=%s --server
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
`, sanitizeUnitValue(p.User), sanitizeUnitValue(p.Group), escapeUnitSpecifiers(p.WorkDir), escapeUnitSpecifiers(p.Home), envLines, quoteUnitPath(p.Executable))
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
%sExecStart=%s --server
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
`, escapeUnitSpecifiers(p.WorkDir), envLines, quoteUnitPath(p.Executable))
}
