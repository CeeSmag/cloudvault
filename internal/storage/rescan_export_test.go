package storage

// ForgetListing makes the rescan stop watching dir, as if nobody had listed it
// for an hour.
func (s *Storage) ForgetListing(dir string) {
	sn := &s.snap
	sn.mu.Lock()
	defer sn.mu.Unlock()
	if ds := sn.dirs[dir]; ds != nil {
		sn.total -= len(ds.entries)
		delete(sn.dirs, dir)
	}
}
