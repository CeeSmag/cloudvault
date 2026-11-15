package tui

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"

	"cloudvault/internal/config"
)

// realTestBackend is the real backend on the temp home, with the service
// address pointed at a closed port so nothing reaches a running CloudVault.
func realTestBackend(t *testing.T) *realBackend {
	t.Helper()
	freshConfigDir(t)
	cfg := defaultConfig()
	cfg.MasterPassword = "test-password"
	cfg.ListenAddr = "127.0.0.1:1"
	cfg.StorageDir = t.TempDir()
	if err := saveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	return newRealBackend(loadConfig())
}

func TestRealBackendSetConfig(t *testing.T) {
	origPad, origGap := btSectionPadding, btSectionGap
	t.Cleanup(func() {
		btSectionPadding = origPad
		btSectionGap = origGap
	})
	b := realTestBackend(t)
	bad := map[string]string{
		setPassword:      "  ",
		setListen:        "not-an-address",
		setTrashTTL:      "-3",
		setHardwareAccel: "invalid-gpu",
		setTSHostname:    "!!!",
		setTSKey:         "",
		setSectionGap:    "15",
	}
	for key, value := range bad {
		if _, err := b.SetConfig(key, value); err == nil {
			t.Errorf("%s=%q must be refused", key, value)
		}
	}
	if got := loadConfig(); !config.VerifyPassword("test-password", got.MasterPassword) {
		t.Fatal("refused values must not be saved")
	}

	ok := map[string]string{
		setPassword:      "a", // any length is allowed
		setTrashTTL:      "14",
		setHardwareAccel: "nvenc",
		setTSHostname:    "Office PC",
		setTSKey:         "tskey-auth-example",
		setListen:        "127.0.0.1:2",
		setSectionGap:    "4",
		setColorPalette:  "dracula",
	}
	for key, value := range ok {
		msg, err := b.SetConfig(key, value)
		if err != nil || msg == "" {
			t.Errorf("%s=%q: %q %v", key, value, msg, err)
		}
	}
	got := loadConfig()
	if !config.VerifyPassword("a", got.MasterPassword) || got.TrashTTLDays != 14 || got.HardwareAccel != "nvenc" ||
		got.TailscaleHostname != "cloudvault-office-pc" || got.TailscaleAuthKey != "tskey-auth-example" || !got.TailscaleEnabled ||
		got.ListenAddr != "127.0.0.1:2" || got.ColorPalette != "dracula" {
		t.Fatalf("saved: %+v", got)
	}
	if b.Config().TailscaleHostname != "cloudvault-office-pc" {
		t.Fatal("Config() reflects saved changes")
	}
	if msg, _ := b.SetConfig(setTSKey, "clear"); !strings.Contains(msg, "cleared") || loadConfig().TailscaleAuthKey != "" {
		t.Fatalf("clear: %q", msg)
	}
	if msg, _ := b.SetConfig(setListen, "127.0.0.1:3"); !strings.Contains(msg, "port changed") {
		t.Fatalf("a port change mentions the firewall: %q", msg)
	}
}

func TestRealBackendTailscaleToggleWhileServiceDown(t *testing.T) {
	b := realTestBackend(t)
	msg, err := b.Do(actTSHTTPS, "")
	if err != nil || !strings.Contains(msg, "applies when the service starts") {
		t.Fatalf("%q %v", msg, err)
	}
	if loadConfig().TailscaleHTTPS == defaultConfig().TailscaleHTTPS {
		t.Fatal("the toggle is saved")
	}
	if _, err := b.Do(actTSLogin, ""); !errors.Is(err, errServiceDown) {
		t.Fatalf("login needs the service: %v", err)
	}
	if _, err := b.Do(actOpenWeb, ""); err == nil || !strings.Contains(err.Error(), "start it with [3] Start the Server first") {
		t.Fatalf("open web: %v", err)
	}
	if _, err := b.Do("nonsense", ""); err == nil {
		t.Fatal("unknown action")
	}
}

