package monitor

import (
	"context"
	"testing"
	"time"

	"spotkeeper/internal/model"
)

type parkingSpy struct {
	*fake
	parking string
}

func (p *parkingSpy) Timeline(ctx context.Context, jwt, parkingID string, start time.Time) ([]model.DayFree, error) {
	p.parking = parkingID
	return p.fake.Timeline(ctx, jwt, parkingID, start)
}

// The parking comes from the GUI settings on every tick.
func TestParkingFuncFollowsSettings(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}, free: map[string]int{}}
	spy := &parkingSpy{fake: f}
	cur := "p1"
	m := NewMonitor(f, f, spy, f, f, MonitorConfig{Interval: time.Hour, ParkingFunc: func() string { return cur }})
	if err := m.Tick(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	cur = "p2"
	if err := m.Tick(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if spy.parking != "p2" {
		t.Fatalf("timeline asked for %q, want p2", spy.parking)
	}
}

// Without a parking the tick does not poll and reports why.
func TestNoParkingIsAnError(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}, free: map[string]int{"2026-10-26": 1}}
	m := NewMonitor(f, f, f, f, f, MonitorConfig{Interval: time.Hour, ParkingFunc: func() string { return "" }})
	if err := m.Tick(context.Background(), now); err == nil {
		t.Fatal("want an error without a parking")
	}
	m.Wait()
	if f.timeline != 0 || len(f.runs) != 0 {
		t.Fatalf("polled without a parking: timeline=%d runs=%d", f.timeline, len(f.runs))
	}
}

type rangeSpy struct {
	*fake
	to string
}

func (r *rangeSpy) ActiveMonitors(from, to string) ([]model.Monitor, error) {
	r.to = to
	return r.fake.ActiveMonitors(from, to)
}

// The watched range follows the "days ahead" setting.
func TestAheadFuncSetsRange(t *testing.T) {
	r := &rangeSpy{fake: &fake{}}
	m := NewMonitor(r, r, r, r, r, MonitorConfig{Interval: time.Hour, ParkingID: "p", AheadDays: 28, AheadFunc: func() int { return 7 }})
	if err := m.Tick(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if r.to != "2026-10-31" {
		t.Fatalf("range ends %s, want 2026-10-31", r.to)
	}
}
