package storage

import (
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// An ID given to an item that already exists (a legacy item that is renamed,
// listed or looked at for the first time) is an extended attribute set after
// the item's data was flushed. Flushing each one would slow a first listing of
// a big folder down to the speed of the disk, so they are flushed together: the
// first one starts a short timer, and when it fires one syncfs on the storage
// folder's file system makes them all durable. A crash before that loses at
// worst an ID the client has seen; the item gets a new one at the next walk,
// which clients treat like any item that appeared.

// idSyncDelay is how long the first lazily given ID waits for others.
const idSyncDelay = 2 * time.Second

// syncFilesystem flushes the file system that holds dir. A package variable so
// that tests can count and stub it.
var syncFilesystem = func(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("opening %s to flush its file system: %w", dir, err)
	}
	defer f.Close()
	if err := unix.Syncfs(int(f.Fd())); err != nil {
		return fmt.Errorf("flushing the file system: %w", err)
	}
	return nil
}

// idSyncer is the debounce state of Storage.scheduleIDSync.
type idSyncer struct {
	mu      sync.Mutex
	timer   *time.Timer
	pending bool
	delay   time.Duration // idSyncDelay unless a test sets it
}

// scheduleIDSync notes that an ID was written to an existing item and makes
// sure a syncfs follows soon.
func (s *Storage) scheduleIDSync() {
	d := &s.idsync
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pending = true
	if d.timer != nil {
		return // one is already on its way and will cover this ID too
	}
	delay := d.delay
	if delay <= 0 {
		delay = idSyncDelay
	}
	d.timer = time.AfterFunc(delay, s.flushIDSync)
}

// flushIDSync runs the syncfs now if one is pending. The timer calls it; so do
// the end of a walk and CloseIndex.
func (s *Storage) flushIDSync() {
	d := &s.idsync
	d.mu.Lock()
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
	pending := d.pending
	d.pending = false
	d.mu.Unlock()
	if !pending {
		return
	}
	if err := syncFilesystem(s.rootDir); err != nil {
		logf := s.idxState.logf
		if logf == nil {
			logf = log.Printf
		}
		logf("Item IDs: could not flush the ids given to existing items: %v", err)
	}
}
