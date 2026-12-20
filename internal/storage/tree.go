package storage

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// TreeEntry is one item of a recursive listing.
type TreeEntry struct {
	// ID and ParentID are as in FileInfo (`item-ids`).
	ID       string `json:"id,omitempty"`
	ParentID string `json:"parent_id,omitempty"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	IsDir    bool   `json:"is_dir"`
	Size     int64  `json:"size"`
	MtimeMs  int64  `json:"mtime_ms"`
	ETag     string `json:"etag,omitempty"`
}

// maxTreeDepth stops a pathological tree from exhausting the stack.
const maxTreeDepth = 256

// WalkTree lists everything below relPath, depth first and in name order: a
// folder comes before its content, and the entries of each folder are sorted
// by name (the order of GET /api/fs/list). It returns up to limit entries
// that follow cursor (the path of the last entry of the previous page; "" for
// the first page) and, when there are more, the cursor for the next page.
//
// The cursor is compared by path components, not looked up, so it keeps
// working when the entry it names was removed in the meantime. Folders reached
// through a symbolic link are listed as folders but not entered. The same
// entries as in a listing are left out: .trash and .cache at the root, temp
// files and OS junk.
func (s *Storage) WalkTree(relPath, cursor string, limit int) (items []TreeEntry, nextCursor string, err error) {
	start, err := s.SafePath(relPath)
	if err != nil {
		return nil, "", err
	}
	base := cleanListPath(relPath)
	info, err := s.StatFull(start)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, "", ErrNotFound
		}
		if os.IsPermission(err) {
			return nil, "", ErrPermission
		}
		return nil, "", err
	}
	if !info.IsDir() {
		return nil, "", fmt.Errorf("%w: path is not a directory", ErrInvalidPath)
	}

	var resume []string
	if cursor != "" {
		c := cleanListPath(cursor)
		if c == base || !(base == "/" || strings.HasPrefix(c, base+"/")) {
			return nil, "", fmt.Errorf("%w: cursor is not below the listed folder", ErrInvalidPath)
		}
		resume = strings.Split(strings.Trim(strings.TrimPrefix(c, base), "/"), "/")
	}
	if limit <= 0 {
		limit = 1000
	}

	// one more than asked tells whether another page exists
	want := limit + 1
	var walk func(dirFull, dirRel string, resume []string, depth int) bool
	walk = func(dirFull, dirRel string, resume []string, depth int) (full bool) {
		if depth > maxTreeDepth {
			return false
		}
		dirFile, err := s.OpenFull(dirFull)
		if err != nil {
			return false
		}
		entries, err := dirFile.ReadDir(-1)
		if err != nil {
			_ = dirFile.Close()
			return false
		}
		dirfd := int(dirFile.Fd())
		defer dirFile.Close()

		slices.SortFunc(entries, func(a, b fs.DirEntry) int {
			return strings.Compare(a.Name(), b.Name())
		})

		ids := s.newDirIDs(dirFull)
		isRootDir := dirFull == s.rootDir
		relPrefix := dirRel
		if relPrefix != "/" {
			relPrefix += "/"
		}
		for _, e := range entries {
			name := e.Name()
			if isRootDir && (name == ".trash" || name == ".cache") || isTempName(name) || s.IsOSJunk(name) {
				continue
			}
			var sub []string
			emit := true
			switch {
			case len(resume) > 0 && name < resume[0]:
				continue // before the cursor: already sent, with everything below it
			case len(resume) > 0 && name == resume[0]:
				// The cursor entry itself, or a folder on the way to it, was sent
				// already; what is below it continues after the cursor.
				emit = false
				sub = resume[1:]
			}

			childFull := dirFull + string(filepath.Separator) + name
			childRel := relPrefix + name
			sym := isSymlink(e)
			if emit {
				var te TreeEntry
				if !sym {
					var stx unix.Statx_t
					if err := unix.Statx(dirfd, name, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BASIC_STATS, &stx); err != nil {
						continue
					}
					isDir := (stx.Mode & unix.S_IFMT) == unix.S_IFDIR
					mtime := time.Unix(stx.Mtime.Sec, int64(stx.Mtime.Nsec))
					te = TreeEntry{Name: name, Path: childRel, IsDir: isDir, Size: int64(stx.Size), MtimeMs: mtime.UnixMilli()}
					if !isDir {
						te.ETag = formatFileETag(int64(stx.Size), mtime.UnixNano())
					}
					if ids != nil {
						te.ID, te.ParentID = ids.of(name, statxToFileInfo(name, &stx), false)
					}
				} else {
					fi, err := s.StatFull(childFull)
					if err != nil {
						continue // vanished, or a dangling/escaping link: listings skip those too
					}
					te = TreeEntry{Name: name, Path: childRel, IsDir: fi.IsDir(), Size: fi.Size(), MtimeMs: fi.ModTime().UnixMilli()}
					if !fi.IsDir() {
						te.ETag = FileETag(fi)
					}
					if ids != nil {
						te.ID, te.ParentID = ids.of(name, fi, true)
					}
				}
				items = append(items, te)
				if len(items) >= want {
					return true
				}
			}
			if e.IsDir() { // a real folder, not a link to one
				if walk(childFull, childRel, sub, depth+1) {
					return true
				}
			}
		}
		return false
	}
	more := walk(start, base, resume, 0)
	if more && len(items) > limit {
		items = items[:limit]
		nextCursor = items[limit-1].Path
	}
	if items == nil {
		items = []TreeEntry{}
	}
	return items, nextCursor, nil
}