func TestRealBackendResetAllWhileServiceDown(t *testing.T) {
	b := realTestBackend(t)
	_ = os.MkdirAll(getTailscaleStateDir(), 0700)
	if _, err := b.Do(actResetAll, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(getTailscaleStateDir()); !os.IsNotExist(err) {
		t.Fatal("the Tailscale identity is deleted")
	}
	if loadConfig().MasterPassword != "" {
		t.Fatal("no password after a reset")
	}
}

func TestNonInteractiveSudoIsRestored(t *testing.T) {
	restore := useNonInteractiveSudo() // swapped in, never called here: tests must not run sudo
	restore()
	if err := runPrivileged("true"); err == nil || !strings.Contains(err.Error(), "blocked in tests") {
		t.Fatalf("the test stub must be back: %v", err)
	}
	if _, err := runPrivilegedOutput("true"); err == nil || !strings.Contains(err.Error(), "blocked in tests") {
		t.Fatalf("the test stub must be back: %v", err)
	}
}

func TestSudoErrorIsOneLine(t *testing.T) {
	err := sudoError(errors.New("exit status 1"), []byte("line one\nsudo: a password is required\n"))
	if err == nil || err.Error() != "sudo: a password is required" {
		t.Fatalf("%v", err)
	}
	if sudoError(nil, []byte("x")) != nil {
		t.Fatal("no error")
	}
}

func TestRealBackendSavesTheJunkFileFilter(t *testing.T) {
	b := realTestBackend(t)
	if !loadConfig().IgnoreOSJunk {
		t.Fatal("the junk file filter must be ON by default")
	}
	msg, err := b.SetConfig(setIgnoreJunk, "off")
	if err != nil || !strings.Contains(msg, "OFF") || loadConfig().IgnoreOSJunk {
		t.Fatalf("off: %q %v (saved %v)", msg, err, loadConfig().IgnoreOSJunk)
	}
	msg, err = b.SetConfig(setIgnoreJunk, "on")
	if err != nil || !strings.Contains(msg, "ON") || !loadConfig().IgnoreOSJunk {
		t.Fatalf("on: %q %v (saved %v)", msg, err, loadConfig().IgnoreOSJunk)
	}
	if _, err := b.SetConfig(setIgnoreJunk, "maybe"); err == nil {
		t.Error("a value that is neither on nor off must be refused")
	}
	if !loadConfig().IgnoreOSJunk {
		t.Error("a refused value must not change the setting")
	}
}

// The storage settings are checked against the real disk of the temporary
// storage folder before they are saved.
func TestRealBackendStorageSettings(t *testing.T) {
	b := realTestBackend(t)
	facts, err := b.SpaceFacts()
	if err != nil || facts.FreeBytes <= 0 {
		t.Fatalf("SpaceFacts: %+v %v", facts, err)
	}
	freeMB := facts.FreeBytes >> 20
	for key, value := range map[string]string{
		setStorageLimit: "lots",
		setDiskReserve:  "-1",
	} {
		if _, err := b.SetConfig(key, value); err == nil {
			t.Errorf("%s=%q must be refused", key, value)
		}
	}
	for _, value := range []string{"100MB", strconv.FormatInt(freeMB*4, 10)} {
		if _, err := b.SetConfig(setStorageLimit, value); err == nil {
			t.Errorf("storage limit %s must be refused", value)
		}
	}
	for _, value := range []string{"499", strconv.FormatInt(freeMB+1024, 10)} {
		if _, err := b.SetConfig(setDiskReserve, value); err == nil {
			t.Errorf("reserve %s must be refused", value)
		}
	}
	if got := loadConfig(); got.StorageLimitMB != 0 || got.DiskReserveMB != config.DefaultDiskReserveMB {
		t.Fatalf("refused values were saved: limit %d reserve %d", got.StorageLimitMB, got.DiskReserveMB)
	}

	if freeMB < 2*1024 {
		t.Skipf("only %d MB free on the test disk", freeMB)
	}
	if msg, err := b.SetConfig(setDiskReserve, "500MB"); err != nil || !strings.Contains(msg, "500 MB") {
		t.Fatalf("reserve 500MB: %q %v", msg, err)
	}
	if msg, err := b.SetConfig(setStorageLimit, "1GB"); err != nil || !strings.Contains(msg, "1 GB") {
		t.Fatalf("limit 1GB: %q %v", msg, err)
	}
	if got := loadConfig(); got.StorageLimitMB != 1024 || got.DiskReserveMB != 500 {
		t.Fatalf("saved: limit %d reserve %d", got.StorageLimitMB, got.DiskReserveMB)
	}
	if msg, err := b.SetConfig(setStorageLimit, "0"); err != nil || !strings.Contains(msg, "Max Storage") {
		t.Fatalf("Max Storage: %q %v", msg, err)
	}
	if got := loadConfig(); got.StorageLimitMB != 0 {
		t.Fatalf("Max Storage was not saved: %d", got.StorageLimitMB)
	}
}
