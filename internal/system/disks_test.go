package system

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cloudvault/internal/config"
)

func TestStoragePlaces(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	disks := t.TempDir()
	dir := func(name string, mode os.FileMode) string {
		path := filepath.Join(disks, name)
		if err := errors.Join(os.MkdirAll(path, 0o755), os.Chmod(path, mode)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o755) })
		return path
	}
	small, big, mine, theirs := dir("small", 0o755), dir("my photos", 0o755), dir("roots", 0o755), dir("theirs", 0o755)
	if err := errors.Join(os.Mkdir(filepath.Join(mine, "CloudVault"), 0o755), os.Chmod(mine, 0o555), // the disk is root's, this folder ours
		os.Mkdir(filepath.Join(theirs, "CloudVault"), 0o555), os.Chmod(theirs, 0o555)); err != nil { // the cloud of somebody else
		t.Fatal(err)
	}
	locked, full := dir("locked", 0o555), dir("full", 0o755)
	hosts := filepath.Join(disks, "hosts")
	if err := os.WriteFile(hosts, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	mounts := strings.Join([]string{
		"/dev/sda2 / btrfs rw,noatime,subvol=/@ 0 0",
		"/dev/sda3 " + filepath.Dir(home) + " ext4 rw 0 0",
		"/dev/sda2 " + dir("srv", 0o755) + " btrfs rw 0 0", // the system disk once more
		"/dev/sda3 " + dir("homes", 0o755) + " ext4 rw 0 0",
		"/dev/sdb1 " + small + " ext4 rw,relatime 0 0",
		"/dev/sdc1 " + strings.ReplaceAll(big, " ", `\040`) + " xfs rw 0 0",
		"/dev/sdc1 " + dir("twice", 0o755) + " xfs rw 0 0", // the same disk at a second place
		"/dev/sdd1 " + mine + " ext4 rw 0 0",
		"/dev/sde1 " + locked + " ext4 rw 0 0",
		"/dev/sdf1 " + full + " ext4 rw 0 0",
		"/dev/sdg1 " + dir("ro", 0o755) + " ext4 ro,relatime 0 0",
		"nas:/x " + dir("net", 0o755) + " nfs4 rw 0 0",
		"/dev/sdi1 " + dir("fat", 0o755) + " vfat rw 0 0",
		"/dev/sdl1 " + theirs + " ext4 rw 0 0",
		"/dev/sdm1 " + hosts + " ext4 rw 0 0", // a container has single files among its mounts
		"a line nobody understands",
	}, "\n") + "\n"
	prev, prevFree := mountsPath, freeBytes
	t.Cleanup(func() { mountsPath, freeBytes = prev, prevFree })
	mountsPath = filepath.Join(home, "mounts")
	if err := os.WriteFile(mountsPath, []byte(mounts), 0o600); err != nil {
		t.Fatal(err)
	}
	freeBytes = func(dir string) int64 {
		if room, known := map[string]int64{small: 100 << 30, big: 900 << 30, mine: 200 << 30, full: 1 << 30, home: 950 << 30}[dir]; known {
			return room
		}
		return 500 << 30 // so that what is not offered is not for want of room
	}
	want := []Place{
		{Name: "Disk my photos", Path: filepath.Join(big, "CloudVault"), FreeBytes: 900 << 30},
		{Name: "Disk locked", Path: filepath.Join(locked, "CloudVault"), FreeBytes: 500 << 30, AsksRoot: true},
		{Name: "Disk roots", Path: filepath.Join(mine, "CloudVault"), FreeBytes: 200 << 30},
		{Name: "Disk small", Path: filepath.Join(small, "CloudVault"), FreeBytes: 100 << 30},
		{Name: "Home directory", Path: filepath.Join(home, "VaultStorage"), FreeBytes: 950 << 30},
	}
	if got := (Settings{}).StoragePlaces(); !slices.Equal(got, want) {
		t.Fatalf("got\n%v\nwant\n%v", got, want)
	}
	for _, disk := range []string{big, locked} {
		if entries, err := os.ReadDir(disk); err != nil || len(entries) > 0 {
			t.Fatalf("looking made something: %v %v", entries, err)
		}
	}
	mountsPath = filepath.Join(home, "missing")
	if got := StoragePlaces(); len(got) != 1 || got[0].Name != "Home directory" {
		t.Fatalf("without a list of mounts: %v", got)
	}
}

