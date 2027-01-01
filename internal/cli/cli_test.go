package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/cli"
	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/system"
)

type fakeLocalClient struct {
	tailscale    localapi.TailscaleStatus
	tailscaleErr error
	updateErr    error
	lastUpdate   *localapi.TailscaleUpdate
	doctor       diag.DoctorReport
	doctorErr    error
	logs         []diag.LogEntry
	logsErr      error
	lastLogQuery string
}

func (f *fakeLocalClient) GetSettings(_ context.Context, _ config.Config) (localapi.SettingsSnapshot, error) {
	return localapi.SettingsSnapshot{WebappEnabled: true}, nil
}

func (f *fakeLocalClient) GetTailscale(_ context.Context, _ config.Config) (localapi.TailscaleStatus, error) {
	return f.tailscale, f.tailscaleErr
}

func (f *fakeLocalClient) UpdateTailscale(_ context.Context, _ config.Config, req localapi.TailscaleUpdate) (localapi.TailscaleUpdateResponse, error) {
	cp := req
	f.lastUpdate = &cp
	return localapi.TailscaleUpdateResponse{Success: f.updateErr == nil}, f.updateErr
}

func (f *fakeLocalClient) GetDebugReport(_ context.Context, _ config.Config, dst any) error {
	if f.doctorErr != nil {
		return f.doctorErr
	}
	b, _ := json.Marshal(f.doctor)
	return json.Unmarshal(b, dst)
}

func (f *fakeLocalClient) GetLogs(_ context.Context, _ config.Config, query string, dst any) error {
	f.lastLogQuery = query
	if f.logsErr != nil {
		return f.logsErr
	}
	b, _ := json.Marshal(map[string]any{"total": len(f.logs), "logs": f.logs})
	return json.Unmarshal(b, dst)
}

func testDeps(t *testing.T, cfg *config.Config, fc *fakeLocalClient) (cli.Deps, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	t.Setenv("NO_COLOR", "1")
	t.Setenv("XDG_STATE_HOME", t.TempDir()) // the note of the chosen folders
	t.Setenv("XDG_DATA_HOME", t.TempDir())  // the web app
	var out, errOut bytes.Buffer
	d := cli.Deps{
		Stdin:  strings.NewReader(""),
		Stdout: &out,
		Stderr: &errOut,
		LoadConfig: func() *config.Config {
			cp := *cfg
			return &cp
		},
		UpdateConfig: func(mut func(*config.Config)) error {
			mut(cfg)
			return nil
		},
		ConfigPath: func() string { return "/tmp/test-config.json" },
		LocalAPI:   fc,
		ServiceStatus: func() system.ServiceStatus {
			return system.ServiceStatus{Active: true, Enabled: true, PID: 4242, UptimeStr: "Active (running)"}
		},
		CheckStorage:  func(config.Config) error { return nil },
		CheckListen:   func(string) error { return nil },
		ServiceOnline: func(string) (bool, string) { return true, "127.0.0.1:8080" },
		DetectScope:   func() system.ServiceScope { return system.ScopeUser },
		StartService: func(_ context.Context, scope system.ServiceScope) (string, error) {
			return "started:" + string(scope), nil
		},
		StopService: func(_ context.Context, scope system.ServiceScope) (string, error) {
			return "stopped:" + string(scope), nil
		},
		RestartService: func(_ context.Context, scope system.ServiceScope) (string, error) {
			return "restarted:" + string(scope), nil
		},
		ReloadService: func(_ context.Context) (string, error) {
			return "reloaded", nil
		},
		InstallService: func(scope system.ServiceScope, _ config.Config, w io.Writer) error {
			_, _ = io.WriteString(w, "installed-svc:"+string(scope)+"\n")
			return nil
		},
		UninstallService: func(scope system.ServiceScope, w io.Writer) error {
			_, _ = io.WriteString(w, "uninstalled-svc:"+string(scope)+"\n")
			return nil
		},
		SetBootEnabled: func(scope system.ServiceScope, enabled bool) (string, error) {
			if enabled {
				return "boot-on:" + string(scope), nil
			}
			return "boot-off:" + string(scope), nil
		},
		RenderUnit: func(scope system.ServiceScope) (string, error) {
			return "[Unit]\nDescription=" + string(scope) + "\n", nil
		},
		RunDoctorOffline: func(*config.Config) diag.DoctorReport {
			return diag.DoctorReport{
				OverallStatus: "DEGRADED",
				Checks:        []diag.DoctorCheckItem{{Name: "Storage", Status: "WARN", Details: "offline check", Error: "warn detail"}},
			}
		},
		RunJournalctl: func(_ context.Context, scope system.ServiceScope, limit int, follow bool, w, _ io.Writer) error {
			_, _ = io.WriteString(w, "journal:"+string(scope)+"\n")
			_ = limit
			_ = follow
			return nil
		},
		InstallBinary: func(scope system.ServiceScope, w io.Writer) error {
			_, _ = io.WriteString(w, "install-bin:"+string(scope)+"\n")
			return nil
		},
		ReadUpdate: func() system.Update { return system.Update{} },
	}
	return d, &out, &errOut
}

