package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Copy copies a single file or directory from srcRel to destRel.
//
// If the destination (destRel, or the item of that name inside it when destRel
// is a folder) is a file and the source is a file, the copy replaces it: the
// copy is written next to it first and renamed over it, and the old file goes
// to the trash (replacedTrashID). Any other existing destination, such as a
// folder, answers ErrDestinationExists and nothing changes: merging a folder
// into another would overwrite the files inside without a trash item each.
func (s *Storage) Copy(ctx context.Context, srcRel, destRel, ifMatch string) (newETag, replacedTrashID string, err error) {
	plan := func() (srcPath, finalDest string, err error) {
		if srcPath, err = s.resolveLocked(srcRel); err != nil {
			return "", "", err
		}
		if ifMatch != "" {
			if _, ok := MatchETag(ifMatch, srcPath); !ok {
				return "", "", ErrETagMismatch
			}
		}
		destPath, err := s.resolveLocked(destRel)
		if err != nil {
			return "", "", err
		}
		finalDest = destPath
		if fi, err := os.Stat(destPath); err == nil && fi.IsDir() {
			finalDest = filepath.Join(destPath, filepath.Base(srcPath))
		}
		return srcPath, finalDest, nil
	}
	replaced, finalDest, err := s.copyOnto(OriginFrom(ctx), plan) // records the copy
	if err != nil {
		return "", "", err
	}
	s.noteResult(ctx, finalDest)
	if info, err := os.Stat(finalDest); err == nil && !info.IsDir() {
		newETag = FileETag(info)
	}
	if replaced != nil {
		replacedTrashID = replaced.ID
	}
	return newETag, replacedTrashID, nil
}

// copyPlan works out, under the namespace lock, what a copy copies and where it
// goes: the source path and the final path of the copy. The paths are found in
// the same critical section as the checks that follow, so an item addressed by
// its ID cannot have moved in between.
type copyPlan func() (srcPath, finalDest string, err error)

// copyOnto copies the source of plan to its destination (see Copy for what an
// existing destination does) and returns the trash item of the file it replaced
// and the final path of the copy.
//
// The data is copied to a hidden temp name next to the destination without
// holding the namespace lock (a big copy must not block every other change),
// and then published with one rename under the lock, so the copy appears whole
// or not at all. The destination is checked before the copy starts, so that a
// refused copy does not first spend minutes copying, and again at the commit.
// The paths are fixed when the copy starts: a folder renamed while a big copy
// runs makes it fail at the commit rather than land somewhere else.
func (s *Storage) copyOnto(origin string, plan copyPlan) (replaced *TrashItem, finalDest string, err error) {
	srcPath, finalDest, srcInfo, err := s.prepareCopy(origin, plan)
	if err != nil {
		return nil, "", err
	}

	tmpPath := filepath.Join(filepath.Dir(finalDest), writeTempPrefix+"copy-"+randomHex(8))
	if err := s.copyCounted(srcPath, tmpPath); err != nil {
		_ = os.RemoveAll(tmpPath) // what the failed copy made
		s.UsageChanged()
		s.noteChurn(tmpPath)
		return nil, "", err
	}

	if srcInfo.IsDir() {
		// File data was flushed as it was written; flush the folders of the tree
		// before it becomes visible.
		if err := s.syncTree(tmpPath); err != nil {
			_ = os.RemoveAll(tmpPath)
			s.UsageChanged()
			return nil, "", err
		}
	}
	// The copy has IDs of its own all the way down (copyTree gave them to every
	// file and folder as it made them); their rows are written once it is in place.
	rootID, below := s.idxReadTree(tmpPath)

	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	var old os.FileInfo
	replaced, old, err = s.commitCopy(tmpPath, finalDest, srcInfo, rootID)
	if err != nil {
		_ = os.RemoveAll(tmpPath)
		s.UsageChanged()
		s.noteChurn(tmpPath)
		return nil, "", err
	}
	s.idxPutTree(below)
	if replaced != nil {
		// the file it replaced is in the trash with its own ID: the feed says
		// so before it says the new file is there
		s.recordRemovedRef(origin, finalDest, old, s.refOf(replaced.ItemID, finalDest, false))
	}
	s.record(origin, OpAdd, finalDest)
	dirs := []string{filepath.Dir(finalDest)}
	if replaced != nil {
		dirs = append(dirs, s.trashDir)
	}
	if err := s.syncDirs(dirs...); err != nil {
		return nil, "", err
	}
	return replaced, finalDest, nil
}