// A disk is offered when it is there also while nobody is logged in.
func TestOnlyLastingDisksAreOffered(t *testing.T) {
	for point, system := range map[string]bool{"/mnt/photos": false, "/media/photos": false, "/srv": false, "/photos": false,
		"/": true, "/boot/efi": true, "/var/lib/docker": true, "/media/user/stick": true, "/run/media/user/stick": true} {
		if got := systemPoint.MatchString(point); got != system {
			t.Errorf("%s: %v", point, got)
		}
	}
}

func TestMakeStorageFolderOnADiskOfRoot(t *testing.T) {
	savedConfig(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir()) // the note of the chosen folders
	me, err := resolveTargetUser()
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(t.TempDir(), "CloudVault")
	var ran []string
	prev := runPrivilegedQuiet
	t.Cleanup(func() { runPrivilegedQuiet = prev })
	runPrivilegedQuiet = func(args ...string) error {
		ran = append(ran, strings.Join(args, " "))
		return os.Mkdir(args[len(args)-1], 0o755)
	}
	if msg, err := (Settings{}).MakeStorageFolder(t.Context(), folder); err != nil || !strings.Contains(msg, folder) || config.LoadConfig().StorageDir != folder {
		t.Fatalf("%q %v, saved %s", msg, err, config.LoadConfig().StorageDir)
	}
	if want := []string{"install -d -m 0755 -o " + me.Uid + " -g " + me.Gid + " " + folder}; !slices.Equal(ran, want) {
		t.Fatalf("as root %v, want %v", ran, want)
	}
	// A disk that keeps no owners: nothing is saved.
	if _, err := (Settings{}).MakeStorageFolder(t.Context(), folder); err == nil || !strings.Contains(err.Error(), "mounted with write permission for your user") {
		t.Fatalf("root could not make it: %v", err)
	}
}

func TestKeepAwake(t *testing.T) {
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(awakePath)) })
	prev := runPrivilegedQuiet
	t.Cleanup(func() { runPrivilegedQuiet = prev })
	var ran []string
	runPrivilegedQuiet = func(args ...string) error {
		ran = append(ran, args[0])
		if args[0] == "rm" {
			return os.Remove(args[2])
		}
		data, err := os.ReadFile(args[4])
		return errors.Join(err, os.MkdirAll(filepath.Dir(args[5]), 0o755), os.WriteFile(args[5], data, 0o600))
	}
	for range 2 { // on again is on, and not off
		if msg, err := (Service{}).KeepAwake(t.Context(), true); err != nil || !strings.Contains(msg, "System sleep disabled") {
			t.Fatalf("on: %q %v", msg, err)
		}
	}
	if data, err := os.ReadFile(awakePath); err != nil || !strings.Contains(string(data), "[Sleep]\nAllowSuspend=no\n") {
		t.Fatalf("the setting: %s %v", data, err)
	}
	if st := ReadServiceState(t.Context(), savedConfig(t)); !st.Awake {
		t.Error("nobody sees that it is on")
	}
	if msg, err := (Service{}).KeepAwake(t.Context(), false); err != nil || !strings.Contains(msg, "System sleep enabled") || fileExists(awakePath) {
		t.Fatalf("off: %q %v", msg, err)
	}
	if !slices.Equal(ran, []string{"install", "install", "rm"}) {
		t.Fatalf("commands %v", ran)
	}
	runPrivilegedQuiet = func(...string) error { return errors.New("not allowed") }
	if msg, err := (Service{}).KeepAwake(t.Context(), true); err == nil {
		t.Fatalf("refused, and it says %q", msg)
	}
}
