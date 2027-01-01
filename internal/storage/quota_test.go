package storage_test

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"cloudvault/internal/storage"
)

const kib = 1024
const mib = 1024 * 1024

// fakeDisk replaces the free-space reading for one test.
func fakeDisk(t *testing.T, free uint64, err error) {
	t.Helper()
	orig := storage.DiskUsage
	storage.DiskUsage = func(string) (uint64, uint64, error) { return 1 << 40, free, err }
	t.Cleanup(func() { storage.DiskUsage = orig })
}

// quotaStorage is a storage folder with a storage limit of limitMB and a
// reserve of reserveMB, on a disk with plenty of room unless a test says
// otherwise.
func quotaStorage(t *testing.T, limitMB, reserveMB int64) (*storage.Storage, string) {
	t.Helper()
	fakeDisk(t, 1<<40, nil)
	root := t.TempDir()
	st, err := storage.New(storage.Options{
		RootDir:        root,
		TrashDir:       filepath.Join(root, ".trash"),
		StorageLimitMB: limitMB,
		DiskReserveMB:  reserveMB,
	})
	if err != nil {
		t.Fatal(err)
	}
	return st, root
}

func writeBytes(t *testing.T, path string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, n), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestRoomIsTheSmallerBound(t *testing.T) {
	st, root := quotaStorage(t, 1, 500)
	writeBytes(t, filepath.Join(root, "a.bin"), 300*kib)
	st.RefreshUsage()

	left, why := st.Room()
	if left != mib-300*kib || !errors.Is(why, storage.ErrStorageFull) {
		t.Fatalf("Room = %d, %v; want the limit minus what is stored", left, why)
	}

	// No limit: only the disk counts.
	fakeDisk(t, 2000*mib, nil)
	st2, _ := quotaStorage(t, 0, 500)
	fakeDisk(t, 2000*mib, nil)
	st2.RefreshUsage()
	left, why = st2.Room()
	if left != 1500*mib || !errors.Is(why, storage.ErrReserveExhausted) {
		t.Fatalf("Room without a limit = %d, %v; want free minus reserve", left, why)
	}

	// A disk with less room than the limit binds instead.
	fakeDisk(t, 500*mib+100*kib, nil)
	left, why = st.Room()
	if left != 100*kib || !errors.Is(why, storage.ErrReserveExhausted) {
		t.Fatalf("Room on a nearly full disk = %d, %v", left, why)
	}
}

func TestReserveNeverPromisesTheSameRoomTwice(t *testing.T) {
	st, _ := quotaStorage(t, 1, 0)
	st.RefreshUsage()

	if _, err := st.Reserve(2 * mib); !errors.Is(err, storage.ErrStorageFull) {
		t.Fatalf("2 MiB under a 1 MiB limit: %v", err)
	}
	first, err := st.Reserve(600 * kib)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Reserve(600 * kib); !errors.Is(err, storage.ErrStorageFull) {
		t.Fatalf("a second 600 KiB fit next to the first: %v", err)
	}
	first.Release()
	first.Release() // twice is harmless
	again, err := st.Reserve(600 * kib)
	if err != nil {
		t.Fatalf("released room was not given back: %v", err)
	}
	again.Release()
}

func TestConcurrentReservationsNeverOverbook(t *testing.T) {
	st, _ := quotaStorage(t, 1, 0)
	st.RefreshUsage()
	var granted atomic.Int64
	var wg sync.WaitGroup
	for range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r, err := st.Reserve(100 * kib); err == nil {
				granted.Add(1)
				_ = r // held until the end, like a running upload
			}
		}()
	}
	wg.Wait()
	if g := granted.Load(); g != 10 {
		t.Fatalf("%d reservations of 100 KiB under 1 MiB, want 10", g)
	}
}

func TestTrackStopsAWriteAtTheLimit(t *testing.T) {
	st, _ := quotaStorage(t, 1, 0)
	st.RefreshUsage()
	r, err := st.Reserve(0) // size not declared
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	if err := r.Track(512 * kib); err != nil {
		t.Fatalf("512 KiB of 1 MiB: %v", err)
	}
	if err := r.Track(600 * kib); !errors.Is(err, storage.ErrStorageFull) {
		t.Fatalf("past the limit: %v", err)
	}
	// A storage that is full refuses even a write of unknown size up front.
	if _, err := st.Reserve(0); !errors.Is(err, storage.ErrStorageFull) {
		t.Fatalf("Reserve(0) on a full storage: %v", err)
	}
}

func TestTrackWithinTheReservationIsFree(t *testing.T) {
	st, _ := quotaStorage(t, 1, 0)
	st.RefreshUsage()
	r, err := st.Reserve(mib)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	for range 4 {
		if err := r.Track(256 * kib); err != nil {
			t.Fatalf("writing what was reserved: %v", err)
		}
	}
	if used, _ := st.UsedBytes(); used != mib {
		t.Fatalf("used = %d after writing 1 MiB", used)
	}
}

func TestUnreadableDiskRefusesWrites(t *testing.T) {
	st, _ := quotaStorage(t, 0, 500)
	fakeDisk(t, 0, errors.New("statfs: no such device"))
	_, err := st.Reserve(1)
	if !errors.Is(err, storage.ErrDiskUnreadable) || !errors.Is(err, storage.ErrReserveExhausted) {
		t.Fatalf("unreadable disk: %v", err)
	}
	if left, _ := st.Room(); left != 0 {
		t.Fatalf("Room on an unreadable disk = %d, want 0", left)
	}
}