// prepareCopy runs the plan and refuses a copy that cannot succeed before any
// data is copied, and makes the missing folders above a copied folder
// (journaled).
func (s *Storage) prepareCopy(origin string, plan copyPlan) (srcPath, finalDest string, srcInfo os.FileInfo, err error) {
	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	if srcPath, finalDest, err = plan(); err != nil {
		return "", "", nil, err
	}
	if srcInfo, err = os.Stat(srcPath); err != nil {
		return "", "", nil, err
	}
	if old, err := os.Lstat(finalDest); err == nil {
		if filepath.Clean(srcPath) == filepath.Clean(finalDest) {
			return "", "", nil, ErrCopyIntoSelf
		}
		if !old.Mode().IsRegular() || !srcInfo.Mode().IsRegular() {
			return "", "", nil, ErrDestinationExists
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", "", nil, err
	}
	if srcInfo.IsDir() {
		if err := s.mkdirAll(origin, filepath.Dir(finalDest), 0755); err != nil {
			return "", "", nil, err
		}
	}
	return srcPath, finalDest, srcInfo, nil // a file copy into a missing folder fails when the temp file is made
}

// commitCopy publishes the finished copy at tmpPath as finalDest. The caller
// holds nsMu. A file over a file replaces it (the old one goes to the trash);
// anything else already at finalDest is ErrDestinationExists.
func (s *Storage) commitCopy(tmpPath, finalDest string, srcInfo os.FileInfo, rootID string) (*TrashItem, os.FileInfo, error) {
	old, err := os.Lstat(finalDest)
	switch {
	case err == nil:
		if !old.Mode().IsRegular() || !srcInfo.Mode().IsRegular() {
			return nil, nil, ErrDestinationExists
		}
		return s.moveReplacing(tmpPath, finalDest, true, rootID)
	case errors.Is(err, fs.ErrNotExist):
		if err := s.renameNoReplace(tmpPath, finalDest); err != nil {
			return nil, nil, err
		}
		s.idxPlaceAs(finalDest, rootID)
		return nil, nil, nil
	}
	return nil, nil, err
}

// CopyMultiple copies multiple relative paths into destRel. Items that
// cannot be copied are skipped and named in failed (code destination_exists
// when the destination is a folder or the item is a folder over a file; a file
// over a file replaces it like Copy does, with the old file in the trash, and
// is named in replaced by its path), except when there is no room: then it
// stops and says so (ErrStorageFull or ErrReserveExhausted).
func (s *Storage) CopyMultiple(ctx context.Context, srcPaths []string, destRel string) (failed []FailedTransferItem, replaced map[string]string, err error) {
	if !IsItemRef(destRel) {
		if _, err := s.SafePath(destRel); err != nil {
			return nil, nil, err
		}
	}
	failed = []FailedTransferItem{}
	replaced = map[string]string{}
	for _, p := range srcPaths {
		if !IsItemRef(p) {
			if _, err := s.SafePath(p); err != nil {
				failed = append(failed, failedItem(p, "Invalid source path", "invalid_path"))
				continue
			}
		}
		item, err := s.copyOneInto(ctx, p, destRel)
		if err == nil {
			if item != nil {
				replaced[p] = item.ID
			}
			continue
		}
		if errors.Is(err, ErrStorageFull) || errors.Is(err, ErrReserveExhausted) {
			return failed, replaced, err
		}
		failed = append(failed, failedItem(p, "Item could not be copied", copyFailureCode(p, err)))
	}
	return failed, replaced, nil
}

func (s *Storage) copyOneInto(ctx context.Context, srcRel, destRel string) (*TrashItem, error) {
	plan := func() (string, string, error) {
		srcPath, err := s.resolveLocked(srcRel)
		if err != nil {
			return "", "", err
		}
		destPath, err := s.resolveLocked(destRel)
		if err != nil {
			return "", "", err
		}
		return srcPath, filepath.Join(destPath, filepath.Base(srcPath)), nil
	}
	item, finalDest, err := s.copyOnto(OriginFrom(ctx), plan)
	if err != nil {
		return nil, err
	}
	s.noteResult(ctx, finalDest)
	noteResultFor(ctx, srcRel)
	return item, nil
}

func copyFailureCode(srcRel string, err error) string {
	switch {
	case errors.Is(err, ErrDestinationExists):
		return "destination_exists"
	case errors.Is(err, ErrNotFound) && IsItemRef(srcRel):
		return "not_found"
	default:
		if c, _, ok := IDErrorCode(err); ok {
			return c
		}
		return "copy_failed"
	}
}

// copyCounted copies like CopyInternal, after making sure the copy fits:
// it adds bytes to the storage folder, unlike a move.
func (s *Storage) copyCounted(srcPath, destPath string) error {
	res, err := s.Reserve(treeSize(srcPath))
	if err != nil {
		return err
	}
	defer res.Release()
	return s.copyTree(srcPath, destPath, res, idsFresh)
}

// treeSize adds up the regular files under path (or path itself).
func treeSize(path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

// CopyInternal copies a file or directory tree from srcPath to destPath
// preserving modes and timestamps. It is how a move between file systems
// works, so it does not count against the storage limit (see copyCounted).
func (s *Storage) CopyInternal(srcPath, destPath string) error {
	return s.copyTree(srcPath, destPath, nil, idsCarry)
}

// idMode says what a copy does about item IDs.
type idMode int

const (
	// idsFresh: the copy is a new item: every file and folder gets a NEW ID,
	// set as it is made (before its data is flushed).
	idsFresh idMode = iota
	// idsCarry: the copy is a move across file systems: every file and folder
	// keeps the ID it had.
	idsCarry
)

// copyTree copies srcPath to destPath, counting what it writes on res (nil:
// not counted). A file it could not finish is removed. ids says what the
// copies do about item IDs.
func (s *Storage) copyTree(srcPath, destPath string, res *Reservation, ids idMode) error {
	cleanSrc := filepath.Clean(srcPath)
	cleanDest := filepath.Clean(destPath)
	if cleanDest == cleanSrc || strings.HasPrefix(cleanDest, cleanSrc+string(filepath.Separator)) {
		return ErrCopyIntoSelf
	}

	srcInfo, err := os.Stat(srcPath)
	if err != nil {
		return err
	}
	if !srcInfo.IsDir() {
		targetDst := destPath
		if dstInfo, err := os.Stat(destPath); err == nil && dstInfo.IsDir() {
			targetDst = filepath.Join(destPath, filepath.Base(srcPath))
		}
		return s.copySingleFile(srcPath, targetDst, srcInfo.Mode(), srcInfo.ModTime(), res, ids, true)
	}

	// For directory trees, defer per-file fsync to a single syncfs in syncTree
	// unless a test SyncDir hook is installed.
	syncEachFile := s.hooks.Load() != nil
	return filepath.WalkDir(srcPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcPath, path)
		if err != nil {
			return err
		}
		dPath := filepath.Join(destPath, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.IsDir() {
			if err := os.MkdirAll(dPath, info.Mode()); err != nil {
				return err
			}
			s.tagCopiedItem(path, dPath, ids)
			return nil
		}
		return s.copySingleFile(path, dPath, info.Mode(), info.ModTime(), res, ids, syncEachFile)
	})
}

func (s *Storage) tagCopiedItem(src, dst string, ids idMode) {
	if ids == idsCarry {
		s.carryID(src, dst)
		return
	}
	s.idxTagFresh(dst)
}

func (s *Storage) openCopySource(src string) (*os.File, error) {
	if IsWithin(filepath.Clean(src), s.rootDir) {
		return s.OpenFull(src)
	}
	// Sources outside rootDir (e.g. external trashDir on EXDEV restore) must
	// never follow symlinks to exfiltrate host files into the vault.
	lfi, err := os.Lstat(src)
	if err != nil {
		return nil, err
	}
	if lfi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: refusing to copy symlink from outside storage root", ErrInvalidPath)
	}
	return os.Open(src)
}

