package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"cloudvault/internal/storage/itemindex"
)

// Addressing by item ID (`ops-by-id`, step 5 of ITEM_IDS_PLAN.md).
//
// The operations of this package take the path of the item as a string. A
// request that names an item by its ID passes an ID reference in that place
// instead (ItemRefPath, ItemRefDest, ItemRefSibling). The operation turns it into
// a path with resolveLocked in the same critical section as the change itself,
// under nsMu, so a rename that runs just before cannot make the path stale. A
// reference starts with a NUL byte, which SafePath refuses: an operation that
// does not resolve its arguments fails closed, it never acts on a guess.
//
// An ID is resolved with the index (Chain: the names from the item up to the
// root), and the disk must agree: the item at that path carries the ID, or
// without extended attributes sits on the inode the row has. If the index says
// one thing and the disk another (a change made outside the API that the rescan
// has not seen yet) the answer is ErrIDStale, and nothing is changed.

var (
	// ErrIDsUnsupported: the request names an ID but item IDs are off.
	ErrIDsUnsupported = errors.New("item ids are not available")
	// ErrIndexRebuilding: the index is being rebuilt from the disk and cannot answer.
	ErrIndexRebuilding = errors.New("the item index is being rebuilt")
	// ErrInvalidItemID: the string is not shaped like an item ID.
	ErrInvalidItemID = errors.New("invalid item id")
	// ErrIDInTrash: the item is in the trash.
	ErrIDInTrash = errors.New("the item is in the trash")
	// ErrIDStale: the index and the disk disagree about where the item is (or
	// the row was lost); retry later or use the path.
	ErrIDStale = errors.New("the item id does not match the disk")
	// ErrNotADirectory: an ID given as a folder names something else.
	ErrNotADirectory = errors.New("not a directory")
)

// errIDNotFound is an ID that is unknown or was retired. It is an ErrNotFound.
var errIDNotFound = fmt.Errorf("%w: unknown item id", ErrNotFound)

const (
	refItem    = "\x00id:" // refItem + id
	refDest    = "\x00in:" // refDest + parentID + "\x00" + name
	refSibling = "\x00as:" // refSibling + id + "\x00" + name
)

// ValidItemID reports whether s has the shape of an item ID.
func ValidItemID(s string) bool { return itemindex.ValidID(s) }

// ValidItemName reports whether name is a single, ordinary file name.
func ValidItemName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 255 {
		return false
	}
	return !strings.ContainsAny(name, "/\\\x00")
}

// ItemRefPath stands for the item with the given ID where an operation takes a
// path.
func ItemRefPath(id string) string { return refItem + id }

// ItemRefDest stands for a destination: the name inside the folder with the
// given ID. With an empty name it is the folder itself (a move or copy into it).
func ItemRefDest(parentID, name string) string { return refDest + parentID + "\x00" + name }

// ItemRefSibling stands for the destination name next to the item with the
// given ID (a rename).
func ItemRefSibling(id, name string) string { return refSibling + id + "\x00" + name }

// IsItemRef reports whether rel is an ID reference and not a path.
func IsItemRef(rel string) bool { return strings.HasPrefix(rel, "\x00") }

// parseItemRef splits an ID reference. ok is false for an ordinary path.
func parseItemRef(rel string) (kind, id, name string, ok bool) {
	for _, prefix := range []string{refItem, refDest, refSibling} {
		if rest, found := strings.CutPrefix(rel, prefix); found {
			id, name, _ = strings.Cut(rest, "\x00")
			return prefix, id, name, true
		}
	}
	return "", "", "", false
}

// resolveLocked turns an argument of an operation into an absolute path: an
// ordinary path goes through SafePath, an ID reference is resolved. The caller
// holds nsMu.
func (s *Storage) resolveLocked(rel string) (string, error) {
	kind, id, name, ok := parseItemRef(rel)
	if !ok {
		return s.SafePath(rel)
	}
	switch kind {
	case refItem:
		_, full, err := s.itemPathLocked(id)
		return full, err
	case refSibling:
		if !ValidItemName(name) {
			return "", ErrInvalidPath
		}
		_, full, err := s.itemPathLocked(id)
		if err != nil {
			return "", err
		}
		if filepath.Clean(full) == s.rootDir {
			return "", ErrInvalidPath
		}
		return s.SafePath(s.ToRelPath(filepath.Join(filepath.Dir(full), name)))
	default: // refDest
		_, dir, err := s.itemPathLocked(id)
		if err != nil {
			return "", err
		}
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			return "", ErrNotADirectory
		}
		if name == "" {
			return dir, nil
		}
		if !ValidItemName(name) {
			return "", ErrInvalidPath
		}
		return s.SafePath(s.ToRelPath(filepath.Join(dir, name)))
	}
}

// resolveOutsideLock is resolveLocked for an operation that does not hold the
// lock: an ID reference is resolved under it for the moment of the lookup.
func (s *Storage) resolveOutsideLock(rel string) (string, error) {
	if !IsItemRef(rel) {
		return s.SafePath(rel)
	}
	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	return s.resolveLocked(rel)
}

