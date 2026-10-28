package tui

import (
	"strings"
	"testing"

	"cloudvault/internal/config"
)

// openStorageChoice opens [10] Storage Limits and picks choice n (1-3).
func openStorageChoice(t *testing.T, m *btModel, n string) {
	t.Helper()
	btGoto(t, m, "10")
	btPress(t, m, "enter")
	if m.modal != btModalStorage {
		t.Fatalf("[10] opened modal %d, want the Storage Limits pop-up", m.modal)
	}
	btPress(t, m, n)
	btPress(t, m, "enter")
}

func TestBTStoragePopupExplainsTheThreeChoices(t *testing.T) {
	m, _ := newBTTest(t, true)
	btSize(t, m, 120, 40)
	btGoto(t, m, "10")
	btPress(t, m, "enter")
	text := btModalText(m, 120, 40)
	for _, want := range []string{"Storage Limits", "how much of the disk", "never deleted", "Max Storage", "Storage Limit…", "Reserve Limit…", "at least 500 MB", "[10 GB]"} {
		if !strings.Contains(text, want) {
			t.Errorf("the pop-up does not say %q: %s", want, text)
		}
	}
	btPress(t, m, "esc")
	if m.modal != btModalNone {
		t.Fatal("Esc did not close the pop-up")
	}
}

func TestBTStorageLimitSavesAndRestarts(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 40)
	openStorageChoice(t, m, "2")
	if m.modal != btModalEdit || !strings.Contains(btModalText(m, 120, 40), "Storage Limit") {
		t.Fatalf("[2] did not open the limit editor (modal %d)", m.modal)
	}
	if text := btModalText(m, 120, 40); !strings.Contains(text, "Allowed now: 500 MB – 502 GB") {
		t.Errorf("the editor does not say the allowed range: %s", text)
	}
	btType(t, m, "20GB")
	btPress(t, m, "enter")
	if !f.has("set:storage_limit_mb=20480") {
		t.Fatalf("20GB was not saved as 20480 MB: %v", f.calls)
	}
	if !f.has("do:restart") {
		t.Fatalf("a new limit did not restart the running server: %v", f.calls)
	}
}

func TestBTStorageLimitBelowMinimumWarnsAndOffersTheMinimum(t *testing.T) {
	m, f := newBTTest(t, true)
	f.space.UsedBytes = 0 // else 500 MB is also below what is stored, a second warning
	btSize(t, m, 120, 40)
	openStorageChoice(t, m, "2")
	btType(t, m, "100MB")
	btPress(t, m, "enter")
	if m.modal != btModalConfirm {
		t.Fatalf("100 MB did not open the warning (modal %d)", m.modal)
	}
	text := btModalText(m, 120, 40)
	if !strings.Contains(text, "cannot be lower than 500 MB") || !strings.Contains(text, "Use 500 MB") {
		t.Errorf("warning: %s", text)
	}
	if len(f.mutating()) != 0 {
		t.Fatalf("an out-of-range value was saved: %v", f.mutating())
	}
	btPress(t, m, "enter")
	if !f.has("set:storage_limit_mb=500") {
		t.Fatalf("Enter did not save the minimum: %v", f.calls)
	}
}

func TestBTStorageLimitAboveTheDiskWarnsAndEscGoesBack(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 40)
	openStorageChoice(t, m, "2")
	btType(t, m, "2TB")
	btPress(t, m, "enter")
	text := btModalText(m, 120, 40)
	if m.modal != btModalConfirm || !strings.Contains(text, "cannot be more than 502 GB") || !strings.Contains(text, "Use 502 GB") {
		t.Fatalf("2 TB on a 500 GB disk: modal %d, %s", m.modal, text)
	}
	// Esc goes back to the editor with the typed value, to correct it.
	btPress(t, m, "esc")
	if m.modal != btModalEdit || !strings.Contains(btModalText(m, 120, 40), "2TB") {
		t.Fatalf("Esc did not go back to the editor with the value (modal %d)", m.modal)
	}
	if len(f.mutating()) != 0 {
		t.Fatalf("something was saved: %v", f.mutating())
	}
	btPress(t, m, "enter")
	btPress(t, m, "enter")
	if !f.has("set:storage_limit_mb=514048") {
		t.Fatalf("Enter did not save the largest allowed limit: %v", f.calls)
	}
}

