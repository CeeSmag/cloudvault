package main

import "time"

// tsSample is one timestamped measurement.
type tsSample struct {
	T time.Time
	V float64
}

// timeSeries keeps timestamped samples for a bounded retention period.
type timeSeries struct {
	keep    time.Duration
	samples []tsSample
}

func newTimeSeries(keep time.Duration) *timeSeries { return &timeSeries{keep: keep} }

// Add appends a sample and drops those older than the retention period.
func (s *timeSeries) Add(t time.Time, v float64) {
	s.samples = append(s.samples, tsSample{T: t, V: v})
	cut := 0
	for cut < len(s.samples) && t.Sub(s.samples[cut].T) > s.keep {
		cut++
	}
	if cut > 0 {
		s.samples = append(s.samples[:0], s.samples[cut:]...)
	}
}

// Samples returns a copy of the stored samples, oldest first.
func (s *timeSeries) Samples() []tsSample { return append([]tsSample(nil), s.samples...) }