func TestIsSubcommandAndHelp(t *testing.T) {
	for _, cmd := range []string{"status", "start", "stop", "restart", "reload", "service", "doctor", "logs", "tailscale", "webapp", "update", "config", "completion", "install", "version", "help"} {
		if !cli.IsSubcommand(cmd) {
			t.Errorf("IsSubcommand(%q) = false, want true", cmd)
		}
	}
	for _, non := range []string{"", "--server", "-h", "unknown", "serve"} {
		if cli.IsSubcommand(non) {
			t.Errorf("IsSubcommand(%q) = true, want false", non)
		}
	}

	cfg := config.DefaultConfig()
	d, out, errOut := testDeps(t, cfg, &fakeLocalClient{})
	if code := cli.Run(context.Background(), []string{"help"}, d); code != cli.ExitOK {
		t.Fatalf("help exit = %d, want 0", code)
	}
	if !strings.Contains(out.String(), "Commands:") {
		t.Errorf("help output missing Commands: %s", out.String())
	}

	out.Reset()
	if code := cli.Run(context.Background(), []string{"help", "serve"}, d); code != cli.ExitOK || !strings.Contains(out.String(), "cloudvault serve") {
		t.Fatalf("help serve = %d %q", code, out.String())
	}
	out.Reset()
	if code := cli.Run(context.Background(), []string{"help", "status"}, d); code != cli.ExitOK || !strings.Contains(out.String(), "cloudvault status") {
		t.Fatalf("help status = %d %q", code, out.String())
	}
	if code := cli.Run(context.Background(), []string{"help", "nope"}, d); code != cli.ExitUsage || errOut.Len() == 0 {
		t.Fatalf("help nope = %d %q", code, errOut.String())
	}
	if code := cli.Run(context.Background(), []string{"bogus"}, d); code != cli.ExitUsage {
		t.Fatalf("bogus exit = %d, want 2", code)
	}
}

func TestStatusCommand(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.TailscaleEnabled = true
	fc := &fakeLocalClient{
		tailscale: localapi.TailscaleStatus{Enabled: true, Connected: true, ServeURL: "https://cv.ts.net"},
	}
	d, out, _ := testDeps(t, cfg, fc)

	if code := cli.Run(context.Background(), []string{"status"}, d); code != cli.ExitOK {
		t.Fatalf("status exit = %d", code)
	}
	if !strings.Contains(out.String(), "online") || !strings.Contains(out.String(), "https://cv.ts.net") || !strings.Contains(out.String(), "pid=4242") {
		t.Errorf("unexpected status text:\n%s", out.String())
	}

	out.Reset()
	if code := cli.Run(context.Background(), []string{"status", "--json"}, d); code != cli.ExitOK {
		t.Fatalf("status --json exit = %d", code)
	}
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	if got["online"] != true || got["tailscale_url"] != "https://cv.ts.net" {
		t.Errorf("unexpected status json: %v", got)
	}
}

