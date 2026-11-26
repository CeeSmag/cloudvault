// Package idempotency stores and replays responses keyed by an Idempotency-Key
// header, with optional durable append-only log persistence and compaction.
package idempotency

import (
	"container/list"
	"net/http"
	"sync"
	"time"
)

const (
	// MaxKeyLen is the maximum allowed length of an Idempotency-Key header.
	MaxKeyLen = 128
	// DefaultTTL is how long completed answers remain replayable.
	DefaultTTL = 24 * time.Hour
	// DefaultMaxEntries bounds the number of entries held in memory and on disk.
	DefaultMaxEntries = 20000
	// DefaultMaxBodyBytes bounds the total stored response body bytes.
	DefaultMaxBodyBytes = 64 << 20
	// MaxStoredBody is the largest single response body persisted for replay.
	MaxStoredBody = 1 << 20
)

// ValidKey accepts visible ASCII (no space, no control characters), 1 to 128 bytes.
func ValidKey(key string) bool {
	if key == "" || len(key) > MaxKeyLen {
		return false
	}
	for i := range len(key) {
		if key[i] < 0x21 || key[i] > 0x7e {
			return false
		}
	}
	return true
}

// Response is a captured HTTP answer kept for replay.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// Entry represents an in-flight or completed idempotent execution.
type Entry struct {
	key         string
	fingerprint string
	created     time.Time
	done        chan struct{}
	resp        *Response
	expires     time.Time
	el          *list.Element
}

// Done returns a channel closed when the in-flight execution finishes.
func (e *Entry) Done() <-chan struct{} { return e.done }

// Response returns the completed response when StateReplay was returned.
func (e *Entry) Response() *Response { return e.resp }

// State reports the lookup/registration outcome of Store.Begin.
type State int

const (
	StateStarted  State = iota // caller owns execution and must call Finish
	StateRunning               // another request with this key is running; wait on Entry.Done()
	StateReplay                // Entry.Response() holds the stored answer
	StateMismatch              // key was already used with a different fingerprint
	StateFull                  // every slot is occupied by an in-flight request
)

// Options configures a Store constructed with NewStore. Zero values use defaults.
type Options struct {
	TTL        time.Duration
	MaxEntries int
	MaxBytes   int64
	Now        func() time.Time
	SyncDir    func(string) error
	LogInfo    func(format string, args ...any)
	LogWarn    func(format string, args ...any)
	LogDebug   func(format string, args ...any)
}

// Store keeps idempotent request answers bounded by TTL, entry count, and body
// bytes. Its zero value is a working memory-only store; Open enables persistence.
type Store struct {
	mu    sync.Mutex
	m     map[string]*Entry
	order list.List // finished entries, oldest first
	bytes int64

	ttl        time.Duration
	maxEntries int
	maxBytes   int64
	now        func() time.Time
	syncDirFn  func(string) error
	logInfo    func(format string, args ...any)
	logWarn    func(format string, args ...any)
	logDebug   func(format string, args ...any)

	file *fileLog // nil while memory-only
}

// NewStore creates a Store configured by opts.
func NewStore(opts Options) *Store {
	return &Store{
		ttl:        opts.TTL,
		maxEntries: opts.MaxEntries,
		maxBytes:   opts.MaxBytes,
		now:        opts.Now,
		syncDirFn:  opts.SyncDir,
		logInfo:    opts.LogInfo,
		logWarn:    opts.LogWarn,
		logDebug:   opts.LogDebug,
	}
}

func (st *Store) clock() time.Time {
	if st.now != nil {
		return st.now()
	}
	return time.Now()
}

func (st *Store) limitTTL() time.Duration {
	if st.ttl > 0 {
		return st.ttl
	}
	return DefaultTTL
}

func (st *Store) limitEntries() int {
	if st.maxEntries > 0 {
		return st.maxEntries
	}
	return DefaultMaxEntries
}

