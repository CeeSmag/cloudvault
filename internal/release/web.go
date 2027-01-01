package release

import (
	"archive/zip"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/fsatomic"
	"cloudvault/internal/termstyle"
)

// Web is the web app that this CloudVault was tested with. It fetches this one and no other.
var Web = struct {
	Version string
	File
}{"1.0.0", File{ // the line that stands on the release page of cloudvault-web
	Name: "cloudvault-web.zip", Size: 3_117_149,
	SHA256: "b3ee4c26e9fdbd1c55ddbe706412ac703b9d46cb25ad98fa5f06a184c1691b5d",
}}

// WebSource says where the web app comes from, and how large it is.
func WebSource() string { return "github.com (" + megabytes(Web.Size) + ")" }

// WebDir is where the web app version is when it is installed, and for "" the folder of all of them.
func WebDir(version string) string { return filepath.Join(config.DataDir(), "web", version) }

// mark is an empty file in every folder that InstallWeb has made. Somebody may keep files of
// their own beside them, and what has no mark is neither given out nor moved nor deleted.
const mark = ".cloudvault"

var ownName = regexp.MustCompile(`^(\d+\.\d+\.\d+|\.new-\d+)$`) // a version, or what is being made or removed

func own(name string) bool {
	dir, err := os.Lstat(WebDir(name))
	_, unmarked := os.Lstat(filepath.Join(WebDir(name), mark))
	return ownName.MatchString(name) && err == nil && dir.IsDir() && unmarked == nil
}

// OpenWeb opens a file of the web app version. What leads out of its folder is not there.
func OpenWeb(version, name string) (*os.File, error) {
	if !own(version) || name == mark {
		return nil, fs.ErrNotExist
	}
	return os.OpenInRoot(WebDir(version), name)
}

// InstalledWeb is the version of the web app that is installed, "" for none: the one that this
// CloudVault wants or, until that is there, the oldest: a newer one may have been fetched for the
// CloudVault that is to take the place of this one.
func InstalledWeb() string {
	has := func(version string) bool {
		page, err := OpenWeb(version, "index.html")
		return err == nil && page.Close() == nil
	}
	if has(Web.Version) {
		return Web.Version
	}
	oldest, least := "", [3]int{}
	entries, _ := os.ReadDir(WebDir("")) // one that cannot be read has none
	for _, e := range entries {
		var n [3]int
		_, err := fmt.Sscanf(e.Name(), "%d.%d.%d", &n[0], &n[1], &n[2]) // else it is being made, or removed
		if err == nil && has(e.Name()) && (oldest == "" || slices.Compare(n[:], least[:]) < 0) {
			oldest, least = e.Name(), n
		}
	}
	return oldest
}

// InstallWeb fetches the web app that this CloudVault wants, unless it is there. A server finds
// the one of before until the new one is there as a whole. An error is a sentence for the user.
func InstallWeb(ctx context.Context, progress io.Writer) error {
	err := FetchWeb(ctx, progress)
	if err == nil {
		_ = keepWeb(ctx, Web.Version) // what cannot be removed is in nobody's way
	}
	return err
}

// FetchWeb is InstallWeb for a CloudVault that is not in its place yet: the web app of the one
// before stays beside it.
func FetchWeb(ctx context.Context, progress io.Writer) error {
	if err := os.MkdirAll(WebDir(""), 0o755); err != nil {
		return explain(ctx, err)
	}
	unlock, err := fsatomic.LockDir(ctx, WebDir(""))
	if err != nil {
		return explain(ctx, err)
	}
	defer unlock()
	if InstalledWeb() == Web.Version {
		return nil
	}
	return explain(ctx, putWeb(ctx, progress))
}

func putWeb(ctx context.Context, progress io.Writer) error {
	place := WebDir(Web.Version)
	if _, err := os.Lstat(place); err == nil && !own(Web.Version) {
		return sentence("this directory was not created by CloudVault and blocks the installation; move it, then retry: " + place)
	}
	work, err := os.MkdirTemp(WebDir(""), ".new-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	if err := os.WriteFile(filepath.Join(work, mark), nil, 0o600); err != nil { // what a power cut leaves goes next time
		return err
	}
	archive, unpacked := filepath.Join(work, Web.Name), filepath.Join(work, "web")
	address := fmt.Sprintf("https://github.com/CeeSmag/cloudvault-web/releases/download/v%s/%s", Web.Version, Web.Name)
	termstyle.Step(progress, "Download the web app", "Install the web app")
	if err := Fetch(ctx, address, Web.File, archive, progress); err != nil {
		return err
	}
	termstyle.Step(progress, "Install the web app")
	if err := unpack(archive, unpacked); err != nil {
		return err
	}
	if own(Web.Version) { // damaged
		if err := drop(Web.Version); err != nil {
			return err
		}
	}
	if err := os.Rename(unpacked, place); err != nil {
		return err
	}
	return fsatomic.SyncDir(WebDir(""))
}

// unpack writes the files of the archive, which is to be a web app, to the new folder dir, and
// the mark as the last.
func unpack(archive, dir string) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return errWrong
	}
	defer z.Close()
	if _, err := fs.Stat(z, "index.html"); err != nil || slices.ContainsFunc(z.File, func(f *zip.File) bool { return !filepath.IsLocal(f.Name) }) {
		return errWrong
	}
	if err := cmp.Or(os.CopyFS(dir, z), os.WriteFile(filepath.Join(dir, mark), nil, 0o600)); err != nil {
		return err
	}
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir():
			return fsatomic.SyncDir(path)
		}
		// The server sends no date with a file of this time. By a date, a browser would keep the
		// page of a newer version after going back to an older one.
		none := time.Unix(0, 0)
		return errors.Join(os.Chtimes(path, none, none), fsatomic.SyncFile(path)) //nolint:gosec // G122: nobody else has this folder yet
	})
}

// RemoveWeb removes the web app. An error is a sentence for the user.
func RemoveWeb(ctx context.Context) error { return explain(ctx, keepWeb(ctx, "")) }

// keepWeb removes every web app but the version, also what a power cut has left of one.
func keepWeb(ctx context.Context, version string) error {
	unlock, err := fsatomic.LockDir(ctx, WebDir(""))
	if errors.Is(err, fs.ErrNotExist) {
		return nil // there was never one
	}
	if err != nil {
		return err
	}
	defer unlock()
	entries, err := os.ReadDir(WebDir(""))
	for _, e := range entries {
		if e.Name() != version && own(e.Name()) {
			err = errors.Join(err, drop(e.Name()))
		}
	}
	return err
}

// drop removes a web app. It goes from its place in one go, so that a server never finds half of it.
func drop(name string) error {
	gone := WebDir(fmt.Sprintf(".new-%d", time.Now().UnixNano()))
	return cmp.Or(os.Rename(WebDir(name), gone), os.RemoveAll(gone))
}
