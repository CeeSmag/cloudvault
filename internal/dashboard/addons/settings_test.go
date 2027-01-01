package addons

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"cloudvault/internal/config"
	"cloudvault/internal/dashboard"
	"cloudvault/internal/dashboard/fakebackend"
	"cloudvault/internal/system"
)

// The master password is typed twice, and a new one has 8 characters.
func TestMasterPasswordIsTypedTwice(t *testing.T) {
	b := fakebackend.New()
	waitsAfter(b, "set_password")
	d := start(t, b)
	d.Press("1", "enter")
	d.Type("7 chars")
	d.Press("enter")
	d.RequireContains("needs at least 8 characters")
	d.Press("ctrl+u")
	d.Type("test-password")
	d.Press("enter")
	requireCalls(t, b)
	d.Type("test-pasword")
	d.Press("enter")
	requireCalls(t, b) // a slip locks nobody out
	d.RequireAbsent("test-pas")

	d.Press("esc", "1", "enter")
	for range 2 {
		d.Type("test-password")
		d.Press("enter")
	}
	requireCalls(t, b, "set_password test-password")
	d.RequireContains("Restart Now?")
	d.Press("enter")
	requireCalls(t, b, "set_password test-password", "restart")
}

// waitsAfter has the server go on with what it uses when this is saved.
func waitsAfter(b *fakebackend.Backend, call string) {
	b.During = func(name string) {
		if name == call {
			b.Update(func(s *dashboard.Snapshot) {
				s.Service.Pending.Listen, s.Service.Pending.StorageDir, s.Service.Pending.Password = call == "set_listen", call == "set_storage_folder", call == "set_password"
			})
		}
	}
}

func TestMasterPasswordOfAStoppedServer(t *testing.T) {
	b := fakebackend.New()
	b.Update(stopped)
	waitsAfter(b, "set_password")
	d := start(t, b)
	d.Press("1", "enter")
	for range 2 {
		d.Type("test-password")
		d.Press("enter")
	}
	requireCalls(t, b, "set_password test-password")
	d.RequireAbsent("Restart Now?")
}

// What a running server takes over only at its next start is followed by the question
// whether to restart it now. A choice that the server uses already is not, and neither is
// one after which it would not start again.
func TestTheRestartIsOfferedAfterAChange(t *testing.T) {
	who := []string{"5", "enter", "1", "enter"}
	tests := map[string]struct {
		before func(*dashboard.Snapshot)
		keys   []string
		call   string
		waits  bool
		asks   bool
	}{
		"localhost only":     {nil, append(who, "2", "enter"), "set_listen 127.0.0.1:8080", true, true},
		"the address of now": {nil, append(who, "1", "enter"), "set_listen 0.0.0.0:8080", false, false},
		"a stopped server":   {stopped, append(who, "2", "enter"), "set_listen 127.0.0.1:8080", true, false},
		"its disk is not here": {func(s *dashboard.Snapshot) { s.Service.StorageGone, s.Service.StorageProblem = "gone", "not found" },
			append(who, "2", "enter"), "set_listen 127.0.0.1:8080", true, false},
		"back to what is used": {func(s *dashboard.Snapshot) {
			s.Service.Listen, s.Service.OnNetwork, s.Service.Pending.Listen = "127.0.0.1:8080", false, true
		}, append(who, "1", "enter"), "set_listen 0.0.0.0:8080", false, false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			b := fakebackend.New()
			if tt.before != nil {
				b.Update(tt.before)
			}
			if tt.waits {
				waitsAfter(b, "set_listen")
			} else {
				b.During = func(string) { b.Update(func(s *dashboard.Snapshot) { s.Service.Pending = system.Pending{} }) }
			}
			d := start(t, b)
			d.Press(tt.keys...)
			requireCalls(t, b, tt.call)
			if !tt.asks {
				d.RequireAbsent("Restart Now?")
				return
			}
			d.RequireContains("Restart Now?", "Saved. The service must restart")
			d.Press("enter")
			requireCalls(t, b, tt.call, "restart")
		})
	}

	b := fakebackend.New()
	waitsAfter(b, "set_storage_folder")
	d, old := chooseFolder(t, b)
	d.Press("enter")
	d.RequireContains("Restart Now?")
	d.Press("esc")
	requireCalls(t, b, "set_storage_folder "+filepath.Join(old, "uploads"))

	b = fakebackend.New()
	b.Fail["set_storage_folder"] = errors.New("it cannot be used")
	b.Update(func(s *dashboard.Snapshot) { s.Service.Pending.Listen = true }) // this one does wait
	d, _ = chooseFolder(t, b)
	d.Press("enter")
	d.RequireContains("it cannot be used")
	d.RequireAbsent("Restart Now?")
}

// The rows know two limits that they cannot ask for.
func TestLimitsOfTheRowsAreThoseOfTheSettings(t *testing.T) {
	for n := range 20 {
		password := strings.Repeat("ä", n)
		if row, saved := passwordOpt.Validate(password), config.CheckNewPassword(password); (row == nil) != (saved == nil) {
			t.Errorf("a password of %d characters: the row says %v, saving it %v", n, row, saved)
		}
	}
	if trashdaysOpt.Max != config.MaxTrashDays {
		t.Errorf("up to %d days, and %d can be saved", trashdaysOpt.Max, config.MaxTrashDays)
	}
}

