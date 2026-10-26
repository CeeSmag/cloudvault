package api

import (
	"bufio"
	"bytes"
	"container/list"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"syscall"
	"time"

	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
)

// Defaults of the persistent part of the idempotency store.
const (
	idemFlushInterval = 100 * time.Millisecond
	// idemMaxFileBytes is the size at which the file is rewritten with just the
	// live answers (it also compacts when larger than twice its last compacted
	// size, so a store full of big answers does not rewrite on every flush).
	idemMaxFileBytes = 16 << 20
	idemFileVersion  = 1
)

// idemFileRel is where the answers live, below the storage root. .cache is
// hidden from listings, left out of the storage totals and never journaled,
// like the change journal next to it.
var idemFileRel = filepath.Join(".cache", "idempotency", "answers.log")

// idemResponse is an answer kept for replay: status, the headers the handler
// set (ETag, Content-Type, ...) and the body.
type idemResponse struct {
	status int
	header http.Header
	body   []byte
}

type idemEntry struct {
	key         string
	fingerprint string
	created     time.Time     // when the answer was stored (ordering for eviction)
	done        chan struct{} // closed when the request finished
	resp        *idemResponse // nil while running, and after a failed run
	expires     time.Time
	el          *list.Element // position in the store's order list; nil while running
}

// idemStore keeps the answers of requests that carried an Idempotency-Key. The
// zero value is a working memory-only store; open makes it persistent.
//
// Finished answers live 24 hours, at most 20,000 of them and 64 MB of bodies;
// the oldest go first. Running requests are never persisted and never evicted.
type idemStore struct {
	mu    sync.Mutex
	m     map[string]*idemEntry
	order list.List // finished entries, oldest first
	bytes int64     // bytes of the bodies of the finished entries
	now   func() time.Time

	// Limits; zero means the default. Tests lower them.
	ttl        time.Duration
	maxEntries int
	maxBytes   int64

	file *idemFile // nil: memory only
}

type idemState int

const (
	idemStarted  idemState = iota // the caller runs the request
	idemRunning                   // another request with this key is running: wait on entry.done
	idemReplay                    // entry.resp holds the answer
	idemMismatch                  // the key was used for a different request
	idemFull                      // too many requests in flight to remember one more
)

func (st *idemStore) clock() time.Time {
	if st.now != nil {
		return st.now()
	}
	return time.Now()
}

func (st *idemStore) limitTTL() time.Duration {
	if st.ttl > 0 {
		return st.ttl
	}
	return idemTTL
}

func (st *idemStore) limitEntries() int {
	if st.maxEntries > 0 {
		return st.maxEntries
	}
	return idemMaxEntries
}

func (st *idemStore) limitBytes() int64 {
	if st.maxBytes > 0 {
		return st.maxBytes
	}
	return idemMaxBodyBytes
}

// begin looks the key up and, if it is new, registers it as running.
func (st *idemStore) begin(key, fingerprint string) (*idemEntry, idemState) {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := st.clock()
	if st.m == nil {
		st.m = make(map[string]*idemEntry)
	}
	if e, ok := st.m[key]; ok {
		if e.resp != nil && now.After(e.expires) {
			st.removeLocked(e)
		} else if e.fingerprint != fingerprint {
			return e, idemMismatch
		} else if e.resp != nil {
			return e, idemReplay
		} else {
			return e, idemRunning
		}
	}
	if len(st.m) >= st.limitEntries() {
		st.dropExpiredLocked(now)
		if len(st.m) >= st.limitEntries() && !st.evictOldestLocked() {
			return nil, idemFull // every entry is still running
		}
	}
	e := &idemEntry{key: key, fingerprint: fingerprint, created: now, done: make(chan struct{})}
	st.m[key] = e
	return e, idemStarted
}

// removeLocked forgets a finished or running entry.
func (st *idemStore) removeLocked(e *idemEntry) {
	if st.m[e.key] == e {
		delete(st.m, e.key)
	}
	if e.el != nil {
		st.order.Remove(e.el)
		e.el = nil
		if e.resp != nil {
			st.bytes -= int64(len(e.resp.body))
		}
	}
}

// dropExpiredLocked drops the answers past their time. They are ordered by the
// moment they were stored and all live equally long, so only the front can
// have expired.
func (st *idemStore) dropExpiredLocked(now time.Time) {
	for el := st.order.Front(); el != nil; el = st.order.Front() {
		e := el.Value.(*idemEntry)
		if !now.After(e.expires) {
			return
		}
		st.removeLocked(e)
	}
}

