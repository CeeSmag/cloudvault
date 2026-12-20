package storage

import (
	"fmt"
	"io/fs"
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

// WalkTree lists everything below relPath, depth first and in name order.
func (s *Storage) WalkTree(relPath, cursor string, limit int) (items []TreeEntry, nextCursor string, err error) {
	start, _, err := s.openDirForList(relPath)
	if err != nil {
		return nil, "", err
	}
	base := cleanListPath(relPath)
	resume, err := parseTreeCursor(base, cursor)
	if err != nil {
		return nil, "", err
	}
	if limit <= 0 {
		limit = 1000
	}

	tw := treeWalker{s: s, want: limit + 1}
	more := tw.walk(start, base, resume, 0)
	items = tw.items
	if more && len(items) > limit {
		items = items[:limit]
		nextCursor = items[limit-1].Path
	}
	if items == nil {
		items = []TreeEntry{}
	}
	return items, nextCursor, nil
}

func parseTreeCursor(base, cursor string) ([]string, error) {
	if cursor == "" {
		return nil, nil
	}
	c := cleanListPath(cursor)
	if c == base || !(base == "/" || strings.HasPrefix(c, base+"/")) {
		return nil, fmt.Errorf("%w: cursor is not below the listed folder", ErrInvalidPath)
	}
	return strings.Split(strings.Trim(strings.TrimPrefix(c, base), "/"), "/"), nil
}

type treeWalker struct {
	s     *Storage
	want  int
	items []TreeEntry
}

func (tw *treeWalker) walk(dirFull, dirRel string, resume []string, depth int) bool {
	if depth > maxTreeDepth {
		return false
	}
	dirFile, err := tw.s.OpenFull(dirFull)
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

	ids := tw.s.newDirIDs(dirFull)
	isRootDir := dirFull == tw.s.rootDir
	relPrefix := normalizeRelPrefix(dirRel)
	for _, e := range entries {
		if tw.visitEntry(dirfd, dirFull, relPrefix, isRootDir, e, resume, ids, depth) {
			return true
		}
	}
	return false
}

func (tw *treeWalker) visitEntry(dirfd int, dirFull, relPrefix string, isRootDir bool, e fs.DirEntry, resume []string, ids *dirIDs, depth int) bool {
	name := e.Name()
	if tw.s.shouldSkipEntry(isRootDir, name) {
		return false
	}
	emit, sub, skip := cursorMatch(name, resume)
	if skip {
		return false
	}
	childFull := dirFull + string(filepath.Separator) + name
	childRel := relPrefix + name
	if emit {
		if te, ok := tw.buildTreeEntry(dirfd, childFull, childRel, name, isSymlink(e), ids); ok {
			tw.items = append(tw.items, te)
			if len(tw.items) >= tw.want {
				return true
			}
		}
	}
	if e.IsDir() {
		return tw.walk(childFull, childRel, sub, depth+1)
	}
	return false
}

func cursorMatch(name string, resume []string) (emit bool, sub []string, skip bool) {
	if len(resume) == 0 {
		return true, nil, false
	}
	if name < resume[0] {
		return false, nil, true
	}
	if name == resume[0] {
		return false, resume[1:], false
	}
	return true, nil, false
}

func (tw *treeWalker) buildTreeEntry(dirfd int, childFull, childRel, name string, sym bool, ids *dirIDs) (TreeEntry, bool) {
	if !sym {
		var stx unix.Statx_t
		if err := unix.Statx(dirfd, name, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BASIC_STATS, &stx); err != nil {
			return TreeEntry{}, false
		}
		isDir := (stx.Mode & unix.S_IFMT) == unix.S_IFDIR
		mtime := time.Unix(stx.Mtime.Sec, int64(stx.Mtime.Nsec))
		te := TreeEntry{Name: name, Path: childRel, IsDir: isDir, Size: int64(stx.Size), MtimeMs: mtime.UnixMilli()}
		if !isDir {
			te.ETag = formatFileETag(int64(stx.Size), mtime.UnixNano())
		}
		if ids != nil {
			te.ID, te.ParentID = ids.of(name, statxToFileInfo(name, &stx), false)
		}
		return te, true
	}
	fi, err := tw.s.StatFull(childFull)
	if err != nil {
		return TreeEntry{}, false
	}
	te := TreeEntry{Name: name, Path: childRel, IsDir: fi.IsDir(), Size: fi.Size(), MtimeMs: fi.ModTime().UnixMilli()}
	if !fi.IsDir() {
		te.ETag = FileETag(fi)
	}
	if ids != nil {
		te.ID, te.ParentID = ids.of(name, fi, true)
	}
	return te, true
}
