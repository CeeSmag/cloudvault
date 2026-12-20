package journal

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Change operations carried by Event.Op.
const (
	OpAdd    = "add"
	OpChange = "change"
	OpRemove = "remove"
	OpRename = "rename"
)

// Defaults of the change journal (see Options).
const (
	DefaultRing         = 50000
	DefaultMaxFileBytes = 16 << 20
	DefaultFlush        = 100 * time.Millisecond

	formatVersion = 1
	// MaxWaiters is how many requests may wait for news at once.
	MaxWaiters = 64
)

// ErrLocked means another process holds the journal file.
var ErrLocked = errors.New("change journal is in use by another process")

// Event is one entry of the change journal: something that changed in
// the storage folder, spelled the way the API spells paths.
type Event struct {
	Seq     int64  `json:"seq"`
	Op      string `json:"op"`
	Path    string `json:"path"`
	From    string `json:"from,omitempty"`
	IsDir   bool   `json:"is_dir"`
	Size    int64  `json:"size"`
	MtimeMs int64  `json:"mtime_ms"`
	ETag    string `json:"etag,omitempty"`
	// ID and ParentID are the item's permanent ID and the ID of the folder it
	// is in after the change (`item-ids`); FromParentID is the folder a rename
	// came from. A remove carries the ID the item had. They are omitted while
	// item IDs are off, for an item without an ID and while the index is rebuilt
	// (the rescan then reports without IDs).
	ID           string `json:"id,omitempty"`
	ParentID     string `json:"parent_id,omitempty"`
	FromParentID string `json:"from_parent_id,omitempty"`
	// Origin is the Idempotency-Key of the request that caused the change (a
	// batch operation: its own key, else the batch's); empty for changes found
	// by the rescan or made by uploads and saves.
	Origin string `json:"origin,omitempty"`
}

// Options tunes the journal; zero values mean the defaults.
type Options struct {
	// RingSize is how many of the latest events are kept (memory and file).
	RingSize int
	// MaxFileBytes is the size at which the file is compacted down to the
	// ring (it also compacts when it is larger than twice its last compacted
	// size, so a ring of very long paths does not compact on every flush).
	MaxFileBytes int64
	// FlushInterval is how often new events are written and fsynced.
	FlushInterval time.Duration
	// LogWarn receives journal damage/unclean-close warnings (defaults to log.Printf).
	LogWarn func(format string, args ...any)
	// LogDebug receives guarded debug lifecycle logs (no-op when nil).
	LogDebug func(format string, args ...any)
}

// IsZero reports whether all option fields are unset.
func (o Options) IsZero() bool {
	return o.RingSize == 0 && o.MaxFileBytes == 0 && o.FlushInterval == 0 && o.LogWarn == nil && o.LogDebug == nil
}

func (j *Log) warnf(format string, args ...any) {
	if j.opts.LogWarn != nil {
		j.opts.LogWarn(format, args...)
		return
	}
	log.Printf("Warning: "+format, args...)
}

func (j *Log) debugf(format string, args ...any) {
	if j.opts.LogDebug != nil {
		j.opts.LogDebug(format, args...)
	}
}

func (o Options) withDefaults() Options {
	if o.RingSize <= 0 {
		o.RingSize = DefaultRing
	}
	if o.MaxFileBytes <= 0 {
		o.MaxFileBytes = DefaultMaxFileBytes
	}
	if o.FlushInterval <= 0 {
		o.FlushInterval = DefaultFlush
	}
	return o
}

// Log numbers changes and keeps the latest ones in a ring. Persisted
// (OpenJournalFile), it also appends them to a file that is fsynced in
// batches, so the numbers and the epoch survive a restart.
//
// Recording never touches the disk: the event is stored in memory and queued,
// and a background writer appends the queue to the file. No lock is held
// across disk I/O.
type Log struct {
	opts Options

	mu          sync.Mutex
	epoch       string
	seq         int64
	ring        []Event       // circular; len(ring) <= opts.RingSize
	start       int           // index of the oldest event once the ring is full
	changed     chan struct{} // closed (and replaced) whenever an event is appended
	pending     []Event       // events not yet encoded/written to the file
	pendingSwap []Event       // reusable backing slice swapped into pending on flush
	file        *journalFile  // nil: memory only
	waiters     atomic.Int32
	down        chan struct{} // closed when the server starts to shut down
	downMu      sync.Once
}