// evictOldestLocked drops the oldest finished answer; false if there is none.
func (st *idemStore) evictOldestLocked() bool {
	el := st.order.Front()
	if el == nil {
		return false
	}
	st.removeLocked(el.Value.(*idemEntry))
	return true
}

// finish ends a started request: resp is kept for replay, or (nil) the key is
// forgotten so a repeat runs the request again. Waiters are released either way.
func (st *idemStore) finish(key string, e *idemEntry, resp *idemResponse) {
	now := st.clock()
	st.mu.Lock()
	jf := st.file
	st.mu.Unlock()
	var line []byte
	if resp != nil && jf != nil {
		line = encodeIdemRecord(idemRecordOf(e, resp, now, st.limitTTL())) // before the lock: bodies can be 1 MB
	}
	st.mu.Lock()
	if resp != nil {
		e.resp = resp
		e.created = now
		e.expires = now.Add(st.limitTTL())
		if st.m[key] == e {
			e.el = st.order.PushBack(e)
			st.bytes += int64(len(resp.body))
			for st.bytes > st.limitBytes() || len(st.m) > st.limitEntries() {
				if front := st.order.Front(); front == nil || front.Value.(*idemEntry) == e {
					break // the answer just stored is never the one evicted
				}
				st.evictOldestLocked()
			}
			if jf != nil {
				jf.queue(line)
			}
		}
	} else if st.m[key] == e {
		delete(st.m, key)
	}
	st.mu.Unlock()
	close(e.done)
}

func (st *idemStore) size() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	return len(st.m)
}

// persistent reports whether answers are written to a file.
func (st *idemStore) persistent() bool {
	st.mu.Lock()
	jf := st.file
	st.mu.Unlock()
	return jf != nil && !jf.isBroken() // outside st.mu: flushing takes the file lock first, then st.mu
}

// --- persistence -----------------------------------------------------------

// idemRecord is one line of the file: a header line (V) or a stored answer.
//
//	{"v":1}                                   first line
//	{"k":"...","f":"...","c":ms,"x":ms,...}   one finished answer per line, the last line of a key wins
type idemRecord struct {
	V       int                 `json:"v,omitempty"`
	Key     string              `json:"k,omitempty"`
	FP      string              `json:"f,omitempty"`
	Created int64               `json:"c,omitempty"` // unix ms
	Expires int64               `json:"x,omitempty"` // unix ms
	Status  int                 `json:"s,omitempty"`
	Header  map[string][]string `json:"h,omitempty"`
	Body    []byte              `json:"b,omitempty"`
}

func idemRecordOf(e *idemEntry, resp *idemResponse, now time.Time, ttl time.Duration) idemRecord {
	return idemRecord{
		Key: e.key, FP: e.fingerprint, Created: now.UnixMilli(), Expires: now.Add(ttl).UnixMilli(),
		Status: resp.status, Header: resp.header, Body: resp.body,
	}
}

func encodeIdemRecord(r idemRecord) []byte {
	b, err := json.Marshal(r)
	if err != nil { // plain strings, numbers and bytes cannot fail
		return nil
	}
	return append(b, '\n')
}

// idemFile is the append-only file behind a persistent store. Appends are
// queued in memory and written, then fsynced, by a timer at most
// idemFlushInterval after the first one: an answer that was just given can be
// missing after a crash in that window, which shows up as the request running
// a second time (and failing the way a repeat does: destination_exists,
// not_found).
type idemFile struct {
	st   *idemStore
	path string
	lock *os.File // flock on a sibling file, held while the store is open

	fmu           sync.Mutex // serialises writing, compaction and closing
	f             *os.File
	size          int64
	compactedSize int64
	broken        bool // a write failed: stop writing, the next start reads what was synced
	closed        bool

	qmu       sync.Mutex // guards pending, scheduled and timer
	pending   []byte
	scheduled bool
	timer     *time.Timer
}

func (jf *idemFile) isBroken() bool {
	jf.fmu.Lock()
	defer jf.fmu.Unlock()
	return jf.broken || jf.closed
}

func (jf *idemFile) queue(line []byte) {
	if line == nil {
		return
	}
	jf.qmu.Lock()
	defer jf.qmu.Unlock()
	jf.pending = append(jf.pending, line...)
	if !jf.scheduled {
		jf.scheduled = true
		jf.timer = time.AfterFunc(idemFlushInterval, jf.flush)
	}
}

// flush writes what is queued and syncs it; when the file outgrew its cap it
// is rewritten with the live answers instead.
func (jf *idemFile) flush() {
	jf.fmu.Lock()
	defer jf.fmu.Unlock()
	jf.flushLocked()
}