func TestServiceLifecycleCommands(t *testing.T) {
	cfg := config.DefaultConfig()
	d, out, _ := testDeps(t, cfg, &fakeLocalClient{})

	cases := []struct {
		args []string
		want string
		code int
	}{
		{[]string{"start"}, "started:user", cli.ExitOK},
		{[]string{"start", "--system"}, "started:system", cli.ExitOK},
		{[]string{"start", "--user", "--system"}, "", cli.ExitUsage},
		{[]string{"stop", "--user"}, "stopped:user", cli.ExitOK},
		{[]string{"restart"}, "restarted:user", cli.ExitOK},
		{[]string{"reload"}, "reloaded", cli.ExitOK},
		{[]string{"service", "install", "--user"}, "installed-svc:user", cli.ExitOK},
		{[]string{"service", "install"}, "installed-svc:system", cli.ExitOK},
		{[]string{"service", "uninstall"}, "uninstalled-svc:user", cli.ExitOK},
		{[]string{"service", "boot", "on"}, "boot-on:user", cli.ExitOK},
		{[]string{"service", "boot", "off", "--system"}, "boot-off:system", cli.ExitOK},
		{[]string{"service", "boot", "maybe"}, "", cli.ExitUsage},
		{[]string{"service", "unit", "--user"}, "Description=user", cli.ExitOK},
		{[]string{"service"}, "", cli.ExitUsage},
		{[]string{"service", "bad"}, "", cli.ExitUsage},
	}

	for _, tc := range cases {
		out.Reset()
		gotCode := cli.Run(context.Background(), tc.args, d)
		if gotCode != tc.code {
			t.Errorf("Run(%v) = %d, want %d", tc.args, gotCode, tc.code)
		}
		if tc.want != "" && !strings.Contains(out.String(), tc.want) {
			t.Errorf("Run(%v) out = %q, want substring %q", tc.args, out.String(), tc.want)
		}
	}
}

func TestDoctorCommandLiveAndOffline(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WebappEnabled = false // there is no web app, and nobody misses it
	fc := &fakeLocalClient{
		doctor: diag.DoctorReport{
			OverallStatus: "HEALTHY",
			Checks:        []diag.DoctorCheckItem{{Name: "Storage", Status: "PASS", Details: "ok"}},
		},
	}
	d, out, _ := testDeps(t, cfg, fc)

	if code := cli.Run(context.Background(), []string{"doctor"}, d); code != cli.ExitOK {
		t.Fatalf("live healthy doctor exit = %d, want 0", code)
	}
	if !strings.Contains(out.String(), "HEALTHY") || !strings.Contains(out.String(), "(live)") {
		t.Errorf("unexpected doctor output: %s", out.String())
	}

	// Offline degraded fallback returns exit code 1 and still emits valid JSON.
	fc.doctorErr = localapi.ErrServiceDown
	out.Reset()
	if code := cli.Run(context.Background(), []string{"doctor", "--json"}, d); code != cli.ExitError {
		t.Fatalf("offline degraded doctor exit = %d, want 1", code)
	}
	var rep diag.DoctorReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil || rep.OverallStatus != "DEGRADED" {
		t.Fatalf("offline doctor JSON = %+v, err=%v", rep, err)
	}
}

func TestLogsCommand(t *testing.T) {
	cfg := config.DefaultConfig()
	fc := &fakeLocalClient{
		logs: []diag.LogEntry{
			{Timestamp: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Level: diag.LevelError, Category: "HTTP", Message: "boom"},
		},
	}
	d, out, _ := testDeps(t, cfg, fc)

	if code := cli.Run(context.Background(), []string{"logs", "-n", "25", "--level", "warn", "--category", "http"}, d); code != cli.ExitOK {
		t.Fatalf("logs exit = %d", code)
	}
	if !strings.Contains(fc.lastLogQuery, "limit=25") || !strings.Contains(fc.lastLogQuery, "level=WARN") || !strings.Contains(fc.lastLogQuery, "category=HTTP") {
		t.Errorf("unexpected log query: %q", fc.lastLogQuery)
	}
	if !strings.Contains(out.String(), "boom") {
		t.Errorf("logs output missing message: %s", out.String())
	}

	// JSON output.
	out.Reset()
	if code := cli.Run(context.Background(), []string{"logs", "--json"}, d); code != cli.ExitOK || !strings.Contains(out.String(), `"total": 1`) {
		t.Fatalf("logs --json = %d %s", code, out.String())
	}

	// Follow delegates to journalctl.
	out.Reset()
	if code := cli.Run(context.Background(), []string{"logs", "-f"}, d); code != cli.ExitOK || !strings.Contains(out.String(), "journal:user") {
		t.Fatalf("logs -f = %d %s", code, out.String())
	}

	// Fallback to journalctl when live API fails.
	fc.logsErr = localapi.ErrServiceDown
	out.Reset()
	if code := cli.Run(context.Background(), []string{"logs"}, d); code != cli.ExitOK || !strings.Contains(out.String(), "journal:user") {
		t.Fatalf("logs fallback = %d %s", code, out.String())
	}
	if code := cli.Run(context.Background(), []string{"logs", "--json"}, d); code != cli.ExitError {
		t.Fatalf("logs --json offline = %d, want 1", code)
	}
	if code := cli.Run(context.Background(), []string{"logs", "-n", "0"}, d); code != cli.ExitUsage {
		t.Fatalf("logs -n 0 = %d, want 2", code)
	}
}