func newEpoch() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error on supported platforms
	return hex.EncodeToString(b[:])
}

// New returns an empty in-memory journal with a new epoch.
func New(opts Options) *Log {
	opts = opts.withDefaults()
	return &Log{opts: opts, epoch: newEpoch(), changed: make(chan struct{}), down: make(chan struct{})}
}

// WakeWaiters tells every request waiting for news (and every one that starts
// to wait later) to answer now. The server calls it when it starts to shut
// down, so that a long-poll does not hold the shutdown for its whole wait; the
// answer is the usual one (no events, the same epoch and seq) and the client
// simply asks again. It changes nothing in the journal itself.
func (j *Log) WakeWaiters() { j.downMu.Do(func() { close(j.down) }) }

// ShuttingDown is closed once WakeWaiters was called.
func (j *Log) ShuttingDown() <-chan struct{} { return j.down }

// State returns the epoch and the latest sequence number.
func (j *Log) State() (epoch string, seq int64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.epoch, j.seq
}

// Append numbers ev and stores it. It returns the event with its seq.
func (j *Log) Append(ev Event) Event {
	j.mu.Lock()
	j.seq++
	ev.Seq = j.seq
	if len(j.ring) < j.opts.RingSize {
		j.ring = append(j.ring, ev)
	} else {
		j.ring[j.start] = ev
		j.start = (j.start + 1) % len(j.ring)
	}
	var notify chan struct{}
	if j.file != nil && !j.file.closed {
		j.pending = append(j.pending, ev)
		notify = j.file.notify
	}
	woken := j.changed
	j.changed = make(chan struct{})
	j.mu.Unlock()
	if notify != nil {
		select {
		case notify <- struct{}{}:
		default:
		}
	}
	close(woken)
	return ev
}

func encodeLine(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil { // a plain struct of strings and numbers cannot fail
		return nil
	}
	return append(b, '\n')
}

// ReadResult is the answer of Log.Read.
type ReadResult struct {
	Epoch  string
	Seq    int64
	Events []Event
	// More says the limit cut the events short.
	More bool
	// Reset says the caller cannot continue from what it has: its epoch is not
	// this journal's, or its position is older than the oldest event kept or
	// ahead of the latest one. Events is empty then.
	Reset bool
	// Stale is a Reset whose only reason is that the caller's position is older
	// than the oldest event kept: its epoch is this journal's and its position is
	// not ahead of the latest event. (An answer built from something other than
	// the ring may catch such a caller up.)
	Stale bool
	// Wake is closed when an event is appended after this read.
	Wake <-chan struct{}
}

// Read returns the events after since (nil: only the current state, to
// bootstrap), at most limit of them. epoch is the one the caller last saw
// ("" if unknown). Everything is read under one lock, so Wake cannot miss an
// event that arrives after Events was taken.
func (j *Log) Read(since *int64, epoch string, limit int) ReadResult {
	j.mu.Lock()
	defer j.mu.Unlock()
	res := ReadResult{Epoch: j.epoch, Seq: j.seq, Wake: j.changed, Events: []Event{}}
	if since == nil {
		return res
	}
	oldest := j.seq - int64(len(j.ring)) + 1
	if (epoch != "" && epoch != j.epoch) || *since > j.seq || *since < 0 || *since+1 < oldest {
		res.Reset = true
		res.Stale = epoch != "" && epoch == j.epoch && *since >= 0 && *since <= j.seq && *since+1 < oldest
		return res
	}
	n := j.seq - *since
	if n == 0 {
		return res
	}
	if limit > 0 && n > int64(limit) {
		n, res.More = int64(limit), true
	}
	res.Events = make([]Event, 0, n)
	for seq := *since + 1; seq < *since+1+n; seq++ {
		// index of seq: the oldest event sits at start, and has seq oldest
		idx := (j.start + int(seq-oldest)) % len(j.ring)
		res.Events = append(res.Events, j.ring[idx])
	}
	return res
}

// AcquireWaiter reserves one of the MaxWaiters waiting places.
func (j *Log) AcquireWaiter() bool {
	if j.waiters.Add(1) > MaxWaiters {
		j.waiters.Add(-1)
		return false
	}
	return true
}

// WaitersNow is how many requests are waiting for news right now.
func (j *Log) WaitersNow() int { return int(j.waiters.Load()) }