func TestReserveProtectsTheDisk(t *testing.T) {
	st, _ := quotaStorage(t, 0, 10)
	fakeDisk(t, 10*mib, nil)
	if _, err := st.Reserve(1); !errors.Is(err, storage.ErrReserveExhausted) {
		t.Fatalf("free space equal to the reserve: %v", err)
	}
}

// Until the folder has been measured only the disk is enforced.
func TestLimitWaitsForTheFirstMeasurement(t *testing.T) {
	st, _ := quotaStorage(t, 1, 0)
	r, err := st.Reserve(2 * mib)
	if err != nil {
		t.Fatalf("before the first walk: %v", err)
	}
	r.Release()
	st.RefreshUsage()
	if _, err := st.Reserve(2 * mib); !errors.Is(err, storage.ErrStorageFull) {
		t.Fatalf("after the first walk: %v", err)
	}
}

func TestWritesRespectTheLimit(t *testing.T) {
	st, root := quotaStorage(t, 1, 0)
	writeBytes(t, filepath.Join(root, "a.bin"), 600*kib)
	st.RefreshUsage()

	if _, _, err := st.Copy(bg, "/a.bin", "/b.bin", ""); !errors.Is(err, storage.ErrStorageFull) {
		t.Fatalf("copying 600 KiB with 424 KiB left: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "b.bin")); !os.IsNotExist(err) {
		t.Fatal("a refused copy left a file behind")
	}
	if _, _, err := st.CopyMultiple(bg, []string{"/a.bin"}, "/sub"); !errors.Is(err, storage.ErrStorageFull) {
		t.Fatalf("CopyMultiple: %v", err)
	}
	if err := st.CreateFile(bg, "/c.txt", make([]byte, 500*kib)); !errors.Is(err, storage.ErrStorageFull) {
		t.Fatalf("CreateFile: %v", err)
	}
	if _, err := st.WriteFile("/a.bin", make([]byte, 1100*kib), ""); !errors.Is(err, storage.ErrStorageFull) {
		t.Fatalf("growing a file past the limit: %v", err)
	}

	// Shrinking works, also when full, and frees room at once.
	if _, err := st.WriteFile("/a.bin", make([]byte, 100*kib), ""); err != nil {
		t.Fatalf("shrinking a file: %v", err)
	}
	if used, _ := st.UsedBytes(); used != 100*kib {
		t.Fatalf("used = %d after shrinking to 100 KiB", used)
	}
	if _, _, err := st.Copy(bg, "/a.bin", "/b.bin", ""); err != nil {
		t.Fatalf("a copy that fits: %v", err)
	}
	if used, _ := st.UsedBytes(); used != 200*kib {
		t.Fatalf("used = %d after the copy", used)
	}
	if err := st.CreateFile(bg, "/empty.txt", nil); err != nil {
		t.Fatalf("an empty file: %v", err)
	}
}

func TestPublishingAnUploadCreditsTheReplacedFile(t *testing.T) {
	st, root := quotaStorage(t, 1, 0)
	dest := filepath.Join(root, "doc.bin")
	writeBytes(t, dest, 300*kib)
	spoolDir, err := st.UploadSpoolDir()
	if err != nil {
		t.Fatal(err)
	}
	spool := filepath.Join(spoolDir, storage.UploadTempPrefix+"x")
	writeBytes(t, spool, 300*kib)
	st.RefreshUsage()
	if used, _ := st.UsedBytes(); used != 600*kib {
		t.Fatalf("used = %d, want the file and the spool", used)
	}
	if err := st.MoveUploadIntoPlace(spool, dest); err != nil {
		t.Fatal(err)
	}
	if used, _ := st.UsedBytes(); used != 300*kib {
		t.Fatalf("used = %d after replacing the file, want 300 KiB", used)
	}

	other := filepath.Join(spoolDir, storage.UploadTempPrefix+"y")
	writeBytes(t, other, 200*kib)
	st.RefreshUsage()
	st.RemoveSpool(other)
	if used, _ := st.UsedBytes(); used != 300*kib {
		t.Fatalf("used = %d after removing a spool", used)
	}
}

func TestMeasureCountsTrashAndSpoolsButNotTheCache(t *testing.T) {
	st, root := quotaStorage(t, 0, 0)
	writeBytes(t, filepath.Join(root, "dir", "a.bin"), 10*kib)
	writeBytes(t, filepath.Join(root, ".trash", "x", "b.bin"), 20*kib)
	writeBytes(t, filepath.Join(root, ".cache", "uploads", "spool"), 30*kib)
	writeBytes(t, filepath.Join(root, ".cache", "thumbs", "t.jpg"), 40*kib)
	if used := st.RefreshUsage(); used != 60*kib {
		t.Fatalf("measured %d, want files + trash + spools (60 KiB)", used)
	}
}

func TestStatsReportTheLimit(t *testing.T) {
	st, root := quotaStorage(t, 1, 0)
	writeBytes(t, filepath.Join(root, "a.bin"), 256*kib)

	// Not measured yet: the walk of Stats still keeps the room under the limit.
	stats, err := st.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if stats.StorageMode != "limit" || stats.StorageLimitBytes != mib || stats.UploadAvailableBytes != 768*kib || stats.StorageUsedBytes != 256*kib {
		t.Fatalf("stats before the first walk: %+v", stats)
	}
	st.RefreshUsage()
	if stats, _ = st.Stats(); stats.UploadAvailableBytes != 768*kib {
		t.Fatalf("room after the walk = %d", stats.UploadAvailableBytes)
	}

	st2, _ := quotaStorage(t, 0, 0)
	if stats, _ = st2.Stats(); stats.StorageMode != "max" || stats.StorageLimitBytes != 0 {
		t.Fatalf("stats without a limit: %+v", stats)
	}
}
