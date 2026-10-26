package storage

// SetRenameHook makes the storage call fn instead of os.Rename for the moves
// of Cut, CutMultiple, Copy and MoveToTrash (nil: back to os.Rename). Call it
// before the storage is used from several goroutines.
func (s *Storage) SetRenameHook(fn func(oldpath, newpath string) error) { s.hooks.rename = fn }
