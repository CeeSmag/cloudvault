package system_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cloudvault/internal/system"
)

func TestServiceUnit(t *testing.T) {
	unit := system.ServiceUnit(system.ServiceUnitParams{
		User:       "testuser",
		Group:      "testgroup",
		WorkDir:    "/home/testuser",
		Home:       "/home/testuser",
		Executable: "/home/testuser/.local/lib/cloudvault/cloudvault",
	})
	if got := system.UnitExecStart(unit); got != "/home/testuser/.local/lib/cloudvault/cloudvault" {
		t.Fatalf("ExecStart = %q", got)
	}
	if !system.UnitBelongsToHome(unit, "/home/testuser") || system.UnitBelongsToHome(unit, "/home/otheruser") {
		t.Fatal("Environment=HOME= must name the user's home")
	}
	if system.UnitNeedsUpgrade(unit) {
		t.Fatal("freshly generated unit must not need upgrade")
	}
	for _, line := range []string{
		"Documentation=man:cloudvault(1)",
		"Type=notify",
		"User=testuser",
		"Group=testgroup",
		"WorkingDirectory=/home/testuser",
		"Environment=HOME=/home/testuser",
		"ExecStart=/usr/bin/env /home/testuser/.local/lib/cloudvault/cloudvault --server",
		"ExecReload=/bin/kill -HUP $MAINPID",
		"WatchdogSec=30s",
		"Restart=on-failure",
		"TimeoutStartSec=30s",
		"TimeoutStopSec=15s",
		"SuccessExitStatus=75",      // the dashboard's restart (SIGUSR1) is not a failure
		"RestartForceExitStatus=75", // and systemd starts it again
		"SyslogIdentifier=cloudvault",
		"NoNewPrivileges=true",
		"PrivateTmp=true",
		"ProtectSystem=full",
		"ProtectClock=true",
		"ProtectHostname=true",
		"ProtectControlGroups=true",
		"ProtectKernelTunables=true",
		"ProtectKernelModules=true",
		"ProtectKernelLogs=true",
		"LockPersonality=true",
		"MemoryDenyWriteExecute=true",
		"RestrictNamespaces=true",
		"RestrictRealtime=true",
		"RestrictSUIDSGID=true",
		"SystemCallArchitectures=native",
	} {
		if !strings.Contains(unit, "\n"+line+"\n") {
			t.Errorf("unit is missing %q", line)
		}
	}
	for _, forbidden := range []string{
		"XDG_CURRENT_DESKTOP",
		"DBUS_SESSION_BUS_ADDRESS",
		"XDG_CONFIG_HOME",
	} {
		if strings.Contains(unit, forbidden) {
			t.Errorf("headless server unit must not contain %q when unset", forbidden)
		}
	}

	// Custom XDG_CONFIG_HOME is propagated when explicitly provided.
	customUnit := system.ServiceUnit(system.ServiceUnitParams{
		User:          "testuser",
		Group:         "testgroup",
		WorkDir:       "/home/testuser",
		Home:          "/home/testuser",
		XDGConfigHome: "/custom/xdg",
		Executable:    "/home/testuser/.local/lib/cloudvault/cloudvault",
	})
	if !strings.Contains(customUnit, "\nEnvironment=XDG_CONFIG_HOME=/custom/xdg\n") {
		t.Errorf("expected XDG_CONFIG_HOME in custom unit:\n%s", customUnit)
	}
}

func TestCloudVaultOnline(t *testing.T) {
	// The first version said so already. Other programs answer as well, some to every address.
	for says, online := range map[string]bool{
		`{"app":"cloudvault","status":"ok","version":"1.0.0","features":["resumable_uploads"]}`: true,
		`{"app":"another","status":"ok"}`: false, `<!DOCTYPE html><title>cloudvault</title>`: false, ``: false,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/ping" {
				_, _ = io.WriteString(w, says)
			}
		}))
		if ok, url := system.CloudVaultOnline(strings.TrimPrefix(srv.URL, "http://")); ok != online || url != srv.URL+"/" {
			t.Errorf("%s: %v %q", says, ok, url)
		}
		srv.Close()
	}
	if ok, _ := system.CloudVaultOnline("127.0.0.1:1"); ok {
		t.Fatal("nothing listens on 127.0.0.1:1")
	}
}