func (jf *idemFile) flushLocked() {
	jf.qmu.Lock()
	buf := jf.pending
	jf.pending = nil
	jf.scheduled = false
	jf.qmu.Unlock()
	if len(buf) == 0 || jf.broken || jf.closed {
		return
	}
	limit := max(int64(idemMaxFileBytes), 2*jf.compactedSize)
	if jf.size+int64(len(buf)) > limit {
		// The snapshot is taken after buf left the queue, so it holds every
		// answer buf held; later ones stay queued for the new file.
		if err := jf.compactLocked(); err != nil {
			jf.fail(err)
		}
		return
	}
	if _, err := jf.f.Write(buf); err != nil {
		jf.fail(fmt.Errorf("writing idempotency answers: %w", err))
		return
	}
	if err := jf.f.Sync(); err != nil {
		jf.fail(fmt.Errorf("syncing idempotency answers: %w", err))
		return
	}
	jf.size += int64(len(buf))
}

func (jf *idemFile) fail(err error) {
	jf.broken = true
	diag.LogWarn("SYSTEM", "Idempotency answers stopped being saved (%v); repeats after a restart may run again", err)
}

// compactLocked rewrites the file with the live answers and reopens it.
func (jf *idemFile) compactLocked() error {
	recs := jf.st.snapshot()
	nf, n, err := writeIdemFile(jf.path, recs)
	if err != nil {
		return err
	}
	_ = jf.f.Close()
	jf.f, jf.size, jf.compactedSize = nf, n, n
	return nil
}

// snapshot returns the live (finished, unexpired) answers, oldest first.
func (st *idemStore) snapshot() []idemRecord {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := st.clock()
	recs := make([]idemRecord, 0, st.order.Len())
	for el := st.order.Front(); el != nil; el = el.Next() {
		e := el.Value.(*idemEntry)
		if now.After(e.expires) {
			continue
		}
		recs = append(recs, idemRecord{
			Key: e.key, FP: e.fingerprint, Created: e.created.UnixMilli(), Expires: e.expires.UnixMilli(),
			Status: e.resp.status, Header: e.resp.header, Body: e.resp.body,
		})
	}
	return recs
}

// writeIdemFile atomically replaces the file at path with a header and recs,
// and returns it open for appending.
func writeIdemFile(path string, recs []idemRecord) (*os.File, int64, error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return nil, 0, fmt.Errorf("creating idempotency answers: %w", err)
	}
	tmpName := tmp.Name()
	fail := func(err error) (*os.File, int64, error) {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return nil, 0, err
	}
	var size int64
	bw := bufio.NewWriterSize(tmp, 256<<10)
	write := func(b []byte) error {
		n, err := bw.Write(b)
		size += int64(n)
		return err
	}
	if err := write(encodeIdemRecord(idemRecord{V: idemFileVersion})); err != nil {
		return fail(fmt.Errorf("writing idempotency answers: %w", err))
	}
	for _, r := range recs {
		if err := write(encodeIdemRecord(r)); err != nil {
			return fail(fmt.Errorf("writing idempotency answers: %w", err))
		}
	}
	if err := bw.Flush(); err != nil {
		return fail(fmt.Errorf("writing idempotency answers: %w", err))
	}
	if err := tmp.Chmod(0600); err != nil {
		return fail(fmt.Errorf("setting idempotency answers mode: %w", err))
	}
	if err := tmp.Sync(); err != nil {
		return fail(fmt.Errorf("syncing idempotency answers: %w", err))
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return nil, 0, fmt.Errorf("closing idempotency answers: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return nil, 0, fmt.Errorf("replacing idempotency answers: %w", err)
	}
	if err := storage.SyncDir(dir); err != nil {
		return nil, 0, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0600)
	if err != nil {
		return nil, 0, fmt.Errorf("reopening idempotency answers: %w", err)
	}
	return f, size, nil
}

// parseIdemFile reads a file written by writeIdemFile and appended to since.
// An error means it is damaged: a bad header or a complete line that does not
// parse. Bytes after the last newline are a write that never finished (a
// crash) and are ignored; torn says there were such bytes.
func parseIdemFile(r io.Reader) (recs []idemRecord, torn bool, err error) {
	br := bufio.NewReaderSize(r, 256<<10)
	first := true
	for {
		line, rerr := br.ReadBytes('\n')
		if rerr != nil {
			if !errors.Is(rerr, io.EOF) {
				return nil, false, fmt.Errorf("reading idempotency answers: %w", rerr)
			}
			return recs, len(line) > 0, nil
		}
		var rec idemRecord
		if err := json.Unmarshal(bytes.TrimSpace(line), &rec); err != nil {
			return nil, false, fmt.Errorf("bad line in idempotency answers: %w", err)
		}
		if first {
			if rec.V != idemFileVersion {
				return nil, false, errors.New("idempotency answers have no valid header")
			}
			first = false
			continue
		}
		if rec.Key == "" || rec.FP == "" || rec.Status < 100 || rec.Status > 599 {
			return nil, false, errors.New("unknown line in idempotency answers")
		}
		recs = append(recs, rec)
	}
}

