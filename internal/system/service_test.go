package system_test

import (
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
		Desktop:    "KDE",
		UID:        "1000",
		Executable: "/home/testuser/.local/lib/cloudvault/cloudvault",
	})
	if got := system.UnitExecStart(unit); got != "/home/testuser/.local/lib/cloudvault/cloudvault" {
		t.Fatalf("ExecStart = %q", got)
	}
	if !system.UnitBelongsToHome(unit, "/home/testuser") || system.UnitBelongsToHome(unit, "/home/otheruser") {
		t.Fatal("Environment=HOME= must name the user's home")
	}
	for _, line := range []string{
		"User=testuser",
		"Group=testgroup",
		"WorkingDirectory=/home/testuser",
		"Environment=XDG_CURRENT_DESKTOP=KDE",
		"Environment=DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
		"ExecStart=/home/testuser/.local/lib/cloudvault/cloudvault --server",
		"Restart=on-failure",
		"SuccessExitStatus=75",      // the dashboard's restart (SIGUSR1) is not a failure
		"RestartForceExitStatus=75", // and systemd starts it again
	} {
		if !strings.Contains(unit, "\n"+line+"\n") {
			t.Errorf("unit is missing %q", line)
		}
	}
}

func TestCloudVaultOnline(t *testing.T) {
	// Any HTTP answer counts, even a refusal.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	if ok, url := system.CloudVaultOnline(addr); !ok || url != srv.URL+"/" {
		t.Fatalf("running server: %v %q", ok, url)
	}
	if ok, _ := system.CloudVaultOnline("127.0.0.1:1"); ok {
		t.Fatal("nothing listens on 127.0.0.1:1")
	}
}
