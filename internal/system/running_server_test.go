package system

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
	"cloudvault/internal/rows"
)

// runningServer answers /api/system/settings like the CloudVault server of this
// machine, whatever address the config says, and returns a client for it.
func runningServer(t *testing.T, answer http.HandlerFunc) *localapi.Client {
	t.Helper()
	srv := httptest.NewServer(answer)
	t.Cleanup(srv.Close)
	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}}}
	t.Cleanup(hc.CloseIdleConnections)
	return localapi.NewClient(localapi.WithHTTPClient(hc))
}

// answerSettings answers with the settings cfg describes, as a server that
// started with it does, after change.
func answerSettings(cfg config.Config, change func(map[string]any)) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		a := map[string]any{
			"storage_limit_mb": cfg.StorageLimitMB, "disk_reserve_mb": cfg.DiskReserveMB, "ignore_os_junk": cfg.IgnoreOSJunk,
			"webapp_enabled": cfg.WebappEnabled, "hardware_accel": config.NormalizeHardwareAccel(cfg.HardwareAccel),
			"upload_workers": config.NormalizeUploadWorkers(cfg.UploadWorkers), "upload_workers_mode": cfg.UploadWorkersMode,
			"trash_ttl_days": 30, "listen_addr": cfg.ListenAddr, "storage_mark": localapi.FolderMark(config.ResolveStorageDir(cfg.StorageDir)),
		}
		change(a)
		_ = json.NewEncoder(w).Encode(a)
	}
}

// What the running server does not use yet waits for a restart, and what it
// does not tell is no difference.
func TestPendingSettingsOfTheRunningServer(t *testing.T) {
	started := savedConfig(t)
	installFakeSystem(t)
	prev := serviceOnline
	t.Cleanup(func() { serviceOnline = prev })
	serviceOnline = func(string) bool { return true }
	same := func(map[string]any) {}
	older := func(a map[string]any) {
		delete(a, "trash_ttl_days")
		delete(a, "listen_addr")
		delete(a, "storage_mark")
	}
	workers := func(mode string) func(map[string]any) { // a number that no computer of today has saved
		return func(a map[string]any) { a["upload_workers"], a["upload_workers_mode"] = 9999, mode }
	}
	tests := map[string]struct {
		change func(*config.Config)
		server func(map[string]any)
		want   bool
	}{
		"nothing changed":                  {func(*config.Config) {}, same, false},
		"another folder":                   {func(c *config.Config) { c.StorageDir = t.TempDir() }, same, true},
		"the same folder, written in full": {func(c *config.Config) { c.StorageDir += "/" }, same, false},
		"a relative folder, which each process starts elsewhere": {func(c *config.Config) { c.StorageDir = "files" }, same, false},
		"another address":                                       {func(c *config.Config) { c.ListenAddr = "0.0.0.0:1" }, same, true},
		"the same address, with a space":                        {func(c *config.Config) { c.ListenAddr += " " }, same, false},
		"other days for the trash":                              {func(c *config.Config) { c.TrashTTLDays = 365 }, same, true},
		"no days set, which is the default":                     {func(c *config.Config) { c.TrashTTLDays = 0 }, same, false},
		"an older server, another folder":                       {func(c *config.Config) { c.StorageDir = t.TempDir() }, older, false},
		"an older server, another address":                      {func(c *config.Config) { c.ListenAddr = "0.0.0.0:1" }, older, false},
		"an older server, other days":                           {func(c *config.Config) { c.TrashTTLDays = 365 }, older, false},
		"automatic, and the server has measured another number": {func(*config.Config) {}, workers("auto"), false},
		"a number of one's own instead of automatic":            {func(c *config.Config) { c.UploadWorkersMode = "manual" }, workers("auto"), true},
		"automatic instead of a number":                         {func(*config.Config) {}, workers("manual"), true},
		"another number of one's own":                           {func(c *config.Config) { c.UploadWorkersMode = "manual" }, workers("manual"), true},
		"an older server, which does not tell who chose it":     {func(*config.Config) {}, workers(""), true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			saved := started
			tt.change(&saved)
			st := ReadServiceStateWith(t.Context(), saved, runningServer(t, answerSettings(started, tt.server)))
			if st.Pending.Any() != tt.want {
				t.Errorf("waits for a restart = %v, want %v: %+v", !tt.want, tt.want, st.Pending)
			}
		})
	}
}

// After a new port was saved nothing answers there, but the server still runs on
// the old one: it is asked over the control socket, and is not shown as stopped.
func TestServerThatRunsOnItsOldAddressIsOnline(t *testing.T) {
	saved := savedConfig(t)
	installFakeSystem(t)
	fakeService(t, 4242, true, false, nil)
	client := runningServer(t, answerSettings(saved, func(a map[string]any) { a["listen_addr"] = "127.0.0.1:2" }))
	if st := ReadServiceStateWith(t.Context(), saved, client); !st.Online || !st.Pending.Any() {
		t.Fatalf("online %v, pending %+v: want a running server that waits for a restart", st.Online, st.Pending)
	}

	serviceStatus = func() ServiceStatus { return ServiceStatus{} }
	if st := ReadServiceStateWith(t.Context(), saved, client); st.Online || st.Pending.Any() {
		t.Fatalf("a stopped service is asked nothing: online %v, pending %+v", st.Online, st.Pending)
	}
}