// open makes the store persistent in the file at path (created with its
// folder). Answers still alive are loaded; a missing file starts empty, a
// damaged one starts empty with a warning. Call it before the store is used.
func (st *idemStore) open(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("creating idempotency folder: %w", err)
	}
	lock, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return fmt.Errorf("opening idempotency lock: %w", err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lock.Close()
		return fmt.Errorf("locking idempotency answers: %w", err)
	}

	var recs []idemRecord
	if f, err := os.Open(path); err == nil {
		parsed, torn, perr := parseIdemFile(f)
		_ = f.Close()
		switch {
		case perr != nil:
			diag.LogWarn("SYSTEM", "Idempotency answers %s are damaged (%v): starting empty", filepath.Base(path), perr)
		default:
			recs = parsed
			if torn {
				diag.LogInfo("SYSTEM", "Idempotency answers ended in an unfinished write: cut it off")
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		_ = lock.Close()
		return fmt.Errorf("opening idempotency answers: %w", err)
	}

	st.mu.Lock()
	now := st.clock()
	if st.m == nil {
		st.m = make(map[string]*idemEntry)
	}
	// The last record of a key wins; then the oldest first, so the caps below
	// drop the oldest.
	latest := make(map[string]idemRecord, len(recs))
	for _, r := range recs {
		latest[r.Key] = r
	}
	live := make([]idemRecord, 0, len(latest))
	for _, r := range latest {
		if now.UnixMilli() <= r.Expires {
			live = append(live, r)
		}
	}
	sort.Slice(live, func(i, j int) bool { return live[i].Created < live[j].Created })
	var total int64
	for _, r := range live {
		total += int64(len(r.Body))
	}
	for len(live) > 0 && (len(live) > st.limitEntries() || total > st.limitBytes()) {
		total -= int64(len(live[0].Body))
		live = live[1:]
	}
	for _, r := range live {
		e := &idemEntry{
			key: r.Key, fingerprint: r.FP, created: time.UnixMilli(r.Created),
			expires: time.UnixMilli(r.Expires), done: make(chan struct{}),
			resp: &idemResponse{status: r.Status, header: http.Header(r.Header), body: r.Body},
		}
		if e.resp.header == nil {
			e.resp.header = http.Header{}
		}
		close(e.done)
		e.el = st.order.PushBack(e)
		st.bytes += int64(len(r.Body))
		st.m[r.Key] = e
	}
	st.mu.Unlock()

	// Always rewritten: this drops expired and replaced records and a torn tail.
	f, size, err := writeIdemFile(path, live)
	if err != nil {
		_ = lock.Close()
		return err
	}
	jf := &idemFile{st: st, path: path, lock: lock, f: f, size: size, compactedSize: size}
	st.mu.Lock()
	st.file = jf
	st.mu.Unlock()
	return nil
}

// close writes what is queued and closes the file. The store keeps working in
// memory afterwards. A memory-only store ignores it.
func (st *idemStore) close() error {
	st.mu.Lock()
	jf := st.file
	st.mu.Unlock()
	if jf == nil {
		return nil
	}
	jf.qmu.Lock()
	if jf.timer != nil {
		jf.timer.Stop()
	}
	jf.qmu.Unlock()
	jf.fmu.Lock()
	defer jf.fmu.Unlock()
	if jf.closed {
		return nil
	}
	jf.flushLocked()
	jf.closed = true
	var err error
	if cerr := jf.f.Close(); cerr != nil {
		err = fmt.Errorf("closing idempotency answers: %w", cerr)
	}
	_ = jf.lock.Close() // releases the flock
	return err
}

// OpenIdempotency makes the answers of requests with an Idempotency-Key
// survive a restart: they are kept in <storage>/.cache/idempotency/. Without
// the file the store still works, in memory only, and /api/ping does not
// announce "idempotency-persistent".
func (s *Server) OpenIdempotency() error {
	return s.idem.open(filepath.Join(s.storage.RootDir(), idemFileRel))
}

// CloseIdempotency saves the answers still queued. Call it after the HTTP
// server stopped taking requests.
func (s *Server) CloseIdempotency() error { return s.idem.close() }
