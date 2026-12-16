package monitor

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"spotkeeper/internal/model"
)

// slowWarm hangs in Warm until released.
type slowWarm struct {
	*fake
	n    atomic.Int32
	gate chan struct{}
}

func (s *slowWarm) Warm(ctx context.Context, _ model.User) {
	s.n.Add(1)
	select {
	case <-s.gate:
	case <-ctx.Done():
	}
}

// A check refreshes the booking data once per user, and a freed spot is booked
// without waiting for that refresh.
func TestWarmDoesNotDelayBooking(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}, {Login: "a", Day: "2026-10-27", Active: true}},
		free: map[string]int{"2026-10-26": 1}}
	s := &slowWarm{fake: f, gate: make(chan struct{})}
	m := NewMonitor(f, s, f, f, f, MonitorConfig{Interval: time.Hour, ParkingID: "p", AheadDays: 28})
	if err := m.Tick(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		f.mu.Lock()
		n := len(f.runs)
		f.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("booking waits for the refresh")
		}
	}
	close(s.gate)
	m.Wait()
	if s.n.Load() != 1 {
		t.Fatalf("%d refreshes", s.n.Load())
	}
}

// Outside the time windows nothing is refreshed either.
func TestNoWarmWhenClosed(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}}
	s := &slowWarm{fake: f, gate: make(chan struct{})}
	m := NewMonitor(f, s, f, f, f, MonitorConfig{Interval: time.Hour, ParkingID: "p", AheadDays: 28,
		Gate: func(time.Time) (bool, string) { return false, "x" }})
	_ = m.Tick(context.Background(), now)
	m.Wait()
	if s.n.Load() != 0 {
		t.Fatal("refreshed outside the windows")
	}
}
