package cli_test

import (
	"context"
	"errors"
	"io"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/cli"
	"cloudvault/internal/config"
	"cloudvault/internal/system"
)

// A setting changed on the command line is used by the running server at once
// where that is possible, and where it is not the command says what to do.
func TestConfigSetTellsTheRunningServer(t *testing.T) {
	const now, restart = "Applied to the running server.", "cloudvault restart"
	for key, tt := range map[string]struct {
		value, says string
		reloads     bool
		node        bool // the Tailscale node is told by itself
	}{
		"trash_ttl_days":     {"365", now, true, false},
		"webapp_enabled":     {"false", now, true, false},
		"ignore_os_junk":     {"false", now, true, false},
		"update_check":       {"false", now, true, false},
		"storage_limit_mb":   {"4096", now, true, false},
		"disk_reserve_mb":    {"2048", now, true, false},
		"hardware_accel":     {"cpu", now, true, false},
		"upload_workers":     {"2", now, true, false},
		"debug":              {"true", now, true, false},
		"tailscale_https":    {"false", now, false, true},
		"tailscale_hostname": {"office", now, false, true},
		"listen_addr":        {"127.0.0.1:9000", restart, false, false},
		"trash_dir":          {"/srv/trash", restart, false, false},
		"rescan_minutes":     {"10", restart, false, false},
	} {
		t.Run(key, func(t *testing.T) {
			set := func(change func(*cli.Deps, *fakeLocalClient)) (code int, said string, reloaded bool, fc *fakeLocalClient) {
				fc = &fakeLocalClient{}
				d, out, errOut := testDeps(t, config.DefaultConfig(), fc)
				reload := d.ReloadService
				d.ReloadService = func(ctx context.Context) (string, error) { reloaded = true; return reload(ctx) }
				change(&d, fc)
				code = cli.Run(t.Context(), []string{"config", "set", key, tt.value}, d)
				return code, out.String() + errOut.String(), reloaded, fc
			}

			code, said, reloaded, fc := set(func(*cli.Deps, *fakeLocalClient) {})
			if code != cli.ExitOK || !strings.Contains(said, "Updated "+key+".") || !strings.Contains(said, tt.says) || reloaded != tt.reloads || (fc.lastUpdate != nil) != tt.node {
				t.Errorf("code %d, %q, reloaded %v, node told %v", code, said, reloaded, fc.lastUpdate != nil)
			}
			if tt.node && (fc.lastUpdate.AuthKey != nil || fc.lastUpdate.ResetNode || !reflect.DeepEqual(*fc.lastUpdate.Enabled, false)) {
				t.Errorf("the node was told more than was changed: %+v", *fc.lastUpdate)
			}

			code, said, reloaded, fc = set(func(d *cli.Deps, _ *fakeLocalClient) {
				d.ServiceOnline = func(string) (bool, string) { return false, "" }
				d.ServiceStatus = func() system.ServiceStatus { return system.ServiceStatus{} }
			})
			if code != cli.ExitOK || !strings.Contains(said, "Applied on the next start of the server") || reloaded || fc.lastUpdate != nil {
				t.Errorf("a stopped server: code %d, %q, told %v", code, said, reloaded || fc.lastUpdate != nil)
			}

			code, said, reloaded, fc = set(func(d *cli.Deps, _ *fakeLocalClient) { // its new address waits for a restart
				d.ServiceOnline = func(string) (bool, string) { return false, "" }
			})
			if code != cli.ExitOK || !strings.Contains(said, tt.says) || reloaded != tt.reloads || (fc.lastUpdate != nil) != tt.node {
				t.Errorf("a server on its old address: code %d, %q, reloaded %v, node told %v", code, said, reloaded, fc.lastUpdate != nil)
			}

			if tt.says == restart {
				return
			}
			code, said, _, _ = set(func(d *cli.Deps, fc *fakeLocalClient) {
				fc.updateErr = localapi.ErrStalePassword
				d.ReloadService = func(context.Context) (string, error) { return "", errors.New("not permitted") }
			})
			if code != cli.ExitError || !strings.Contains(said, "still uses the old value") || !strings.Contains(said, restart) {
				t.Errorf("a server that cannot be told: code %d, %q", code, said)
			}
		})
	}
}