func (s *Storage) copySingleFile(src, dst string, mode os.FileMode, mtime time.Time, res *Reservation, ids idMode, syncFile bool) error {
	srcF, err := s.openCopySource(src)
	if err != nil {
		return err
	}
	defer srcF.Close()

	var replaced int64
	if old, err := os.Lstat(dst); err == nil && old.Mode().IsRegular() {
		replaced = old.Size()
	}
	dstF, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer dstF.Close()
	s.tagCopiedItem(src, dst, ids)
	if res != nil {
		s.usageRemoved(replaced)
	}

	if err := copyFileData(dstF, srcF, res); err != nil {
		_ = os.Remove(dst)
		if res != nil {
			s.UsageChanged()
		}
		return err
	}
	if syncFile {
		if err := dstF.Sync(); err != nil {
			return fmt.Errorf("failed to sync copied file: %w", err)
		}
	}
	_ = os.Chmod(dst, mode)
	_ = os.Chtimes(dst, mtime, mtime)
	SetFileCreatedAttr(dst, time.Now().UnixMilli())
	return nil
}

// copyFileData copies srcF into dstF using Linux reflink (FICLONE) when
// supported, falling back to kernel copy_file_range(2) in bounded chunks so
// quota checks stay accurate without locking per 32 KiB buffer.
func copyFileData(dstF, srcF *os.File, res *Reservation) error {
	if err := unix.IoctlFileClone(int(dstF.Fd()), int(srcF.Fd())); err == nil {
		if res != nil {
			if st, serr := srcF.Stat(); serr == nil {
				return res.TrackBytes(st.Size())
			}
		}
		return nil
	}
	if res == nil {
		_, err := io.Copy(dstF, srcF)
		return err
	}
	for {
		n, err := io.CopyN(dstF, srcF, diskCheckInterval)
		if n > 0 {
			if trackErr := res.TrackBytes(n); trackErr != nil {
				return trackErr
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// Cut moves a single item from srcRel to destRel. An existing destination is
// ErrDestinationExists unless overwrite is set; then it is moved to the trash
// first (see moveReplacing) and replacedTrashID names that trash item.
func (s *Storage) Cut(ctx context.Context, srcRel, destRel string, overwrite bool, ifMatch string) (newETag, replacedTrashID string, err error) {
	return s.moveOne(ctx, srcRel, destRel, false, overwrite, ifMatch)
}

// moveOne is one Cut under the namespace lock: the checks (source exists,
// If-Match, what the destination is) and the move happen with no other change
// to the folder tree in between. With intoFolder the destination is always a
// folder the item is moved into, otherwise only when it is an existing folder.
func (s *Storage) moveOne(ctx context.Context, srcRel, destRel string, intoFolder, overwrite bool, ifMatch string) (newETag, replacedTrashID string, err error) {
	origin := OriginFrom(ctx)
	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	srcPath, finalDest, err := s.resolveMoveLocked(ctx, srcRel, destRel, intoFolder, ifMatch)
	if err != nil {
		return "", "", err
	}

	replaced, old, err := s.moveReplacing(srcPath, finalDest, overwrite, s.idBefore(srcPath))
	if err != nil {
		return "", "", err
	}
	if replaced != nil {
		// the replaced item is in the trash with its own ID
		s.recordRemovedRef(origin, finalDest, old, s.refOf(replaced.ItemID, finalDest, false))
		replacedTrashID = replaced.ID
	}
	s.recordRename(origin, srcPath, finalDest)
	s.noteResult(ctx, finalDest)

	dirs := []string{filepath.Dir(srcPath), filepath.Dir(finalDest)}
	if replaced != nil {
		dirs = append(dirs, s.trashDir)
	}
	if err := s.syncDirs(dirs...); err != nil {
		return "", "", err
	}
	if info, err := os.Stat(finalDest); err == nil && !info.IsDir() {
		newETag = FileETag(info)
	}
	return newETag, replacedTrashID, nil
}

func (s *Storage) resolveMoveLocked(ctx context.Context, srcRel, destRel string, intoFolder bool, ifMatch string) (srcPath, finalDest string, err error) {
	if srcPath, err = s.resolveLocked(srcRel); err != nil {
		return "", "", err
	}
	destPath, err := s.resolveLocked(destRel)
	if err != nil {
		return "", "", err
	}
	if _, err := os.Stat(srcPath); err != nil {
		if os.IsNotExist(err) {
			return "", "", ErrNotFound
		}
		if os.IsPermission(err) {
			return "", "", ErrPermission
		}
		return "", "", err
	}
	if ifMatch != "" {
		if _, ok := MatchETag(ifMatch, srcPath); !ok {
			return "", "", ErrETagMismatch
		}
	}
	if err := s.checkDirSeq(ctx, srcPath); err != nil {
		return "", "", err
	}
	if intoFolder {
		return srcPath, filepath.Join(destPath, filepath.Base(srcPath)), nil
	}
	if fi, err := os.Stat(destPath); err == nil && fi.IsDir() {
		return srcPath, filepath.Join(destPath, filepath.Base(srcPath)), nil
	}
	return srcPath, destPath, nil
}

type FailedTransferItem struct {
	Path string `json:"path,omitempty"`
	// ID names the item when the request named it by its ID (`ops-by-id`).
	ID    string `json:"id,omitempty"`
	Error string `json:"error"`
	Code  string `json:"code"`
}

// failedItem is a FailedTransferItem for the item the request called p: a path, or
// an ID reference (reported by its ID, never as the internal reference).
func failedItem(p, msg, code string) FailedTransferItem {
	if kind, id, _, ok := parseItemRef(p); ok && kind == refItem {
		return FailedTransferItem{ID: id, Error: msg, Code: code}
	}
	return FailedTransferItem{Path: p, Error: msg, Code: code}
}

// CutMultiple moves multiple items into the folder destRel. replaced maps the
// path of each moved item to the trash id of the destination it replaced
// (overwrite). Each item is moved under the namespace lock on its own.
func (s *Storage) CutMultiple(ctx context.Context, srcPaths []string, destRel string, overwrite bool) (moved []string, failed []FailedTransferItem, replaced map[string]string) {
	if !IsItemRef(destRel) {
		if _, err := s.SafePath(destRel); err != nil {
			for _, p := range srcPaths {
				failed = append(failed, failedItem(p, err.Error(), "invalid_path"))
			}
			return nil, failed, nil
		}
	}

	moved = []string{}
	failed = []FailedTransferItem{}
	replaced = map[string]string{}

	for _, p := range srcPaths {
		if !IsItemRef(p) {
			if _, err := s.SafePath(p); err != nil {
				failed = append(failed, failedItem(p, "Invalid source path", "invalid_path"))
				continue
			}
		}
		_, replacedID, err := s.moveOne(ctx, p, destRel, true, overwrite, "")
		switch {
		case err == nil:
			noteResultFor(ctx, p)
			if replacedID != "" {
				replaced[p] = replacedID
			}
			moved = append(moved, p)
		case errors.Is(err, ErrNotFound):
			failed = append(failed, failedItem(p, "Source item not found", "not_found"))
		case errors.Is(err, ErrPermission):
			failed = append(failed, failedItem(p, "Permission denied", "permission_denied"))
		case errors.Is(err, ErrDestinationExists):
			failed = append(failed, failedItem(p, "Destination item already exists", "destination_exists"))
		default:
			if code, msg, ok := IDErrorCode(err); ok {
				failed = append(failed, failedItem(p, msg, code))
				continue
			}
			failed = append(failed, failedItem(p, "Item could not be moved", "move_failed"))
		}
	}
	return moved, failed, replaced
}
