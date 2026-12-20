package idempotency

import (
	"bufio"
	"bytes"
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
)

const (
	flushInterval = 100 * time.Millisecond
	maxFileBytes  = 16 << 20
	fileVersion   = 1
)

type record struct {
	V       int                 `json:"v,omitempty"`
	Key     string              `json:"k,omitempty"`
	FP      string              `json:"f,omitempty"`
	Created int64               `json:"c,omitempty"` // unix ms
	Expires int64               `json:"x,omitempty"` // unix ms
	Status  int                 `json:"s,omitempty"`
	Header  map[string][]string `json:"h,omitempty"`
	Body    []byte              `json:"b,omitempty"`
}

func recordOf(e *Entry, resp *Response, now time.Time, ttl time.Duration) record {
	return record{
		Key: e.key, FP: e.fingerprint, Created: now.UnixMilli(), Expires: now.Add(ttl).UnixMilli(),
		Status: resp.Status, Header: resp.Header, Body: resp.Body,
	}
}

func encodeRecord(r record) []byte {
	b, err := json.Marshal(r)
	if err != nil {
		return nil
	}
	return append(b, '\n')
}

type fileLog struct {
	st   *Store
	path string
	lock *os.File

	fmu           sync.Mutex
	f             *os.File
	size          int64
	compactedSize int64
	broken        bool
	closed        bool

	qmu       sync.Mutex
	qClosed   bool
	pending   []byte
	scheduled bool
	timer     *time.Timer
}

func (jf *fileLog) isBroken() bool {
	jf.fmu.Lock()
	defer jf.fmu.Unlock()
	return jf.broken || jf.closed
}

func (jf *fileLog) queue(line []byte) {
	if line == nil {
		return
	}
	jf.qmu.Lock()
	defer jf.qmu.Unlock()
	if jf.qClosed {
		return
	}
	jf.pending = append(jf.pending, line...)
	if !jf.scheduled {
		jf.scheduled = true
		jf.timer = time.AfterFunc(flushInterval, jf.flush)
	}
}

func (jf *fileLog) flush() {
	jf.fmu.Lock()
	defer jf.fmu.Unlock()
	jf.flushLocked()
}

func (jf *fileLog) flushLocked() {
	jf.qmu.Lock()
	buf := jf.pending
	jf.pending = nil
	jf.scheduled = false
	jf.qmu.Unlock()
	if len(buf) == 0 || jf.broken || jf.closed {
		return
	}
	limit := max(int64(maxFileBytes), 2*jf.compactedSize)
	if jf.size+int64(len(buf)) > limit {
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

func (jf *fileLog) fail(err error) {
	jf.broken = true
	jf.st.emitWarn("Idempotency answers stopped being saved (%v); repeats after a restart may run again", err)
}

func (jf *fileLog) compactLocked() error {
	recs := jf.st.snapshot()
	nf, n, err := writeFile(jf.path, recs, jf.st.syncDir)
	if err != nil {
		return err
	}
	_ = jf.f.Close() // old file replaced by atomic rename
	jf.f, jf.size, jf.compactedSize = nf, n, n
	jf.st.emitDebug("Compacted idempotency log (%d live entries, %d bytes)", len(recs), n)
	return nil
}

func (st *Store) snapshot() []record {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := st.clock()
	recs := make([]record, 0, st.order.Len())
	for el := st.order.Front(); el != nil; el = el.Next() {
		e := el.Value.(*Entry)
		if now.After(e.expires) {
			continue
		}
		recs = append(recs, record{
			Key: e.key, FP: e.fingerprint, Created: e.created.UnixMilli(), Expires: e.expires.UnixMilli(),
			Status: e.resp.Status, Header: e.resp.Header, Body: e.resp.Body,
		})
	}
	return recs
}

func (st *Store) syncDir(dir string) error {
	if st.syncDirFn != nil {
		return st.syncDirFn(dir)
	}
	f, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("opening directory for sync: %w", err)
	}
	err = f.Sync()
	_ = f.Close() // read-only directory fd
	if err != nil {
		return fmt.Errorf("syncing directory: %w", err)
	}
	return nil
}

func writeFile(path string, recs []record, syncDir func(string) error) (*os.File, int64, error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return nil, 0, fmt.Errorf("creating idempotency answers: %w", err)
	}
	tmpName := tmp.Name()
	fail := func(err error) (*os.File, int64, error) {
		_ = tmp.Close()        // best effort cleanup on failure
		_ = os.Remove(tmpName) // best effort cleanup on failure
		return nil, 0, err
	}
	var size int64
	bw := bufio.NewWriterSize(tmp, 256<<10)
	write := func(b []byte) error {
		n, err := bw.Write(b)
		size += int64(n)
		return err
	}
	if err := write(encodeRecord(record{V: fileVersion})); err != nil {
		return fail(fmt.Errorf("writing idempotency answers: %w", err))
	}
	for _, r := range recs {
		if err := write(encodeRecord(r)); err != nil {
			return fail(fmt.Errorf("writing idempotency answers: %w", err))
		}
	}
	if err := bw.Flush(); err != nil {
		return fail(fmt.Errorf("writing idempotency answers: %w", err))
	}
	if err := tmp.Chmod(0o600); err != nil {
		return fail(fmt.Errorf("setting idempotency answers mode: %w", err))
	}
	if err := tmp.Sync(); err != nil {
		return fail(fmt.Errorf("syncing idempotency answers: %w", err))
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName) // best effort cleanup on failure
		return nil, 0, fmt.Errorf("closing idempotency answers: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName) // best effort cleanup on failure
		return nil, 0, fmt.Errorf("replacing idempotency answers: %w", err)
	}
	if err := syncDir(dir); err != nil {
		return nil, 0, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return nil, 0, fmt.Errorf("reopening idempotency answers: %w", err)
	}
	return f, size, nil
}

