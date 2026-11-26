// Package logbuf provides separated in-memory ring buffers for normal
// operation logs (INFO/WARN/ERROR) and detailed debug trace logs (DEBUG), a
// concurrency-safe verbose-debug flag, and active media stream tracking. It has
// zero internal dependencies so inner and outer packages can share log and
// telemetry primitives without import cycles.
package logbuf

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Level classifies log severity.
type Level string

const (
	LevelDebug Level = "DEBUG"
	LevelInfo  Level = "INFO"
	LevelWarn  Level = "WARN"
	LevelError Level = "ERROR"
)

// Stream names for querying separated operation and debug log buffers.
const (
	StreamAll   = "all"
	StreamOps   = "ops"
	StreamDebug = "debug"
)

// Entry is one structured log record stored in a RingBuffer.
type Entry struct {
	ID         int64     `json:"id"`
	Timestamp  time.Time `json:"timestamp"`
	Level      Level     `json:"level"`
	Category   string    `json:"category"`
	Message    string    `json:"message"`
	Details    string    `json:"details,omitempty"`
	RequestID  string    `json:"request_id,omitempty"`
	StatusCode int       `json:"status_code,omitempty"`
	LatencyMs  int64     `json:"latency_ms,omitempty"`
	ClientIP   string    `json:"client_ip,omitempty"`
	Method     string    `json:"method,omitempty"`
	Path       string    `json:"path,omitempty"`
}

// IsError reports whether e has ERROR severity.
func (e Entry) IsError() bool { return e.Level == LevelError }

// IsWarn reports whether e has WARN severity.
func (e Entry) IsWarn() bool { return e.Level == LevelWarn }

// IsInfo reports whether e has INFO severity.
func (e Entry) IsInfo() bool { return e.Level == LevelInfo }

// IsDebug reports whether e has DEBUG severity.
func (e Entry) IsDebug() bool { return e.Level == LevelDebug }

const (
	defaultCapacity      = 1000
	defaultDebugCapacity = 2000
)

// RingBuffer stores the most recent capacity log entries safely across goroutines.
type RingBuffer struct {
	mu       sync.RWMutex
	entries  []Entry
	capacity int
	head     int
	count    int
	nextID   atomic.Int64
}

// NewRingBuffer creates a bounded RingBuffer with capacity (default 1000).
func NewRingBuffer(capacity int) *RingBuffer {
	if capacity <= 0 {
		capacity = defaultCapacity
	}
	return &RingBuffer{
		entries:  make([]Entry, capacity),
		capacity: capacity,
	}
}

// Add appends entry to the ring buffer, assigning a monotonic ID (if unset)
// and timestamp (if zero).
func (rb *RingBuffer) Add(entry Entry) {
	if entry.ID == 0 {
		entry.ID = rb.nextID.Add(1)
	}
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now()
	}

	rb.mu.Lock()
	rb.entries[rb.head] = entry
	rb.head = (rb.head + 1) % rb.capacity
	if rb.count < rb.capacity {
		rb.count++
	}
	rb.mu.Unlock()
}

// GetEntries returns up to limit entries (newest first) matching minLevel and category.
func (rb *RingBuffer) GetEntries(limit int, minLevel Level, category string) []Entry {
	rb.mu.RLock()
	defer rb.mu.RUnlock()

	if limit <= 0 || limit > rb.count {
		limit = rb.count
	}
	category = strings.ToUpper(strings.TrimSpace(category))
	minWeight := levelWeight(minLevel)

	results := make([]Entry, 0, limit)
	for i := 0; i < rb.count && len(results) < limit; i++ {
		idx := (rb.head - 1 - i + rb.capacity) % rb.capacity
		entry := rb.entries[idx]
		if levelWeight(entry.Level) < minWeight {
			continue
		}
		if category != "" && strings.ToUpper(entry.Category) != category {
			continue
		}
		results = append(results, entry)
	}
	return results
}

// GetErrors returns up to limit WARN and ERROR entries (newest first).
func (rb *RingBuffer) GetErrors(limit int) []Entry {
	return rb.GetEntries(limit, LevelWarn, "")
}

// Clear empties the ring buffer.
func (rb *RingBuffer) Clear() {
	rb.mu.Lock()
	rb.head = 0
	rb.count = 0
	rb.mu.Unlock()
}

// Count reports the number of entries currently stored.
func (rb *RingBuffer) Count() int {
	rb.mu.RLock()
	defer rb.mu.RUnlock()
	return rb.count
}

func levelWeight(lvl Level) int {
	switch lvl {
	case LevelDebug:
		return 1
	case LevelInfo:
		return 2
	case LevelWarn:
		return 3
	case LevelError:
		return 4
	default:
		return 0
	}
}

// Logger routes normal operation logs (INFO/WARN/ERROR and HTTP 4xx/5xx) to
// opsBuf and verbose debug traces (DEBUG and HTTP 2xx/3xx) to a separate
// debugBuf that is completely bypassed when verbose mode is off.
type Logger struct {
	buf      *RingBuffer // operation stream (never evicted by debug traces)
	debugBuf *RingBuffer // debug trace stream (active only when verbose is on)
	seq      atomic.Int64
	verbose  atomic.Bool
}

// NewLogger constructs a Logger backed by buf for normal operation logs (or a
// default RingBuffer if nil) and a dedicated debug RingBuffer.
func NewLogger(buf *RingBuffer) *Logger {
	if buf == nil {
		buf = NewRingBuffer(defaultCapacity)
	}
	return &Logger{
		buf:      buf,
		debugBuf: NewRingBuffer(defaultDebugCapacity),
	}
}

