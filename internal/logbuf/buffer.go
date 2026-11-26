// Package logbuf provides an in-memory bounded ring buffer for structured
// application logs, a concurrency-safe verbose-debug flag, and active media
// stream tracking. It has zero internal dependencies so inner and outer
// packages can share log and telemetry primitives without import cycles.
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

// Entry is one structured log record stored in a RingBuffer.
type Entry struct {
	ID         int64     `json:"id"`
	Timestamp  time.Time `json:"timestamp"`
	Level      Level     `json:"level"`
	Category   string    `json:"category"`
	Message    string    `json:"message"`
	Details    string    `json:"details,omitempty"`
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

const defaultCapacity = 1000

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

// Add appends entry to the ring buffer, assigning a monotonic ID and timestamp.
func (rb *RingBuffer) Add(entry Entry) {
	entry.ID = rb.nextID.Add(1)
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

// Logger writes structured logs into a RingBuffer and optionally echoes to stdlib log.
type Logger struct {
	buf     *RingBuffer
	verbose atomic.Bool
}

// NewLogger constructs a Logger backed by buf (or a default RingBuffer if nil).
func NewLogger(buf *RingBuffer) *Logger {
	if buf == nil {
		buf = NewRingBuffer(defaultCapacity)
	}
	return &Logger{buf: buf}
}

// Buffer returns the underlying RingBuffer.
func (l *Logger) Buffer() *RingBuffer { return l.buf }

// SetVerbose enables or disables verbose debug logging to standard output.
func (l *Logger) SetVerbose(enabled bool) { l.verbose.Store(enabled) }

// IsVerbose reports whether verbose debug logging is enabled.
func (l *Logger) IsVerbose() bool { return l.verbose.Load() }

// Debug records a DEBUG entry and prints it when verbose mode is active.
func (l *Logger) Debug(category, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	l.buf.Add(Entry{Level: LevelDebug, Category: category, Message: msg})
	if l.IsVerbose() {
		log.Printf("[DEBUG][%s] %s", category, msg)
	}
}

// Info records an INFO entry and prints it when verbose mode is active.
func (l *Logger) Info(category, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	l.buf.Add(Entry{Level: LevelInfo, Category: category, Message: msg})
	if l.IsVerbose() {
		log.Printf("[INFO][%s] %s", category, msg)
	}
}

// Warn records a WARN entry and always prints it.
func (l *Logger) Warn(category, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	l.buf.Add(Entry{Level: LevelWarn, Category: category, Message: msg})
	log.Printf("[WARN][%s] %s", category, msg)
}

// Error records an ERROR entry with optional cause and always prints it.
func (l *Logger) Error(category string, err error, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	details := ""
	if err != nil {
		details = err.Error()
	}
	l.buf.Add(Entry{Level: LevelError, Category: category, Message: msg, Details: details})
	if details != "" {
		log.Printf("[ERROR][%s] %s (Cause: %s)", category, msg, details)
	} else {
		log.Printf("[ERROR][%s] %s", category, msg)
	}
}