func parseFile(r io.Reader) (recs []record, torn bool, err error) {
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
		var rec record
		if err := json.Unmarshal(bytes.TrimSpace(line), &rec); err != nil {
			return nil, false, fmt.Errorf("bad line in idempotency answers: %w", err)
		}
		if first {
			if rec.V != fileVersion {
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

// Open enables durable persistence at path, loading live entries and compacting
// away expired, superseded, or torn records.
func (st *Store) Open(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating idempotency folder: %w", err)
	}
	lock, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("opening idempotency lock: %w", err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lock.Close() // best effort close after failed flock
		return fmt.Errorf("locking idempotency answers: %w", err)
	}

	recs, err := st.readExistingRecords(path)
	if err != nil {
		_ = lock.Close() // best effort close after read error
		return err
	}

	live := st.loadLiveRecords(recs)
	f, size, err := writeFile(path, live, st.syncDir)
	if err != nil {
		_ = lock.Close() // best effort close on rewrite failure
		return err
	}

	jf := &fileLog{st: st, path: path, lock: lock, f: f, size: size, compactedSize: size}
	st.mu.Lock()
	st.file = jf
	st.mu.Unlock()
	st.emitDebug("Opened idempotency store (%d live entries, %d bytes)", len(live), size)
	return nil
}

func (st *Store) readExistingRecords(path string) ([]record, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("opening idempotency answers: %w", err)
	}
	parsed, torn, perr := parseFile(f)
	_ = f.Close() // read-only file
	if perr != nil {
		st.emitWarn("Idempotency answers %s are damaged (%v): starting empty", filepath.Base(path), perr)
		return nil, nil
	}
	if torn {
		st.emitInfo("Idempotency answers ended in an unfinished write: cut it off")
	}
	return parsed, nil
}

func (st *Store) loadLiveRecords(recs []record) []record {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := st.clock()
	if st.m == nil {
		st.m = make(map[string]*Entry)
	}
	latest := make(map[string]record, len(recs))
	for _, r := range recs {
		latest[r.Key] = r
	}
	live := make([]record, 0, len(latest))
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
		hdr := http.Header(r.Header)
		if hdr == nil {
			hdr = http.Header{}
		}
		e := &Entry{
			key: r.Key, fingerprint: r.FP, created: time.UnixMilli(r.Created),
			expires: time.UnixMilli(r.Expires), done: make(chan struct{}),
			resp: &Response{Status: r.Status, Header: hdr, Body: r.Body},
		}
		close(e.done)
		e.el = st.order.PushBack(e)
		st.bytes += int64(len(r.Body))
		st.m[r.Key] = e
	}
	return live
}

// Close flushes queued records and closes the backing file and flock.
func (st *Store) Close() error {
	st.mu.Lock()
	jf := st.file
	st.mu.Unlock()
	if jf == nil {
		return nil
	}
	jf.qmu.Lock()
	jf.qClosed = true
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
