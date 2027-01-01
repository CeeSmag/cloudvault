package system

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"cloudvault/internal/config"
)

// What is mounted, and the room there is (variables so that tests have disks).
var (
	mountsPath = "/proc/self/mounts"
	freeBytes  = func(dir string) int64 { return ReadDisk(dir).FreeBytes }
)

// Place is a folder that the files could be kept in.
type Place struct {
	Name      string // "Disk photos" or "Home directory"
	Path      string // the folder CloudVault would use there
	FreeBytes int64
	AsksRoot  bool // the disk is root's: see MakeStorageFolder
}

var (
	// diskTypes are the file systems worth offering: FAT holds no file of more than 4 GB.
	diskTypes = []string{"ext2", "ext3", "ext4", "btrfs", "xfs", "f2fs", "bcachefs", "jfs", "ntfs3", "fuseblk", "exfat"}
	// systemPoint is where the system is, or a disk that the desktop has mounted: that one is
	// not there when nobody is logged in.
	systemPoint = regexp.MustCompile(`^/$|^/(boot|efi|usr|var|opt|nix|root|run)(/|$)|^/media/[^/]+/`)
	mountNames  = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
)

// StoragePlaces are the places to choose from: mounted disks with room, the one with the
// most first, and the home folder as the last. CloudVault mounts and formats nothing.
func StoragePlaces() (places []Place) {
	home := config.GetUserHome()
	data, _ := os.ReadFile(mountsPath) // without it only the home folder is offered
	var disks [][]string               // device, mount point, kind, options: see fstab(5)
	system := map[string]bool{}
	for line := range strings.Lines(string(data)) {
		if m := strings.Fields(line); len(m) >= 4 {
			m[1] = mountNames.Replace(m[1])
			disks = append(disks, m)
			system[m[0]] = system[m[0]] || systemPoint.MatchString(m[1]) || strings.HasPrefix(home+"/", m[1]+"/")
		}
	}
	for _, m := range disks {
		if system[m[0]] || !slices.Contains(diskTypes, m[2]) || slices.Contains(strings.Split(m[3], ","), "ro") {
			continue // and not looked at: a folder of the network may not answer
		}
		if fi, err := os.Stat(m[1]); err != nil || !fi.IsDir() {
			continue // a container has single files there
		}
		path, free := filepath.Join(m[1], "CloudVault"), freeBytes(m[1])
		there := fileExists(path)
		if there && !mayWrite(path) || free < (config.MinStorageMB+config.DefaultDiskReserveMB)<<20 {
			continue
		}
		system[m[0]] = true // once is enough, wherever else it is mounted
		places = append(places, Place{Name: "Disk " + filepath.Base(m[1]), Path: path, FreeBytes: free, AsksRoot: !there && !mayWrite(m[1])})
	}
	slices.SortStableFunc(places, func(a, b Place) int { return cmp.Compare(b.FreeBytes, a.FreeBytes) })
	return append(places, Place{Name: "Home directory", Path: config.DefaultStorageDir(home), FreeBytes: freeBytes(home)})
}

func mayWrite(path string) bool { return syscall.Access(path, 2) == nil } // W_OK

// StoragePlaces are the places to choose from.
func (Settings) StoragePlaces() []Place { return StoragePlaces() }

// MakeStorageFolder is SetStorageFolder for a place that AsksRoot: root makes the folder,
// for this user.
func (s Settings) MakeStorageFolder(ctx context.Context, path string) (string, error) {
	me, err := resolveTargetUser()
	if err != nil {
		return "", err
	}
	if err := runPrivilegedQuiet("install", "-d", "-m", "0755", "-o", me.Uid, "-g", me.Gid, path); err != nil {
		return "", fmt.Errorf("could not create %s; check that the disk is mounted with write permission for your user: %w", path, err)
	}
	return s.SetStorageFolder(ctx, path)
}