func TestVideoTranscodingIsOneList(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) {
		s.Settings.TranscodeAuto, s.Settings.TranscodeID, s.Settings.TranscodeName = false, "amd-igpu", "AMD iGPU"
	})
	d := start(t, b)
	d.Press("1", "3", "enter")
	d.RequireContains("Automatic (recommended)", "AMD iGPU [current]", "CPU", "libx264")
	d.Press("down", "enter")
	requireCalls(t, b, "set_transcode cpu")
}

func TestUploadWorkersIsOneList(t *testing.T) {
	for name, tt := range map[string]struct {
		keys []string
		call string
	}{
		"the optimum": {[]string{"2", "enter"}, "set_workers 4"},
		"automatic":   {[]string{"1", "enter"}, "set_workers auto"},
		"one's own":   {[]string{"3", "enter", "ctrl+u", "7", "enter"}, "set_workers 7"},
	} {
		t.Run(name, func(t *testing.T) {
			b := fakebackend.New()
			d := start(t, b)
			d.Press("1", "8", "enter")
			d.RequireContains("Automatic (recommended) [current]", "Recommended for this host: 4 (maximum 16)", "NVMe SSD, Gigabit Ethernet, 8 threads", "Custom number...")
			d.Press(tt.keys...)
			requireCalls(t, b, tt.call)
		})
	}
}

// Automatic is the number that fits this computer, whatever was saved some time.
func TestUploadWorkersSaysWhatIsInUse(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Settings.Machine.OptimalWorkers = 2 })
	d := start(t, b)
	d.Press("tab")
	requireSaid(t, d, "[18] Upload Workers [Auto, 2]")
	b.Update(func(s *dashboard.Snapshot) { s.Settings.WorkersAuto = false })
	d.Tick()
	requireSaid(t, d, "[18] Upload Workers [4]")
}

// A number that this machine cannot take is refused where it was typed.
func TestUploadWorkersRefused(t *testing.T) {
	b := fakebackend.New()
	b.Fail["set_workers"] = errors.New("more than this machine can take")
	d := start(t, b)
	d.Press("1", "8", "enter", "3", "enter", "ctrl+u", "9", "9", "enter")
	d.RequireContains("more than this machine can take", "99")
}

// A part of the address can be changed, and nothing typed is nothing changed.
func TestListenAddressIsThereToChange(t *testing.T) {
	b := fakebackend.New()
	d := start(t, b)
	d.Press("5", "enter", "1", "enter", "3", "enter", "ctrl+u")
	d.Type("0.0.0.0:8081")
	d.Press("enter")
	requireCalls(t, b, "set_listen 0.0.0.0:8081")
}

// An address that cannot be read has no port, and the two choices lead out of it.
func TestListenAddressWithoutAPort(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Service.Listen, s.Service.Port = "8080", "" })
	d := start(t, b)
	d.Press("5", "enter", "1", "enter", "1", "enter")
	requireCalls(t, b, "set_listen 0.0.0.0:8080")
}

func TestAuthKey(t *testing.T) {
	for name, tt := range map[string]struct {
		loggedIn bool
		typed    string
		word     bool // "yes" is asked for first
		call     string
	}{
		"first login":           {false, "tskey-auth-example", false, "ts_key tskey-auth-example"},
		"replaces a login":      {true, "tskey-auth-example", true, "ts_key_replace tskey-auth-example"},
		"clear replaces nobody": {true, "clear", false, "ts_key clear"},
	} {
		t.Run(name, func(t *testing.T) {
			b := fakebackend.New()
			if tt.loggedIn {
				b.Update(loggedIn)
			}
			d := start(t, b)
			d.Press("t", "3", "enter")
			d.Type(tt.typed)
			d.RequireAbsent("tskey-auth-example")
			d.Press("enter")
			if tt.word {
				requireCalls(t, b)
				d.RequireContains("Already Logged In", "Remote access is", "down until the new login is done")
				d.Type("yes")
				d.Press("enter")
			}
			requireCalls(t, b, tt.call)
		})
	}
}

// At 80 columns a row has room for a few letters: the word that counts comes first.
func TestEverySettingThatWaitsSaysSoAt80Columns(t *testing.T) {
	waits := system.Pending{Junk: true, Webapp: true, Transcode: true, Workers: true, TrashDays: true}
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Service.Pending = waits })
	d := start(t, b)
	d.Resize(80, 40)
	d.Press("tab")
	screen := d.Screen()
	for _, n := range []int{11, 13, 14, 15, 18} {
		_, line, _ := strings.Cut(screen, "["+strconv.Itoa(n)+"] ")
		line, _, _ = strings.Cut(line, "│")
		if !strings.Contains(line, "[! Restart") {
			t.Errorf("row %d says %q", n, line)
		}
	}
	d.Press("shift+tab")
	d.RequireContains("[! Pending changes]")
}
