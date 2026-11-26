package logbuf

import "testing"

func TestLogbuf_DefaultsAndZeroValues(t *testing.T) {
	rb := NewRingBuffer(0)
	if rb.capacity != defaultCapacity {
		t.Fatalf("capacity = %d, want %d", rb.capacity, defaultCapacity)
	}
	rb.Add(Entry{Level: Level("CUSTOM"), Category: "TEST", Message: "unknown level"})
	if got := rb.GetEntries(10, LevelDebug, ""); len(got) != 0 {
		t.Fatalf("unknown level weight should be below DEBUG, got %+v", got)
	}

	l := NewLogger(nil)
	if l.Buffer() == nil {
		t.Fatal("NewLogger(nil) should allocate a RingBuffer")
	}

	// Zero-value StreamTracker initializes its map lazily on RegisterStream.
	var st StreamTracker
	done := st.RegisterStream("s1", "/a.mkv", "127.0.0.1", "720p")
	if got := st.GetActiveStreams(); len(got) != 1 || got[0].ID != "s1" {
		t.Fatalf("GetActiveStreams = %+v", got)
	}
	done()
	if got := st.GetActiveStreams(); len(got) != 0 {
		t.Fatalf("GetActiveStreams after done = %+v", got)
	}
}