// Keep Deleted Files is saved, and the running server is told; the message says
// which of the two happened and what is left to do.
func TestSetTrashDays(t *testing.T) {
	var told []int
	answers := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var u localapi.SettingsUpdate
			if err := json.NewDecoder(r.Body).Decode(&u); err == nil && u.TrashDays != nil && r.Method == http.MethodPost {
				told = append(told, *u.TrashDays)
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	tests := map[string]struct {
		server  http.HandlerFunc // nil: the server is stopped
		says    string
		wantErr bool
	}{
		"told":                    {answers(http.StatusOK, `{"trash_ttl_days":365}`), "set to 365 days. It is in use now.", false},
		"stopped":                 {nil, "It is in use from the next start.", false},
		"an older server":         {answers(http.StatusOK, `{"webapp_enabled":true}`), rows.Restart, false},
		"it has the old password": {answers(http.StatusUnauthorized, `{}`), rows.Restart, false},
		"it fails":                {answers(http.StatusInternalServerError, `{"error":"disk full"}`), "saved, but not in use yet: Enter tries again, or " + rows.Restart + ". Reason: disk full", true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			savedConfig(t)
			told = nil
			s := Settings{} // 127.0.0.1:1, where nothing answers
			if tt.server != nil {
				s.API = runningServer(t, tt.server)
			}
			msg, err := s.SetTrashDays(t.Context(), " 365 ")
			if err != nil {
				msg = err.Error()
			}
			if (err != nil) != tt.wantErr || !strings.Contains(msg, tt.says) {
				t.Errorf("SetTrashDays = %q, %v; want %q", msg, err, tt.says)
			}
			if tt.server != nil && !slices.Equal(told, []int{365}) {
				t.Errorf("the server was told %v", told)
			}
			if got := config.LoadConfig().TrashTTLDays; got != 365 {
				t.Errorf("saved %d days, want 365", got)
			}
		})
	}

	t.Run("it runs and cannot be told", func(t *testing.T) {
		savedConfig(t)
		installFakeSystem(t)
		fakeService(t, 4242, true, false, nil)
		if msg, err := (Settings{}).SetTrashDays(t.Context(), "365"); err != nil || !strings.Contains(msg, rows.Restart) {
			t.Errorf("SetTrashDays = %q, %v", msg, err)
		}
	})

	savedConfig(t)
	for _, bad := range []string{"", "x", "0", "-1", "3651", "1.5"} {
		if msg, err := (Settings{}).SetTrashDays(t.Context(), bad); err == nil {
			t.Errorf("%q must be refused, got %q", bad, msg)
		}
	}
	if got := config.LoadConfig().TrashTTLDays; got != config.DefaultTrashDays {
		t.Errorf("a refused number was saved: %d", got)
	}
}

// The web app is turned off in the server that runs, also while a new address
// waits for its restart. When it cannot be told, the message does not say that
// the web app is off.
func TestSetWebappTellsTheRunningServer(t *testing.T) {
	for name, tt := range map[string]struct {
		active  bool
		status  int // what the server answers with, 0: nothing answers
		says    string
		wantErr bool
	}{
		"it runs on its old address": {true, http.StatusOK, "Off: browsers find nothing", false},
		"it is stopped":              {false, 0, "Off: browsers find nothing", false},
		"it runs and cannot be told": {true, 0, "It is in use after a restart: " + rows.Restart, false},
		"it has the old password":    {true, http.StatusUnauthorized, "It is in use after a restart: " + rows.Restart, false},
		"it fails":                   {true, http.StatusInternalServerError, "saved, but not in use yet", true},
	} {
		t.Run(name, func(t *testing.T) {
			saved := savedConfig(t)
			installFakeSystem(t)
			fakeService(t, 4242, true, false, nil) // nothing answers on the new address
			if !tt.active {
				serviceStatus = func() ServiceStatus { return ServiceStatus{} }
			}
			told := false
			s := Settings{} // 127.0.0.1:1, where nothing answers
			if tt.status != 0 {
				s.API = runningServer(t, func(w http.ResponseWriter, r *http.Request) {
					var u localapi.SettingsUpdate
					told = json.NewDecoder(r.Body).Decode(&u) == nil && u.WebappEnabled != nil && !*u.WebappEnabled
					w.WriteHeader(tt.status)
					answerSettings(saved, func(a map[string]any) { a["listen_addr"] = "127.0.0.1:2" })(w, r)
				})
			}
			msg, err := s.SetWebapp(t.Context(), "off")
			if err != nil {
				msg = err.Error()
			}
			if (err != nil) != tt.wantErr || !strings.Contains(msg, tt.says) || told != (tt.status != 0) {
				t.Errorf("SetWebapp = %q, %v, told %v; want %q", msg, err, told, tt.says)
			}
			if config.LoadConfig().WebappEnabled {
				t.Error("it is not saved")
			}
		})
	}
}
