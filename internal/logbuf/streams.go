package logbuf

import (
	"slices"
	"strings"
	"sync"
	"time"
)

// ActiveStream describes an active video streaming or HLS transcoding session.
type ActiveStream struct {
	ID        string    `json:"id"`
	Path      string    `json:"path"`
	ClientIP  string    `json:"client_ip"`
	Quality   string    `json:"quality"`
	StartTime time.Time `json:"start_time"`
	Duration  string    `json:"duration"`
}

// StreamTracker tracks currently active video streams safely across goroutines.
type StreamTracker struct {
	mu      sync.RWMutex
	streams map[string]*ActiveStream
	logger  *Logger
}

// NewStreamTracker creates an initialized StreamTracker; logger may be nil.
func NewStreamTracker(logger *Logger) *StreamTracker {
	return &StreamTracker{
		streams: make(map[string]*ActiveStream),
		logger:  logger,
	}
}

// RegisterStream records an active stream and returns a cleanup callback.
func (st *StreamTracker) RegisterStream(id, path, clientIP, quality string) func() {
	info := &ActiveStream{
		ID:        id,
		Path:      path,
		ClientIP:  clientIP,
		Quality:   quality,
		StartTime: time.Now(),
	}
	st.mu.Lock()
	if st.streams == nil {
		st.streams = make(map[string]*ActiveStream)
	}
	st.streams[id] = info
	st.mu.Unlock()

	if st.logger != nil {
		st.logger.Info("VIDEO", "Stream session started: %s (Quality: %s, Client: %s)", path, quality, clientIP)
	}

	return func() {
		st.mu.Lock()
		delete(st.streams, id)
		st.mu.Unlock()
		if st.logger != nil {
			st.logger.Info("VIDEO", "Stream session finished: %s (Duration: %v)", path, time.Since(info.StartTime).Round(time.Millisecond))
		}
	}
}

// GetActiveStreams returns a deterministically sorted snapshot of all active streams.
func (st *StreamTracker) GetActiveStreams() []ActiveStream {
	st.mu.RLock()
	defer st.mu.RUnlock()

	list := make([]ActiveStream, 0, len(st.streams))
	now := time.Now()
	for _, s := range st.streams {
		item := *s
		item.Duration = now.Sub(s.StartTime).Round(time.Second).String()
		list = append(list, item)
	}
	slices.SortFunc(list, func(a, b ActiveStream) int {
		if !a.StartTime.Equal(b.StartTime) {
			if a.StartTime.Before(b.StartTime) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return list
}