func TestTailscaleCommand(t *testing.T) {
	cfg := config.DefaultConfig()
	fc := &fakeLocalClient{
		tailscale: localapi.TailscaleStatus{
			Enabled:      true,
			Connected:    true,
			Hostname:     "cloudvault-box",
			IP:           "100.64.0.1",
			ServeURL:     "https://cloudvault-box.ts.net",
			BackendState: "Running",
		},
	}
	d, out, _ := testDeps(t, cfg, fc)

	if code := cli.Run(context.Background(), []string{"tailscale", "status"}, d); code != cli.ExitOK || !strings.Contains(out.String(), "cloudvault-box") {
		t.Fatalf("tailscale status = %d %s", code, out.String())
	}
	out.Reset()
	if code := cli.Run(context.Background(), []string{"tailscale", "url"}, d); code != cli.ExitOK || strings.TrimSpace(out.String()) != "https://cloudvault-box.ts.net" {
		t.Fatalf("tailscale url = %d %q", code, out.String())
	}
	out.Reset()
	if code := cli.Run(context.Background(), []string{"tailscale", "enable"}, d); code != cli.ExitOK || !cfg.TailscaleEnabled || fc.lastUpdate == nil || fc.lastUpdate.Enabled == nil || !*fc.lastUpdate.Enabled {
		t.Fatalf("tailscale enable failed: code=%d cfg=%v upd=%+v", code, cfg.TailscaleEnabled, fc.lastUpdate)
	}
	out.Reset()
	if code := cli.Run(context.Background(), []string{"tailscale", "disable"}, d); code != cli.ExitOK || cfg.TailscaleEnabled {
		t.Fatalf("tailscale disable failed: code=%d", code)
	}
	out.Reset()
	fc.tailscale.Enabled, fc.tailscale.Connected = false, false // and the server remembers its address
	if code := cli.Run(context.Background(), []string{"tailscale", "url"}, d); code != cli.ExitError || out.String() != "" {
		t.Fatalf("tailscale url of a node that is off = %d %q", code, out.String())
	}
	if code := cli.Run(context.Background(), []string{"tailscale", "https", "on"}, d); code != cli.ExitOK || !cfg.TailscaleHTTPS {
		t.Fatalf("tailscale https on failed: code=%d", code)
	}
	if code := cli.Run(context.Background(), []string{"tailscale", "https", "invalid"}, d); code != cli.ExitUsage {
		t.Fatalf("tailscale https invalid = %d, want 2", code)
	}
}