// Buffer returns the normal operation RingBuffer (INFO/WARN/ERROR).
func (l *Logger) Buffer() *RingBuffer { return l.buf }

// DebugBuffer returns the separate debug trace RingBuffer (DEBUG).
func (l *Logger) DebugBuffer() *RingBuffer { return l.debugBuf }

// SetVerbose enables or disables detailed debug logging.
func (l *Logger) SetVerbose(enabled bool) { l.verbose.Store(enabled) }

// IsVerbose reports whether detailed debug logging is enabled.
func (l *Logger) IsVerbose() bool { return l.verbose.Load() }

// Clear empties both the operation and debug ring buffers.
func (l *Logger) Clear() {
	l.buf.Clear()
	l.debugBuf.Clear()
}

func (l *Logger) addEntry(target *RingBuffer, entry Entry) {
	entry.ID = l.seq.Add(1)
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now()
	}
	target.Add(entry)
}

// Debug records a DEBUG entry into the debug buffer and prints it ONLY when
// verbose mode is active. When verbose mode is off, this returns immediately
// with zero formatting, zero allocations, and zero lock contention.
func (l *Logger) Debug(category, format string, args ...any) {
	if !l.verbose.Load() {
		return
	}
	msg := fmt.Sprintf(format, args...)
	l.addEntry(l.debugBuf, Entry{Level: LevelDebug, Category: category, Message: msg})
	log.Printf("[DEBUG][%s] %s", category, msg)
}

// Info records an INFO operation milestone and prints it to the service log.
func (l *Logger) Info(category, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	l.addEntry(l.buf, Entry{Level: LevelInfo, Category: category, Message: msg})
	log.Printf("[INFO][%s] %s", category, msg)
}

// Warn records a WARN entry in the operation buffer and prints it.
func (l *Logger) Warn(category, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	l.addEntry(l.buf, Entry{Level: LevelWarn, Category: category, Message: msg})
	log.Printf("[WARN][%s] %s", category, msg)
}

// Error records an ERROR entry with optional cause in the operation buffer and prints it.
func (l *Logger) Error(category string, err error, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	details := ""
	if err != nil {
		details = err.Error()
	}
	l.addEntry(l.buf, Entry{Level: LevelError, Category: category, Message: msg, Details: details})
	if details != "" {
		log.Printf("[ERROR][%s] %s (Cause: %s)", category, msg, details)
	} else {
		log.Printf("[ERROR][%s] %s", category, msg)
	}
}

// RecordHTTP records an HTTP request entry:
//   - 4xx/5xx responses always go to the operation buffer (and echo in verbose mode).
//   - 2xx/3xx responses are recorded ONLY in the debug buffer (and echoed) when
//     verbose mode is active, avoiding hot-path overhead during normal operation.
func (l *Logger) RecordHTTP(entry Entry) {
	verbose := l.verbose.Load()
	if entry.StatusCode >= 400 {
		if entry.Level == "" {
			if entry.StatusCode >= 500 {
				entry.Level = LevelError
			} else {
				entry.Level = LevelWarn
			}
		}
		l.addEntry(l.buf, entry)
		if verbose {
			log.Printf("[%s][%s] %s %s -> %d (%dms) [request_id=%s] [client=%s]",
				entry.Level, entry.Category, entry.Method, entry.Path,
				entry.StatusCode, entry.LatencyMs, entry.RequestID, entry.ClientIP)
		}
		return
	}
	if !verbose {
		return
	}
	entry.Level = LevelDebug
	l.addEntry(l.debugBuf, entry)
	log.Printf("[DEBUG][%s] %s %s -> %d (%dms) [request_id=%s] [client=%s]",
		entry.Category, entry.Method, entry.Path,
		entry.StatusCode, entry.LatencyMs, entry.RequestID, entry.ClientIP)
}

// GetEntries returns up to limit entries (newest first) filtered by minLevel,
// category, and stream ("ops", "debug", or "all"/"").
func (l *Logger) GetEntries(limit int, minLevel Level, category, stream string) []Entry {
	switch strings.ToLower(strings.TrimSpace(stream)) {
	case StreamOps:
		return l.buf.GetEntries(limit, minLevel, category)
	case StreamDebug:
		return l.debugBuf.GetEntries(limit, minLevel, category)
	}
	if levelWeight(minLevel) > levelWeight(LevelDebug) {
		return l.buf.GetEntries(limit, minLevel, category)
	}
	ops := l.buf.GetEntries(limit, minLevel, category)
	dbg := l.debugBuf.GetEntries(limit, minLevel, category)
	if len(dbg) == 0 {
		return ops
	}
	if len(ops) == 0 {
		return dbg
	}
	return mergeNewestFirst(ops, dbg, limit)
}

func mergeNewestFirst(a, b []Entry, limit int) []Entry {
	total := len(a) + len(b)
	if limit > 0 && limit < total {
		total = limit
	}
	out := make([]Entry, 0, total)
	i, j := 0, 0
	for len(out) < total && (i < len(a) || j < len(b)) {
		switch {
		case i >= len(a):
			out = append(out, b[j])
			j++
		case j >= len(b):
			out = append(out, a[i])
			i++
		case isNewer(a[i], b[j]):
			out = append(out, a[i])
			i++
		default:
			out = append(out, b[j])
			j++
		}
	}
	return out
}

func isNewer(a, b Entry) bool {
	if a.ID != b.ID {
		return a.ID > b.ID
	}
	return !a.Timestamp.Before(b.Timestamp)
}