// resolveRel is resolveLocked that returns the path relative to the storage
// folder as well.
func (s *Storage) resolveRel(rel string) (full, relPath string, err error) {
	full, err = s.resolveLocked(rel)
	if err != nil {
		return "", "", err
	}
	return full, s.ToRelPath(full), nil
}

// itemPathLocked finds the path of the live item with the given ID. The caller
// holds nsMu.
func (s *Storage) itemPathLocked(id string) (rel, full string, err error) {
	if !ValidItemID(id) {
		return "", "", ErrInvalidItemID
	}
	x := s.ix()
	if x == nil {
		return "", "", ErrIDsUnsupported
	}
	if !x.Ready() {
		return "", "", ErrIndexRebuilding
	}
	chain, found, err := x.Chain(id)
	if err != nil {
		return "", "", fmt.Errorf("looking up an item id: %w", err)
	}
	if !found {
		return "", "", errIDNotFound
	}
	item := chain[0]
	switch item.State {
	case itemindex.StateGone:
		return "", "", errIDNotFound
	case itemindex.StateTrash:
		return "", "", ErrIDInTrash
	case itemindex.StateLost:
		return "", "", ErrIDStale
	}
	for _, up := range chain[1:] {
		switch up.State {
		case itemindex.StateTrash:
			return "", "", ErrIDInTrash
		case itemindex.StateGone:
			return "", "", errIDNotFound
		case itemindex.StateLost:
			return "", "", ErrIDStale
		}
	}
	top := chain[len(chain)-1]
	if top.ParentID != "" || top.ID != x.RootID() {
		return "", "", ErrIDStale // the chain does not reach the storage folder
	}
	names := make([]string, 0, len(chain))
	for i := len(chain) - 2; i >= 0; i-- {
		names = append(names, chain[i].Name)
	}
	rel = "/" + strings.Join(names, "/")
	if full, err = s.SafePath(rel); err != nil {
		return "", "", ErrIDStale
	}
	if !s.diskHasItem(x, full, item) {
		return "", "", ErrIDStale
	}
	return rel, full, nil
}

// diskHasItem reports whether the item at full is the one the row describes:
// it carries the row's ID, or (no extended attributes) it is on the row's inode.
func (s *Storage) diskHasItem(x *itemindex.Index, full string, row itemindex.Item) bool {
	if filepath.Clean(full) == s.rootDir {
		return row.ID == x.RootID()
	}
	fi, err := os.Lstat(full)
	if err != nil || fi.IsDir() != row.IsDir || !(fi.IsDir() || fi.Mode().IsRegular()) {
		return false
	}
	if x.Durable() {
		got, err := x.ReadID(full)
		return err == nil && got == row.ID
	}
	dev, ino := itemindex.StatIDs(fi)
	return row.Dev == dev && row.Ino == ino
}

// ResolveItemPath returns the path (relative to the storage folder, starting
// with "/") of the item with the given ID. It takes the namespace lock for the
// moment of the lookup. For reads, which take no lock themselves; an operation
// that changes something resolves inside its own critical section instead.
func (s *Storage) ResolveItemPath(id string) (string, error) {
	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	rel, _, err := s.itemPathLocked(id)
	return rel, err
}

// WithItem runs fn with the path of the item with the given ID while the
// namespace lock is held, so the item cannot be renamed between the lookup and
// whatever fn opens. fn must be short (open a file, stat it) and must not call
// back into the storage.
func (s *Storage) WithItem(id string, fn func(rel, full string) error) error {
	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	rel, full, err := s.itemPathLocked(id)
	if err != nil {
		return err
	}
	return fn(rel, full)
}

// ResolveItemRef is ResolveLocked for the API: the relative path an ID
// reference (or an ordinary path) stands for right now.
func (s *Storage) ResolveItemRef(rel string) (string, error) {
	if !IsItemRef(rel) {
		return rel, nil
	}
	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	_, p, err := s.resolveRel(rel)
	return p, err
}

// IDErrorCode maps the errors of an ID lookup to the code and message the API
// answers with. ok is false for any other error.
func IDErrorCode(err error) (code, msg string, ok bool) {
	switch {
	case errors.Is(err, ErrIDInTrash):
		return "in_trash", "The item is in the trash", true
	case errors.Is(err, ErrIDStale):
		return "id_stale", "The item id does not match the server's folder yet; retry later or use the path", true
	case errors.Is(err, ErrIndexRebuilding):
		return "index_rebuilding", "The server is rebuilding its item index; retry later", true
	case errors.Is(err, ErrIDsUnsupported):
		return "ids_unsupported", "This server does not keep item ids", true
	case errors.Is(err, ErrInvalidItemID):
		return "invalid_id", "Invalid item id", true
	case errors.Is(err, ErrNotADirectory):
		return "not_a_directory", "The destination folder is not a folder", true
	}
	return "", "", false
}

// RefID returns the item ID an ID reference of kind ItemRefPath stands for ("" for a path).
func RefID(rel string) string {
	if kind, id, _, ok := parseItemRef(rel); ok && kind == refItem {
		return id
	}
	return ""
}