// ReleaseWaiter gives back a place taken by AcquireWaiter.
func (j *Log) ReleaseWaiter() { j.waiters.Add(-1) }

// snapshotLocked copies the ring, oldest first.
func (j *Log) snapshotLocked() []Event {
	out := make([]Event, 0, len(j.ring))
	for i := range j.ring {
		out = append(out, j.ring[(j.start+i)%len(j.ring)])
	}
	return out
}

// --- persistence -----------------------------------------------------------

// journalFile is the append-only file behind a persistent journal.
//
// Layout, one JSON object per line:
//
//	{"v":1,"epoch":"<hex>"}            first line
//	{"seq":1,"op":"add",...}           events, consecutive seq
//	{"closed":true}                    written by a clean Close, then cut off at the next start
type journalFile struct {
	path          string
	f             *os.File
	size          int64
	compactedSize int64
	broken        bool // a write failed: stop writing, the next start begins a new epoch
	closed        bool
	notify        chan struct{} // buffered(1): wakes flushLoop on demand
	stop          chan struct{}
	done          chan struct{}
	warnf         func(format string, args ...any)
	encodeBuf     bytes.Buffer // owned exclusively by flush()
}

type journalLine struct {
	V      int    `json:"v,omitempty"`
	Epoch  string `json:"epoch,omitempty"`
	Closed bool   `json:"closed,omitempty"`
	Event
}

type journalLoad struct {
	epoch    string
	events   []Event
	endOff   int64 // end of the last header/event line
	clean    bool  // the last line is the closed marker
	fileSize int64
}

// parseJournal reads a journal file. An error means it is damaged: bad
// header, a line in the middle that does not parse, or sequence numbers that
// are not consecutive. A torn last line (a crash while writing) is cut off.
func parseJournal(r io.Reader, ring int) (journalLoad, error) {
	var res journalLoad
	br := bufio.NewReaderSize(r, 256<<10)
	var off int64
	first := true
	lastClosed := false
	for {
		line, err := br.ReadBytes('\n')
		if err != nil {
			if errors.Is(err, io.EOF) {
				// bytes without a newline are a write that never finished
				res.fileSize = off + int64(len(line))
				break
			}
			return res, fmt.Errorf("reading change journal: %w", err)
		}
		off += int64(len(line))
		res.fileSize = off
		var l journalLine
		if err := json.Unmarshal(bytes.TrimSpace(line), &l); err != nil {
			return res, fmt.Errorf("bad line in change journal: %w", err)
		}
		switch {
		case first:
			if l.V != formatVersion || len(l.Epoch) != 32 {
				return res, errors.New("change journal has no valid header")
			}
			res.epoch = l.Epoch
			first = false
			res.endOff = off
			lastClosed = false
		case l.Closed:
			lastClosed = true
		case l.Seq > 0 && (l.Op == OpAdd || l.Op == OpChange || l.Op == OpRemove || l.Op == OpRename):
			if n := len(res.events); n > 0 && l.Seq != res.events[n-1].Seq+1 {
				return res, errors.New("change journal has a gap in its sequence")
			}
			res.events = append(res.events, l.Event)
			if len(res.events) > ring*2 {
				res.events = append([]Event(nil), res.events[len(res.events)-ring:]...)
			}
			res.endOff = off
			lastClosed = false
		default:
			return res, errors.New("unknown line in change journal")
		}
	}
	if first {
		return res, errors.New("change journal is empty")
	}
	if len(res.events) > ring {
		res.events = res.events[len(res.events)-ring:]
	}
	res.clean = lastClosed && res.fileSize == off
	return res, nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("opening directory for sync: %w", err)
	}
	syncErr := d.Sync()
	closeErr := d.Close()
	if syncErr != nil && !errors.Is(syncErr, syscall.EINVAL) && !errors.Is(syncErr, syscall.ENOTSUP) {
		return fmt.Errorf("syncing directory: %w", syncErr)
	}
	return closeErr
}