func TestBTStorageLimitBelowWhatIsStoredAsksFirst(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 40)
	openStorageChoice(t, m, "2")
	btType(t, m, "1GB") // 12 GB are stored
	btPress(t, m, "enter")
	text := btModalText(m, 120, 40)
	if m.modal != btModalConfirm || !strings.Contains(text, "already holds 12.0 GB") || !strings.Contains(text, "Nothing is deleted") {
		t.Fatalf("modal %d: %s", m.modal, text)
	}
	btPress(t, m, "esc")
	if len(f.mutating()) != 0 || m.modal != btModalNone {
		t.Fatalf("Esc saved or kept a pop-up: %v modal %d", f.mutating(), m.modal)
	}
	openStorageChoice(t, m, "2")
	btType(t, m, "1GB")
	btPress(t, m, "enter")
	btPress(t, m, "enter")
	if !f.has("set:storage_limit_mb=1024") {
		t.Fatalf("the confirmed limit was not saved: %v", f.calls)
	}
}

func TestBTStorageLimitRefusesWhatItCannotRead(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 40)
	for _, bad := range []string{"lots", "-5GB", "20PB"} {
		btPress(t, m, "esc")
		openStorageChoice(t, m, "2")
		btType(t, m, bad)
		btPress(t, m, "enter")
		if m.modal != btModalEdit || !strings.Contains(btModalText(m, 120, 40), "✗ ") {
			t.Errorf("%q: modal %d, text %q", bad, m.modal, btModalText(m, 120, 40))
		}
	}
	if len(f.mutating()) != 0 {
		t.Fatalf("an unreadable value was saved: %v", f.mutating())
	}

	// Without the free disk space nothing can be checked, so nothing is saved.
	f.spaceErr = errBTTest
	btPress(t, m, "esc")
	openStorageChoice(t, m, "2")
	btType(t, m, "20GB")
	btPress(t, m, "enter")
	if !strings.Contains(btModalText(m, 120, 40), "cannot be read") || len(f.mutating()) != 0 {
		t.Fatalf("unreadable disk: text %q, calls %v", btModalText(m, 120, 40), f.mutating())
	}
}

func TestBTMaxStorage(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 40)
	openStorageChoice(t, m, "1")
	if len(f.mutating()) != 0 || !strings.Contains(m.flash, "already in use") {
		t.Fatalf("choosing Max Storage again: %v %q", f.mutating(), m.flash)
	}

	f.cfg.StorageLimitMB = 20480
	m.sync()
	openStorageChoice(t, m, "1")
	if !f.has("set:storage_limit_mb=0") || !f.has("do:restart") {
		t.Fatalf("Max Storage did not drop the limit and restart: %v", f.calls)
	}
}

func TestBTReserveLimit(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 40)
	openStorageChoice(t, m, "3")
	if m.modal != btModalEdit || !strings.Contains(btModalText(m, 120, 40), "Reserve Limit") {
		t.Fatalf("[3] did not open the reserve editor (modal %d)", m.modal)
	}
	btType(t, m, "600MB")
	btPress(t, m, "enter")
	if !f.has("set:disk_reserve_mb=600") || !f.has("do:restart") {
		t.Fatalf("600 MB was not saved and applied: %v", f.calls)
	}

	// Below the minimum: warned, then the minimum.
	m, f = newBTTest(t, true)
	btSize(t, m, 120, 40)
	openStorageChoice(t, m, "3")
	btType(t, m, "0")
	btPress(t, m, "enter")
	if text := btModalText(m, 120, 40); m.modal != btModalConfirm || !strings.Contains(text, "lower than 500 MB") {
		t.Fatalf("0: modal %d, %s", m.modal, text)
	}
	btPress(t, m, "enter")
	if !f.has("set:disk_reserve_mb=500") {
		t.Fatalf("the minimum was not saved: %v", f.calls)
	}

	// More than the free space: warned, then all of it.
	m, f = newBTTest(t, true)
	btSize(t, m, 120, 40)
	openStorageChoice(t, m, "3")
	btType(t, m, "600GB")
	btPress(t, m, "enter")
	if text := btModalText(m, 120, 40); m.modal != btModalConfirm || !strings.Contains(text, "more than 500 GB") {
		t.Fatalf("600 GB: modal %d, %s", m.modal, text)
	}
	btPress(t, m, "enter")
	if !f.has("set:disk_reserve_mb=512000") {
		t.Fatalf("the largest reserve was not saved: %v", f.calls)
	}
}

