package main

import (
	"log/slog"
	"sync"
	"time"
)

type logEvent struct {
	at          time.Time
	level, text string
}

// eventSink saves the panel's log lines in order from its own goroutine, so a
// slow disk never delays a reservation. A full queue drops the line.
type eventSink struct {
	mu     sync.RWMutex
	closed bool
	ch     chan logEvent
	done   chan struct{}
}

func newEventSink(save func(at time.Time, level, text string) error) *eventSink {
	s := &eventSink{ch: make(chan logEvent, 1024), done: make(chan struct{})}
	go func() {
		defer close(s.done)
		for e := range s.ch {
			if err := save(e.at, e.level, e.text); err != nil {
				slog.Warn("panel_event_save", "err", err.Error())
			}
		}
	}()
	return s
}

// Add queues one line; it never blocks.
func (s *eventSink) Add(at time.Time, level, text string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return
	}
	select {
	case s.ch <- logEvent{at, level, text}:
	default:
		slog.Warn("panel_event_dropped", "text", text)
	}
}

// Close saves what is queued; later lines are ignored.
func (s *eventSink) Close() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.ch)
	}
	s.mu.Unlock()
	<-s.done
}
