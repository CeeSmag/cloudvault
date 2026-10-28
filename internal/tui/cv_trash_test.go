package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// btWithVault gives the fake backend sizes to show: 442.7 GB used and
// 557.4 GB free on the disk, 41 GB of files and 14 items in the trash.
func btWithVault(f *btFake) {
	f.snap.Storage.UsedBytes, f.snap.Storage.FreeBytes = 442_700_000_000, 557_400_000_000
	f.snap.Vault = vaultUsage{Ready: true, VaultBytes: 41_000_000_000, TrashBytes: 1_300_000_000, TrashCount: 14}
}

func TestBTStorageRowsShowSystemVaultAndTrash(t *testing.T) {
	m, f := newBTTest(t, true)
	btWithVault(f)
	m.sync()
	btSize(t, m, 120, 44)
	plain := btPlain(t, m, 120, 44)
	for _, want := range []string{
		"Storage", "System", "412.3 GB used", "519.1 GB free", // the whole disk
		"Vault", "38.2 GB used", // CloudVault's files
		"509.1 GB free", // free space minus the 10 GB reserve uploads keep
		"Trash", "1.2 GB · 14 items",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("the System panel does not show %q", want)
		}
	}
}

func TestBTStorageRowsBeforeTheFirstMeasurement(t *testing.T) {
	m, _ := newBTTest(t, true) // the fake starts with no vault measurement
	btSize(t, m, 120, 44)
	plain := btPlain(t, m, 120, 44)
	if strings.Count(plain, "measuring…") < 2 { // vault and trash rows on Monitor page
		t.Errorf("an unmeasured vault is not shown as measuring…")
	}
	m.dashPage = btDashActions
	plainActions := btPlain(t, m, 120, 44)
	if !strings.Contains(plainActions, "[12]") || !strings.Contains(plainActions, "[measuring…]") {
		t.Errorf("the Trash menu item does not wait for the measurement")
	}
}

func TestBTTrashIsInTheMenuWithItsSize(t *testing.T) {
	m, f := newBTTest(t, true)
	btWithVault(f)
	m.sync()
	m.dashPage = btDashActions
	btSize(t, m, 120, 44)
	plain := btPlain(t, m, 120, 44)
	for _, want := range []string{"[12] Trash", "[1.2 GB]", "[5 tools]"} {
		if !strings.Contains(plain, want) {
			t.Errorf("the dashboard does not show %q", want)
		}
	}
	f.snap.Vault = vaultUsage{Ready: true}
	m.sync()
	if plain := btPlain(t, m, 120, 44); !strings.Contains(plain, "[empty]") {
		t.Error("an empty trash is not shown as [empty]")
	}
}

func TestBTTrashPopupExplainsAndOffersTwoChoices(t *testing.T) {
	m, f := newBTTest(t, true)
	btWithVault(f)
	m.sync()
	btSize(t, m, 120, 44)
	btGoto(t, m, "12")
	btPress(t, m, "enter")
	if m.modal != btModalTrash || m.activeModal == nil {
		t.Fatalf("[12] did not open the Trash pop-up on its first choice (modal %d)", m.modal)
	}
	text := btModalText(m, 120, 44)
	for _, want := range []string{
		"Trash", "1.2 GB · 14 items", "moves to the trash and waits there", "After 30 days",
		"[1] Delete Trash", "[2] Restore Trash", "not available yet", "Esc",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the pop-up does not say %q: %q", want, text)
		}
	}
}

func TestBTTrashRestoreDoesNothing(t *testing.T) {
	m, f := newBTTest(t, true)
	btWithVault(f)
	m.sync()
	btSize(t, m, 120, 44)
	btGoto(t, m, "12")
	btPress(t, m, "enter", "2", "enter")
	if m.modal != btModalTrash {
		t.Errorf("choosing Restore closed or replaced the pop-up (modal %d)", m.modal)
	}
	if got := f.mutating(); len(got) != 0 {
		t.Errorf("choosing Restore changed something: %v", got)
	}
	btPress(t, m, "esc")
	if m.modal != btModalNone {
		t.Error("Esc did not close the pop-up")
	}
}

func TestBTTrashDeleteAsksForTheWordFirst(t *testing.T) {
	m, f := newBTTest(t, true)
	btWithVault(f)
	m.sync()
	btSize(t, m, 120, 44)
	btGoto(t, m, "12")
	btPress(t, m, "enter", "enter")
	if m.modal != btModalTyped || m.activeModal == nil {
		t.Fatalf("Delete Trash did not ask for the word (modal %d)", m.modal)
	}
	if text := btModalText(m, 120, 44); !strings.Contains(text, "14 items (1.2 GB)") {
		t.Errorf("the question does not say what goes: %q", text)
	}
	if len(f.mutating()) != 0 {
		t.Fatalf("the trash was touched before the word was typed: %v", f.mutating())
	}

	btType(t, m, "nope")
	btPress(t, m, "enter")
	if f.has("do:trash_empty") {
		t.Fatal("a wrong word emptied the trash")
	}
	btPress(t, m, "esc")
	if len(f.mutating()) != 0 || m.modal != btModalNone {
		t.Fatalf("cancelling changed something: %v (modal %d)", f.mutating(), m.modal)
	}

	btGoto(t, m, "12")
	btPress(t, m, "enter", "1", "enter")
	btType(t, m, "delete")
	btPress(t, m, "enter")
	if !f.has("do:trash_empty") {
		t.Fatalf("typing the word did not empty the trash: %v", f.calls)
	}
}