func TestConfigCommandRedactsSecretsAndUpdatesKeys(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.MasterPassword = "super-secret-hash-value"
	cfg.TailscaleAuthKey = "tskey-auth-secret-12345"
	d, out, errOut := testDeps(t, cfg, &fakeLocalClient{})

	if code := cli.Run(context.Background(), []string{"config", "path"}, d); code != cli.ExitOK || strings.TrimSpace(out.String()) != "/tmp/test-config.json" {
		t.Fatalf("config path = %d %q", code, out.String())
	}

	out.Reset()
	if code := cli.Run(context.Background(), []string{"config", "show", "--json"}, d); code != cli.ExitOK {
		t.Fatalf("config show --json = %d", code)
	}
	if strings.Contains(out.String(), "super-secret") || strings.Contains(out.String(), "tskey-auth") {
		t.Fatalf("config show leaked secrets:\n%s", out.String())
	}
	if !strings.Contains(out.String(), `"master_password": "<set>"`) || !strings.Contains(out.String(), `"tailscale_auth_key": "<set>"`) {
		t.Errorf("config show did not redact secrets:\n%s", out.String())
	}

	out.Reset()
	if code := cli.Run(context.Background(), []string{"config", "get", "master_password"}, d); code != cli.ExitOK || strings.TrimSpace(out.String()) != "<set>" {
		t.Fatalf("config get master_password = %d %q", code, out.String())
	}

	// Refuse secret mutation via CLI argv.
	errOut.Reset()
	if code := cli.Run(context.Background(), []string{"config", "set", "master_password", "newpw"}, d); code != cli.ExitUsage {
		t.Fatalf("config set master_password = %d, want 2", code)
	}
	if cfg.MasterPassword != "super-secret-hash-value" {
		t.Fatal("master_password was unexpectedly mutated")
	}

	// Nobody has chosen a number of files at once, so it is automatic.
	out.Reset()
	if code := cli.Run(context.Background(), []string{"config", "get", "upload_workers_mode"}, d); code != cli.ExitOK || out.String() != "auto\n" {
		t.Errorf("config get upload_workers_mode = %d, %q", code, out.String())
	}

	// Valid mutations.
	for _, tc := range []struct {
		key, val string
	}{
		{"listen_addr", "127.0.0.1:9000"},
		{"debug", "true"},
		{"webapp_enabled", "false"},
		{"storage_limit_mb", "4096"},
		{"trash_ttl_days", "14"},
		{"upload_workers_mode", "auto"},
		{"upload_workers", "8"},
		{"rescan_minutes", "10"},
	} {
		out.Reset()
		if code := cli.Run(context.Background(), []string{"config", "set", tc.key, tc.val}, d); code != cli.ExitOK {
			t.Errorf("config set %s %s = %d (err=%s)", tc.key, tc.val, code, errOut.String())
		}
	}
	if cfg.ListenAddr != "127.0.0.1:9000" || !cfg.Debug || cfg.WebappEnabled || cfg.StorageLimitMB != 4096 || cfg.TrashTTLDays != 14 || cfg.UploadWorkers != 8 || cfg.UploadWorkersMode != "manual" {
		t.Errorf("config updates not reflected: %+v", cfg)
	}

	// Invalid values rejected with exit 2.
	for _, args := range [][]string{
		{"config", "set", "debug", "notabool"},
		{"config", "set", "storage_limit_mb", "-5"},
		{"config", "set", "upload_workers_mode", "turbo"},
		{"config", "set", "nonexistent", "1"},
		{"config", "get", "nonexistent"},
	} {
		if code := cli.Run(context.Background(), args, d); code != cli.ExitUsage {
			t.Errorf("Run(%v) = %d, want 2", args, code)
		}
	}
}

func TestCompletionInstallVersionAndErrors(t *testing.T) {
	cfg := config.DefaultConfig()
	d, out, _ := testDeps(t, cfg, &fakeLocalClient{})

	for _, shell := range []string{"bash", "zsh", "fish"} {
		out.Reset()
		if code := cli.Run(context.Background(), []string{"completion", shell}, d); code != cli.ExitOK || out.Len() < 50 {
			t.Errorf("completion %s = %d len=%d", shell, code, out.Len())
		}
	}
	if code := cli.Run(context.Background(), []string{"completion", "tcsh"}, d); code != cli.ExitUsage {
		t.Errorf("completion tcsh = %d, want 2", code)
	}

	out.Reset()
	if code := cli.Run(context.Background(), []string{"install", "--user", "--no-prompt"}, d); code != cli.ExitOK || !strings.Contains(out.String(), "install-bin:user") {
		t.Fatalf("install --user = %d %q", code, out.String())
	}
	if code := cli.Run(context.Background(), []string{"install", "--user", "--system"}, d); code != cli.ExitUsage {
		t.Fatalf("install conflicting flags = %d, want 2", code)
	}

	out.Reset()
	if code := cli.Run(context.Background(), []string{"version", "--json"}, d); code != cli.ExitOK || !strings.Contains(out.String(), `"version"`) {
		t.Fatalf("version --json = %d %q", code, out.String())
	}
	out.Reset()
	if code := cli.Run(context.Background(), []string{"version"}, d); code != cli.ExitOK || !strings.HasPrefix(out.String(), "cloudvault ") {
		t.Fatalf("version = %d %q", code, out.String())
	}

	// Propagate runtime error as ExitError (1).
	d.ReloadService = func(context.Context) (string, error) { return "", errors.New("boom") }
	if code := cli.Run(context.Background(), []string{"reload"}, d); code != cli.ExitError {
		t.Fatalf("reload error exit = %d, want 1", code)
	}
}
