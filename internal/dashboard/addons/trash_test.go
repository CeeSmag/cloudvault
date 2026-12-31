package addons

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/CeeSmag/dashygotui/dashtest"

	"cloudvault/internal/config"
	"cloudvault/internal/dashboard"
	"cloudvault/internal/dashboard/fakebackend"
	"cloudvault/internal/storage"
	"cloudvault/internal/system"
)

// The trash is measured every half minute at most, so what was just deleted is not in the
// count. On a real folder, with the real settings: it does not go without a question.
func TestWhatWasJustDeletedIsNotEmptiedUnasked(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("XDG_RUNTIME_DIR", home)
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:1" // nothing answers
	st, err := storage.New(storage.Options{RootDir: cfg.StorageDir, TrashDir: cfg.TrashDir})
	if err := errors.Join(err, config.SaveConfig(cfg)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := os.WriteFile(filepath.Join(cfg.StorageDir, "photo.jpg"), []byte("the only copy"), 0o600); err != nil {
		t.Fatal(err)
	}

	real, end := system.Settings{Vault: &system.VaultMeter{}}, time.Now().Add(10*time.Second)
	for !real.ReadSettings(*cfg).Vault.Ready { // the walk is in the background
		if time.Now().After(end) {
			t.Fatal("never measured")
		}
	}
	if _, err := st.MoveToTrash(t.Context(), "/photo.jpg", ""); err != nil { // by mistake, in the web app
		t.Fatal(err)
	}
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Settings = real.ReadSettings(*cfg) })
	deps, conf := b.Deps(), testConfig(b)
	deps.Settings = real
	conf.Poll = dashboard.Config(nil, deps, Map()).Poll
	d := dashtest.New(t, conf, 140, 45)
	d.Tick()
	d.Press("1", "2", "enter")
	if n, err := st.TrashCount(); n != 1 || err != nil {
		t.Errorf("%d files are left in the trash (%v), and nobody was asked", n, err)
	}
	d.RequireContains("The trash was empty when it was last measured.")
}