func TestBTReserveThatSqueezesTheLimitWarns(t *testing.T) {
	m, f := newBTTest(t, true)
	f.cfg.StorageLimitMB = 400 * 1024
	m.sync()
	btSize(t, m, 120, 40)
	openStorageChoice(t, m, "3")
	btType(t, m, "200GB") // 500 GB free + 12 GB stored − 200 GB < 400 GB
	btPress(t, m, "enter")
	text := btModalText(m, 120, 40)
	if m.modal != btModalConfirm || !strings.Contains(text, "No Longer Fits") || !strings.Contains(text, "at most 312 GB") {
		t.Fatalf("modal %d: %s", m.modal, text)
	}
	btPress(t, m, "enter")
	if !f.has("set:disk_reserve_mb=204800") {
		t.Fatalf("the confirmed reserve was not saved: %v", f.calls)
	}
}

func TestBTNothingFitsOnAFullDisk(t *testing.T) {
	m, f := newBTTest(t, true)
	f.space = config.SpaceFacts{FreeBytes: 300 << 20, UsedBytes: 0}
	btSize(t, m, 120, 40)
	openStorageChoice(t, m, "3")
	btType(t, m, "600MB")
	btPress(t, m, "enter")
	text := btModalText(m, 120, 40)
	if m.modal != btModalConfirm || !strings.Contains(text, "No reserve fits") || !strings.Contains(text, "unchanged") {
		t.Fatalf("modal %d: %s", m.modal, text)
	}
	btPress(t, m, "enter")
	if m.modal != btModalEdit || len(f.mutating()) != 0 {
		t.Fatalf("Back did not return to the editor unsaved: modal %d, %v", m.modal, f.mutating())
	}
}

func btItemBadge(m *btModel, num int) string {
	for _, sec := range m.dashSections() {
		for _, it := range sec.items {
			if it.num == num && it.badge != nil {
				return it.badge(m)
			}
		}
	}
	return ""
}

func TestBTStorageBadge(t *testing.T) {
	m, f := newBTTest(t, true)
	f.cfg.StorageLimitMB = 20 * 1024
	f.snap.Storage.FreeBytes = 500 << 30
	f.snap.Vault = vaultUsage{Ready: true, VaultBytes: 15 << 30, TrashBytes: 5 << 30}
	m.sync()
	if b := btItemBadge(m, 10); !strings.Contains(b, "20 GB limit · FULL") {
		t.Errorf("a full limit: %q", b)
	}
	f.snap.Vault = vaultUsage{Ready: true, VaultBytes: 19<<30 + 512<<20}
	m.sync()
	if b := btItemBadge(m, 10); !strings.Contains(b, "left") {
		t.Errorf("nearly full: %q", b)
	}
	f.cfg.StorageLimitMB = 0
	f.cfg.DiskReserveMB = 1024
	m.sync()
	if b := btItemBadge(m, 10); !strings.Contains(b, "Max · 1 GB reserve") || strings.Contains(b, "FULL") {
		t.Errorf("Max Storage: %q", b)
	}
	if room := m.storageRoom(); room != 499<<30 {
		t.Errorf("room = %d, want the free space minus the reserve", room)
	}
}

func TestStorageProblem(t *testing.T) {
	tmp := t.TempDir()
	if prob := storageProblem(""); prob != "not set" {
		t.Errorf("empty dir should be 'not set', got %q", prob)
	}
	if prob := storageProblem("   "); prob != "not set" {
		t.Errorf("whitespace dir should be 'not set', got %q", prob)
	}
	if prob := storageProblem(tmp); prob != "" {
		t.Errorf("valid temp dir should have no problem, got %q", prob)
	}
	if prob := storageProblem(tmp + "/nonexistent"); prob != "folder missing" {
		t.Errorf("missing dir should be 'folder missing', got %q", prob)
	}
}