func lockFile(f *os.File) error {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return ErrLocked
		}
		return fmt.Errorf("locking change journal: %w", err)
	}
	return nil
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// rewriteJournal atomically replaces the file at path with a header and the
// given events, and returns it open for appending and locked.
func rewriteJournal(path, epoch string, events []Event) (*os.File, int64, error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return nil, 0, fmt.Errorf("creating change journal: %w", err)
	}
	tmpName := tmp.Name()
	fail := func(err error) (*os.File, int64, error) {
		_ = tmp.Close()        // best-effort cleanup on write error
		_ = os.Remove(tmpName) // best-effort cleanup on write error
		return nil, 0, err
	}
	bw := bufio.NewWriterSize(tmp, 64<<10)
	cw := &countWriter{w: bw}
	enc := json.NewEncoder(cw)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(journalLine{V: formatVersion, Epoch: epoch}); err != nil {
		return fail(fmt.Errorf("writing change journal: %w", err))
	}
	for i := range events {
		if err := enc.Encode(&events[i]); err != nil {
			return fail(fmt.Errorf("writing change journal: %w", err))
		}
	}
	if err := bw.Flush(); err != nil {
		return fail(fmt.Errorf("writing change journal: %w", err))
	}
	if err := tmp.Chmod(0600); err != nil {
		return fail(fmt.Errorf("setting change journal mode: %w", err))
	}
	if err := tmp.Sync(); err != nil {
		return fail(fmt.Errorf("syncing change journal: %w", err))
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName) // best-effort cleanup on close error
		return nil, 0, fmt.Errorf("closing change journal: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName) // best-effort cleanup on rename error
		return nil, 0, fmt.Errorf("replacing change journal: %w", err)
	}
	if err := syncDir(dir); err != nil {
		return nil, 0, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0600)
	if err != nil {
		return nil, 0, fmt.Errorf("reopening change journal: %w", err)
	}
	if err := lockFile(f); err != nil {
		_ = f.Close() // releasing reopened handle after lock failure
		return nil, 0, err
	}
	return f, cw.n, nil
}

// OpenJournalFile makes j persistent in the file at path (created with its
// folder if needed). A file that is missing, damaged or was not closed cleanly
// (the process died, so events the clients saw may not have been written)
// starts a new journal with a new epoch; otherwise the events and the epoch
// are loaded. Call it before the first event is recorded.
func (j *Log) OpenJournalFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("creating change journal folder: %w", err)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return fmt.Errorf("opening change journal: %w", err)
	}
	if err := lockFile(f); err != nil {
		_ = f.Close() // releasing handle after lock failure
		return err
	}
	st, statErr := f.Stat()
	if statErr != nil {
		_ = f.Close() // releasing handle after stat failure
		return fmt.Errorf("checking change journal: %w", statErr)
	}
	loaded, parseErr := parseJournal(io.NewSectionReader(f, 0, st.Size()), j.opts.RingSize)

	var (
		epoch   string
		events  []Event
		size    int64
		compact int64
	)
	switch {
	case parseErr != nil || !loaded.clean:
		switch {
		case parseErr != nil && st.Size() > 0:
			j.warnf("change journal %s is damaged (%v): starting a new one", path, parseErr)
		case parseErr == nil:
			j.warnf("change journal %s was not closed cleanly: starting a new epoch so clients re-list", path)
		}
		epoch = newEpoch()
		nf, n, err := rewriteJournal(path, epoch, nil)
		_ = f.Close() // replaced by reopened file handle
		if err != nil {
			return err
		}
		f, size = nf, n
		compact = n
	case loaded.fileSize > j.opts.MaxFileBytes:
		epoch, events = loaded.epoch, loaded.events
		j.debugf("Compacting change journal %s on open (size=%d, events=%d)", path, loaded.fileSize, len(events))
		nf, n, err := rewriteJournal(path, epoch, events)
		_ = f.Close() // replaced by compacted file handle
		if err != nil {
			return err
		}
		f, size = nf, n
		compact = n
	default:
		// Cut the closed marker: if the process dies before the next Close,
		// the file must not look as if it ended cleanly.
		epoch, events = loaded.epoch, loaded.events
		if err := f.Truncate(loaded.endOff); err != nil {
			_ = f.Close() // releasing handle after truncate failure
			return fmt.Errorf("truncating change journal: %w", err)
		}
		size, compact = loaded.endOff, loaded.endOff
	}

	jf := &journalFile{path: path, f: f, size: size, compactedSize: compact,
		notify: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}), warnf: j.warnf}
	j.mu.Lock()
	j.epoch = epoch
	j.ring, j.start = events, 0
	j.seq = 0
	if n := len(events); n > 0 {
		j.seq = events[n-1].Seq
	}
	j.pending = nil
	j.pendingSwap = nil
	j.file = jf
	seq := j.seq
	j.mu.Unlock()
	j.debugf("Opened change journal %s (epoch=%s, events=%d, seq=%d)", path, epoch, len(events), seq)
	go j.flushLoop(jf)
	return nil
}

