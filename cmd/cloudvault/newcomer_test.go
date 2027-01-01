package main

import (
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/CeeSmag/dashygotui/dashtest"
	"github.com/CeeSmag/dashygotui/store"

	"cloudvault/internal/config"
	"cloudvault/internal/dashboard"
	"cloudvault/internal/dashboard/addons"
	"cloudvault/internal/release/fakegithub"
	"cloudvault/internal/system"
)

// The commands of the computer are stand-ins, the only ones in the PATH: they note what they
// are asked for in $W/ran, and the state they would leave as a file in $W.
var standIns = map[string]string{
	"sudo": `[ "$1" = -n ] && shift
[ -e "$W/allowed" ] || exit 1
[ "$1" = true ] && exit 0
echo "$*" >> "$W/ran"
case "$1" in
systemctl) exec "$@" ;;
systemd-run) for p in ffmpeg ffprobe pdftoppm; do echo '#!/bin/sh' > "$W/bin/$p"; /bin/chmod +x "$W/bin/$p"; done ;;
esac`,
	"systemctl": `case "$*" in
"start cloudvault") : > "$W/started" ;;
"enable cloudvault") : > "$W/enabled" ;;
"is-active --quiet cloudvault") [ -e "$W/started" ] ;;
show*) [ -e "$W/started" ] && echo ActiveState=active; [ -e "$W/enabled" ] && echo UnitFileState=enabled; exit 0 ;;
daemon-reload) ;;
*) exit 1 ;;
esac`,
	"apt-get": "",
}

// newcomer is somebody who has just downloaded CloudVault: a home with nothing in it but the
// address the server is to use, so that no test asks for the default one.
func newcomer(t *testing.T) (home, work string) {
	t.Helper()
	if _, err := os.Stat("/etc/systemd/system/cloudvault.service"); err == nil {
		t.Skip("CloudVault is installed on this computer, which is no new one")
	}
	home, work = t.TempDir(), t.TempDir()
	for k, v := range map[string]string{"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config"), "XDG_DATA_HOME": filepath.Join(home, ".local", "share"),
		"XDG_CACHE_HOME": filepath.Join(home, ".cache"), "XDG_STATE_HOME": filepath.Join(home, ".local", "state"), "XDG_RUNTIME_DIR": filepath.Join(home, "run"),
		"W": work, "PATH": filepath.Join(work, "bin")} {
		t.Setenv(k, v)
	}
	if err := os.Mkdir(filepath.Join(work, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, script := range standIns {
		if err := os.WriteFile(filepath.Join(work, "bin", name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	prevConf, prevRules := system.UFWConfPath, system.UFWRulesPaths
	t.Cleanup(func() { system.UFWConfPath, system.UFWRulesPaths = prevConf, prevRules })
	system.UFWConfPath, system.UFWRulesPaths = filepath.Join(work, "ufw.conf"), nil

	// The server comes when it is started. Until then its port is free.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().String()
	_ = ln.Close()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/ping" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `{"app":"cloudvault"}`)
	})}
	go func() {
		for look := time.NewTicker(5 * time.Millisecond); t.Context().Err() == nil; <-look.C {
			if _, err := os.Stat(filepath.Join(work, "started")); err == nil {
				if ln, err := net.Listen("tcp", address); err == nil {
					_ = server.Serve(ln)
				}
				return
			}
		}
	}()
	t.Cleanup(func() { _ = server.Close() })
	cfg := config.DefaultConfig()
	cfg.ListenAddr = address
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	return home, work
}

// made lists what is in home beside the settings that newcomer has put there.
func made(t *testing.T, home string) (files []string) {
	t.Helper()
	err := filepath.WalkDir(home, func(path string, _ fs.DirEntry, err error) error {
		if name := strings.TrimPrefix(path, home); name != "" && name != "/.config" && path != config.ConfigFilePath() {
			files = append(files, name)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// homeOnly offers no disk of the computer that the test runs on.
type homeOnly struct{ dashboard.Settings }

func (homeOnly) StoragePlaces() []system.Place {
	all := system.StoragePlaces()
	return all[len(all)-1:]
}

// The whole way of a newcomer, over the real look at the computer and the real services.
func TestTheWholeWayOfANewcomer(t *testing.T) {
	home, work := newcomer(t)
	fakegithub.New(t).OfferWeb(t, "1.0.0", map[string]string{"index.html": "x"})
	cfg, err := config.Load()
	if err != nil || !system.NotSetUp(*cfg) {
		t.Fatalf("it is a new computer: %v", err)
	}
	deps := newDashboardDeps(true)
	deps.Settings = homeOnly{deps.Settings}
	d := dashtest.New(t, dashboard.Config(store.NewMemory(), deps, addons.Map(), startView(cliOptions{}, true)...), 80, 70)

	// Looking changes nothing. The folder is measured beside the looks, so there are some.
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); {
		d.Tick()
	}
	d.RequireContains("Before You Start", "1. Master Password", "2. Storage Path", "Installs the binary", "man page", "systemd service", "listens on port", "5. Web App", "Downloads it from github.com", "ffmpeg and poppler-utils with apt-get")
	if files := made(t, home); len(files) > 0 {
		t.Fatalf("nobody has pressed Enter, and there is %q", files)
	}

	d.Advance(3 * time.Second)
	d.Press("enter")
	for range 2 {
		d.Type("three blue boats")
		d.Press("enter")
	}
	d.Tick()
	d.Advance(3 * time.Second)
	d.RequireContains("Select the Storage Directory", "\u276f [1] Home directory")
	d.Press("enter")
	d.Tick()
	if got := d.Execs(); len(got) != 1 {
		t.Fatalf("Execs = %q, want the password of the computer now\n%s", got, d.Screen())
	}
	if err := os.WriteFile(filepath.Join(work, "allowed"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	d.FinishExec(nil)
	for range 12 {
		d.Tick()
	}
	d.RequireContains("What Is Next", "ready")
	d.RequireAbsent("failed")

	if cfg = config.LoadConfig(); !config.VerifyPassword("three blue boats", cfg.MasterPassword) || cfg.StorageDir != filepath.Join(home, "VaultStorage") {
		t.Errorf("saved: %q, password %v", cfg.StorageDir, cfg.MasterPassword != "")
	}
	for _, path := range []string{"VaultStorage/.trash", ".local/bin/cloudvault", ".local/lib/cloudvault/cloudvault", ".local/share/applications/cloudvault.desktop", ".local/share/man/man1/cloudvault.1", ".local/share/cloudvault/web/1.0.0/index.html"} {
		if _, err := os.Stat(filepath.Join(home, path)); err != nil {
			t.Errorf("missing: %v", err)
		}
	}
	data, err := os.ReadFile(filepath.Join(work, "ran"))
	ran := strings.Split(string(data), "\n")
	for _, want := range []string{"systemctl daemon-reload", "systemctl start cloudvault", "systemctl enable cloudvault"} {
		if !slices.Contains(ran, want) {
			t.Errorf("as root there was no %q (%v) in\n%s", want, err, data)
		}
	}
}

// A new home has no settings file, and looking makes none. A server that runs does: the next
// start would take a missing one for lost.
func TestTheServerSavesTheSettingsItRunsWith(t *testing.T) {
	cfg, _ := diskCloud(t)
	if err := os.Remove(config.ConfigFilePath()); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(config.ConfigFilePath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("looking has made a settings file: %v", err)
	}
	mustServe(t, cfg)
	if _, err := config.Load(); err != nil {
		t.Errorf("the second start: %v", err)
	}
}