// With a settings file that cannot be used every command that goes by it says so
// and does nothing. A server can still be stopped, and removed.
func TestCommandsWithADamagedSettingsFile(t *testing.T) {
	const damaged = "invalid configuration file /srv/config.json: line 3"
	for command, works := range map[string]bool{
		"status": false, "start": false, "restart": false, "reload": false, "doctor": false, "logs": false,
		"tailscale status": false, "tailscale enable": false, "config show": false, "config get debug": false,
		"config set debug true": false, "service install": false, "service boot on": false,
		"stop": true, "service uninstall": true, "config path": true, "version": true, "help": true, "completion bash": true,
	} {
		t.Run(command, func(t *testing.T) {
			cfg := config.DefaultConfig()
			d, out, errOut := testDeps(t, cfg, &fakeLocalClient{})
			d.CheckConfig = func() error { return errors.New(damaged) }
			code := cli.Run(t.Context(), strings.Fields(command), d)
			if works != (code == cli.ExitOK) || works == strings.Contains(errOut.String(), damaged) || !works && (out.Len() > 0 || cfg.Debug || cfg.TailscaleEnabled) {
				t.Errorf("code %d, stdout %q, stderr %q", code, out, errOut)
			}
		})
	}
}

// The completions offer the keys that there are, and an old name says the new one.
func TestConfigKeysThatAreOffered(t *testing.T) {
	d, out, errOut := testDeps(t, config.DefaultConfig(), &fakeLocalClient{})
	if code := cli.Run(t.Context(), []string{"completion", "bash"}, d); code != cli.ExitOK {
		t.Fatalf("completion = %d", code)
	}
	keys := regexp.MustCompile(`-W "(listen_addr [^"]*)"`).FindStringSubmatch(out.String())
	if keys == nil {
		t.Fatal("the completions offer no keys")
	}
	for _, key := range strings.Fields(keys[1]) {
		if code := cli.Run(t.Context(), []string{"config", "get", key}, d); code != cli.ExitOK {
			t.Errorf("%s is offered, and config get = %d: %s", key, code, errOut)
		}
	}
	errOut.Reset()
	if code := cli.Run(t.Context(), []string{"config", "set", "debug_mode", "true"}, d); code != cli.ExitUsage || !strings.Contains(errOut.String(), "cloudvault config set debug true") {
		t.Errorf("config set debug_mode = %d, %q", code, errOut)
	}
}

// The command line refuses the address that [5] LAN Access refuses.
func TestConfigSetListenAddrIsChecked(t *testing.T) {
	cfg := config.DefaultConfig()
	saved := cfg.ListenAddr
	d, _, errOut := testDeps(t, cfg, &fakeLocalClient{})
	d.CheckListen = cli.DefaultDeps().CheckListen
	if code := cli.Run(t.Context(), []string{"config", "set", "listen_addr", "8090"}, d); code != cli.ExitUsage || cfg.ListenAddr != saved || !strings.Contains(errOut.String(), "use an IP address and a port") {
		t.Errorf("code %d, saved %q: %s", code, cfg.ListenAddr, errOut)
	}
}

// A script gives the password on standard input, where no list of processes shows it.
func TestConfigSetMasterPasswordFromStandardInput(t *testing.T) {
	cfg := config.DefaultConfig()
	d, out, errOut := testDeps(t, cfg, &fakeLocalClient{})
	for typed, want := range map[string]int{"short\n": cli.ExitUsage, "": cli.ExitUsage, " three blue boats\r\n": cli.ExitOK} {
		cfg.MasterPassword = ""
		d.Stdin = strings.NewReader(typed)
		if code := cli.Run(t.Context(), []string{"config", "set", "master_password", "-"}, d); code != want || code == cli.ExitOK && cfg.MasterPassword != " three blue boats" {
			t.Errorf("%q: code %d, saved %q: %s", typed, code, cfg.MasterPassword, errOut)
		}
	}
	if !strings.Contains(out.String(), "Restart required: cloudvault restart") || strings.Contains(out.String()+errOut.String(), "blue") {
		t.Errorf("it says %q %q", out, errOut)
	}
	if code := cli.Run(t.Context(), []string{"config", "set", "master_password", "three blue boats"}, d); code != cli.ExitUsage || !strings.Contains(errOut.String(), "master_password -") {
		t.Errorf("on the command line: %d %s", code, errOut)
	}
}

// endless is a pipe without an end, and without an end of a line.
type endless struct{ read int }

func (e *endless) Read(p []byte) (int, error) {
	if e.read += len(p); e.read > 64<<20 {
		return 0, io.EOF // so that this test ends
	}
	copy(p, strings.Repeat("y", len(p)))
	return len(p), nil
}

// It is not read into the memory, and no part of it becomes the password.
func TestAPasswordFromAPipeWithoutAnEnd(t *testing.T) {
	cfg, pipe := config.DefaultConfig(), &endless{}
	d, _, errOut := testDeps(t, cfg, &fakeLocalClient{})
	d.Stdin = pipe
	code := cli.Run(t.Context(), []string{"config", "set", "master_password", "-"}, d)
	if pipe.read > 1<<20 || code == cli.ExitOK || cfg.MasterPassword != "" {
		t.Errorf("read %d MB, code %d, %s, a password is set: %v", pipe.read>>20, code, errOut.String(), cfg.MasterPassword != "")
	}
}