func (j *Log) flushLoop(jf *journalFile) {
	defer close(jf.done)
	timer := time.NewTimer(j.opts.FlushInterval)
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	defer timer.Stop()
	for {
		select {
		case <-jf.notify:
			timer.Reset(j.opts.FlushInterval)
			select {
			case <-timer.C:
				j.flush(jf)
			case <-jf.stop:
				return
			}
		case <-jf.stop:
			return
		}
	}
}

// flush encodes and appends queued events to the file and fsyncs it; when the
// file has outgrown its cap it is rewritten with just the ring instead. Only
// the writer goroutine (and Close, once it has stopped) calls it.
func (j *Log) flush(jf *journalFile) {
	j.mu.Lock()
	if len(j.pending) == 0 || jf.broken {
		j.mu.Unlock()
		return
	}
	batch := j.pending
	j.pending = j.pendingSwap[:0]
	j.pendingSwap = nil
	limit := max(j.opts.MaxFileBytes, 2*jf.compactedSize)
	curSize := jf.size
	epoch := j.epoch
	j.mu.Unlock()

	// Encode outside j.mu so Append never blocks on JSON marshaling.
	jf.encodeBuf.Reset()
	enc := json.NewEncoder(&jf.encodeBuf)
	enc.SetEscapeHTML(false)
	for i := range batch {
		_ = enc.Encode(&batch[i])
	}
	encodedLen := int64(jf.encodeBuf.Len())
	compact := curSize+encodedLen > limit

	var snap []Event
	j.mu.Lock()
	if j.pendingSwap == nil {
		clear(batch)
		j.pendingSwap = batch[:0]
	}
	if compact {
		snap = j.snapshotLocked()
	}
	j.mu.Unlock()

	if compact {
		nf, n, err := rewriteJournal(jf.path, epoch, snap)
		if err != nil {
			j.mu.Lock()
			jf.broken = true
			j.mu.Unlock()
			jf.warnFail(err)
			return
		}
		_ = jf.f.Close() // replaced by newly compacted handle
		j.mu.Lock()
		jf.f, jf.size, jf.compactedSize = nf, n, n
		j.mu.Unlock()
		return
	}
	if _, err := jf.f.Write(jf.encodeBuf.Bytes()); err != nil {
		j.mu.Lock()
		jf.broken = true
		j.mu.Unlock()
		jf.warnFail(err)
		return
	}
	if err := jf.f.Sync(); err != nil {
		j.mu.Lock()
		jf.broken = true
		j.mu.Unlock()
		jf.warnFail(err)
		return
	}
	j.mu.Lock()
	jf.size += encodedLen
	j.mu.Unlock()
}

func (jf *journalFile) warnFail(err error) {
	if jf.warnf != nil {
		jf.warnf("change journal stopped writing (%v); the next start begins a new epoch", err)
		return
	}
	log.Printf("Warning: change journal stopped writing (%v); the next start begins a new epoch", err)
}

// Close writes what is queued and the closed marker, and closes the file. The
// journal keeps working in memory afterwards. A memory-only journal ignores it.
func (j *Log) Close() error {
	j.mu.Lock()
	jf := j.file
	if jf == nil || jf.closed {
		j.mu.Unlock()
		return nil
	}
	jf.closed = true
	j.mu.Unlock()

	close(jf.stop)
	<-jf.done
	j.flush(jf)
	j.mu.Lock()
	j.pending = nil
	broken := jf.broken
	j.mu.Unlock()
	var err error
	if !broken {
		if _, werr := jf.f.Write(encodeLine(journalLine{Closed: true})); werr != nil {
			err = fmt.Errorf("closing change journal: %w", werr)
		} else if serr := jf.f.Sync(); serr != nil {
			err = fmt.Errorf("syncing change journal: %w", serr)
		}
	}
	if cerr := jf.f.Close(); cerr != nil && err == nil {
		err = fmt.Errorf("closing change journal file: %w", cerr)
	}
	return err
}
