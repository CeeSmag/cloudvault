package itemindex

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

const (
	// IDAttr holds the ID of the item it is set on.
	IDAttr = "user.cloudvault.id"
	// VaultAttr holds the vault ID; it is set on the storage root only.
	VaultAttr = "user.cloudvault.vault"
)

var (
	// ErrNoID means the item carries no ID attribute (yet).
	ErrNoID = errors.New("the item has no id")
	// ErrXattrUnsupported means the item (or its file system) cannot hold the
	// attribute: IDs are then kept in the index only.
	ErrXattrUnsupported = errors.New("extended attributes are not supported here")
)

// ReadAttr returns the value of the attribute name of the item at path (a
// symbolic link is not followed). ErrNoID: not set. ErrXattrUnsupported: the
// file system or the item cannot have it.
func (x *Index) ReadAttr(path, name string) (string, error) {
	if x.noXattr {
		return "", ErrXattrUnsupported
	}
	var stackBuf [64]byte
	buf := stackBuf[:]
	n, err := unix.Lgetxattr(path, name, buf)
	if errors.Is(err, unix.ERANGE) {
		buf = make([]byte, 4096)
		n, err = unix.Lgetxattr(path, name, buf)
	}
	switch {
	case err == nil:
		return string(buf[:n]), nil
	case errors.Is(err, unix.ENODATA):
		return "", ErrNoID
	case errors.Is(err, unix.ENOTSUP), errors.Is(err, unix.EPERM):
		return "", ErrXattrUnsupported
	}
	return "", fmt.Errorf("reading %s of %s: %w", name, path, err)
}

// ReadID returns the ID stored on the item at path, or "" and ErrNoID. A value
// that is not shaped like an ID counts as none.
func (x *Index) ReadID(path string) (string, error) {
	v, err := x.ReadAttr(path, IDAttr)
	if err != nil {
		return "", err
	}
	if !ValidID(v) {
		return "", ErrNoID
	}
	return v, nil
}

// setAttr stores a value on the item at path. Only ENOTSUP (and EPERM, which
// symbolic links and special files give) mean "no attributes here"; a full
// disk or an I/O error is a real error. With create it fails with
// os.ErrExist when the attribute is already there, so that two processes
// tagging the same item agree on the first value. An item the owner cannot
// write (mode 0444) is made writable for the moment.
func (x *Index) setAttr(path, name, value string, create bool) error {
	if x.noXattr {
		return ErrXattrUnsupported
	}
	flags := 0
	if create {
		flags = unix.XATTR_CREATE
	}
	err := unix.Lsetxattr(path, name, []byte(value), flags)
	if errors.Is(err, unix.EACCES) {
		if info, statErr := os.Lstat(path); statErr == nil && info.Mode().Perm()&0o200 == 0 {
			if os.Chmod(path, info.Mode().Perm()|0o200) == nil {
				err = unix.Lsetxattr(path, name, []byte(value), flags)
				_ = os.Chmod(path, info.Mode().Perm())
			}
		}
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.EEXIST):
		return os.ErrExist
	case errors.Is(err, unix.ENOTSUP), errors.Is(err, unix.EPERM):
		return ErrXattrUnsupported
	}
	return fmt.Errorf("setting %s of %s: %w", name, path, err)
}

// WriteID stores id on the item at path, replacing what was there.
func (x *Index) WriteID(path, id string) error { return x.setAttr(path, IDAttr, id, false) }

// TagID gives the item at path an ID when it has none and returns the ID it
// carries afterwards (a concurrent tagger's, if it was first). fresh says this
// call set it. ErrXattrUnsupported: the item cannot carry one.
func (x *Index) TagID(path string) (id string, fresh bool, err error) {
	if cur, err := x.ReadID(path); err == nil {
		return cur, false, nil
	} else if !errors.Is(err, ErrNoID) {
		return "", false, err
	}
	id = x.newID()
	switch err := x.setAttr(path, IDAttr, id, true); {
	case err == nil:
		return id, true, nil
	case errors.Is(err, os.ErrExist):
		if cur, rerr := x.ReadID(path); rerr == nil {
			return cur, false, nil
		}
		// present but not shaped like an ID: replace it
		if werr := x.WriteID(path, id); werr != nil {
			return "", false, werr
		}
		return id, true, nil
	default:
		return "", false, err
	}
}

// CopyID copies the ID of the item at src to the item at dst (a move that had
// to copy). ErrNoID when src has none.
func (x *Index) CopyID(src, dst string) error {
	id, err := x.ReadID(src)
	if err != nil {
		return err
	}
	return x.WriteID(dst, id)
}