func TestBTTrashDeleteOnAnEmptyTrashAsksNothing(t *testing.T) {
	m, f := newBTTest(t, true)
	f.snap.Vault = vaultUsage{Ready: true, VaultBytes: 1}
	m.sync()
	btSize(t, m, 120, 44)
	btGoto(t, m, "12")
	btPress(t, m, "enter", "enter")
	if m.modal != btModalNone || !strings.Contains(m.flash, "already empty") {
		t.Errorf("an empty trash still asked something (modal %d, flash %q)", m.modal, m.flash)
	}
	if len(f.mutating()) != 0 {
		t.Errorf("an empty trash was 'emptied': %v", f.mutating())
	}
}

func TestMeasureVaultCountsFilesAndTrashSeparately(t *testing.T) {
	root := t.TempDir()
	cfg := defaultConfig()
	cfg.StorageDir, cfg.TrashDir = root, filepath.Join(root, ".trash")
	st, err := storageFor(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for name, size := range map[string]int{"keep.bin": 1000, "gone.bin": 300, "also.bin": 200} {
		if err := os.WriteFile(filepath.Join(root, name), make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"gone.bin", "also.bin"} {
		if _, err := st.MoveToTrash(context.Background(), name, ""); err != nil {
			t.Fatal(err)
		}
	}

	u, err := measureVault(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !u.Ready || u.VaultBytes != 1000 || u.TrashBytes != 500 || u.TrashCount != 2 {
		t.Fatalf("measured %+v, want 1000 B of files and 2 items (500 B) in the trash", u)
	}
}

func TestEmptyTrashWithoutAServiceDeletesOnlyTheTrash(t *testing.T) {
	root := t.TempDir()
	cfg := defaultConfig()
	cfg.StorageDir, cfg.TrashDir = root, filepath.Join(root, ".trash")
	cfg.ListenAddr = "127.0.0.1:1" // nothing listens here, so the files are removed directly
	st, err := storageFor(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"keep.bin", "gone.bin"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.MoveToTrash(context.Background(), "gone.bin", ""); err != nil {
		t.Fatal(err)
	}

	msg, err := emptyTrash(cfg)
	if err != nil || !strings.Contains(msg, "1 items") {
		t.Fatalf("emptyTrash: %q %v", msg, err)
	}
	if items, _ := st.ListTrash(); len(items) != 0 {
		t.Errorf("%d items are still in the trash", len(items))
	}
	if _, err := os.Stat(filepath.Join(root, "keep.bin")); err != nil {
		t.Errorf("a file outside the trash was removed: %v", err)
	}
	if msg, err := emptyTrash(cfg); err != nil || !strings.Contains(msg, "already empty") {
		t.Errorf("a second run: %q %v", msg, err)
	}
}

func TestBTBytes(t *testing.T) {
	for n, want := range map[int64]string{
		-5: "0 B", 0: "0 B", 999: "999 B", 1024: "1.0 KB", 1_300_000_000: "1.2 GB",
		1 << 40: "1.0 TB",
	} {
		if got := btBytes(n); got != want {
			t.Errorf("btBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestStorageForDefaultTrash(t *testing.T) {
	root := t.TempDir()
	cfg := defaultConfig()
	cfg.StorageDir = root
	cfg.TrashDir = "" // Empty should default cleanly without path resolving bugs
	st, err := storageFor(cfg)
	if err != nil {
		t.Fatalf("storageFor failed with empty TrashDir: %v", err)
	}
	expectedTrash := filepath.Join(root, ".trash")
	if st.TrashDir() != expectedTrash {
		t.Errorf("got trash dir %q, want %q", st.TrashDir(), expectedTrash)
	}
}

func TestStorageForCustomTrash(t *testing.T) {
	root := t.TempDir()
	customTrash := filepath.Join(root, "my-custom-trash")
	cfg := defaultConfig()
	cfg.StorageDir = root
	cfg.TrashDir = customTrash
	st, err := storageFor(cfg)
	if err != nil {
		t.Fatalf("storageFor failed with custom TrashDir: %v", err)
	}
	if st.TrashDir() != customTrash {
		t.Errorf("got trash dir %q, want %q", st.TrashDir(), customTrash)
	}
}