func (st *Store) limitBytes() int64 {
	if st.maxBytes > 0 {
		return st.maxBytes
	}
	return DefaultMaxBodyBytes
}

func (st *Store) emitInfo(format string, args ...any) {
	if st.logInfo != nil {
		st.logInfo(format, args...)
	}
}

func (st *Store) emitWarn(format string, args ...any) {
	if st.logWarn != nil {
		st.logWarn(format, args...)
	}
}

func (st *Store) emitDebug(format string, args ...any) {
	if st.logDebug != nil {
		st.logDebug(format, args...)
	}
}

// Begin looks up key and registers it as in-flight when absent or expired.
func (st *Store) Begin(key, fingerprint string) (*Entry, State) {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := st.clock()
	if st.m == nil {
		st.m = make(map[string]*Entry)
	}
	if e, ok := st.m[key]; ok {
		if e.resp != nil && now.After(e.expires) {
			st.removeLocked(e)
		} else if e.fingerprint != fingerprint {
			st.emitDebug("Idempotency fingerprint mismatch (key_len=%d)", len(key))
			return e, StateMismatch
		} else if e.resp != nil {
			st.emitDebug("Idempotency replay hit (key_len=%d, status=%d)", len(key), e.resp.Status)
			return e, StateReplay
		} else {
			st.emitDebug("Idempotency request already in flight (key_len=%d)", len(key))
			return e, StateRunning
		}
	}
	if len(st.m) >= st.limitEntries() {
		st.dropExpiredLocked(now)
		if len(st.m) >= st.limitEntries() {
			if !st.evictOldestLocked() {
				st.emitDebug("Idempotency store full (%d in-flight entries)", len(st.m))
				return nil, StateFull
			}
			st.emitDebug("Idempotency store evicted oldest entry (limit=%d)", st.limitEntries())
		}
	}
	e := &Entry{key: key, fingerprint: fingerprint, created: now, done: make(chan struct{})}
	st.m[key] = e
	return e, StateStarted
}

func (st *Store) removeLocked(e *Entry) {
	if st.m[e.key] == e {
		delete(st.m, e.key)
	}
	if e.el != nil {
		st.order.Remove(e.el)
		e.el = nil
		if e.resp != nil {
			st.bytes -= int64(len(e.resp.Body))
		}
	}
}

func (st *Store) dropExpiredLocked(now time.Time) {
	for el := st.order.Front(); el != nil; el = st.order.Front() {
		e := el.Value.(*Entry)
		if !now.After(e.expires) {
			return
		}
		st.removeLocked(e)
	}
}

func (st *Store) evictOldestLocked() bool {
	el := st.order.Front()
	if el == nil {
		return false
	}
	st.removeLocked(el.Value.(*Entry))
	return true
}

// Finish completes a started entry: resp is stored for replay, or nil forgets
// the key so retries run again. Waiters on e.Done() are released either way.
func (st *Store) Finish(key string, e *Entry, resp *Response) {
	now := st.clock()
	st.mu.Lock()
	jf := st.file
	st.mu.Unlock()
	var line []byte
	if resp != nil && jf != nil {
		line = encodeRecord(recordOf(e, resp, now, st.limitTTL()))
	}
	st.mu.Lock()
	if resp != nil {
		e.resp = resp
		e.created = now
		e.expires = now.Add(st.limitTTL())
		if st.m[key] == e {
			e.el = st.order.PushBack(e)
			st.bytes += int64(len(resp.Body))
			for st.bytes > st.limitBytes() || len(st.m) > st.limitEntries() {
				if front := st.order.Front(); front == nil || front.Value.(*Entry) == e {
					break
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

// Size reports the total number of tracked (in-flight + finished) keys.
func (st *Store) Size() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	return len(st.m)
}

// Persistent reports whether completed answers are currently persisted to disk.
func (st *Store) Persistent() bool {
	st.mu.Lock()
	jf := st.file
	st.mu.Unlock()
	return jf != nil && !jf.isBroken()
}
