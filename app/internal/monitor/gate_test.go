package monitor

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"spotkeeper/internal/model"
)

type evLog struct {
	mu    sync.Mutex
	lines []string
}

func (e *evLog) add(_ time.Time, level, text string) {
	e.mu.Lock()
	e.lines = append(e.lines, level+": "+text)
	e.mu.Unlock()
}

func (e *evLog) all() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return strings.Join(e.lines, "\n")
}

// Outside the windows nothing is polled or booked; the note is logged once.
func TestClosedGateSkipsPolling(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}, free: map[string]int{"2026-10-26": 1}}
	ev := &evLog{}
	m := NewMonitor(f, f, f, f, f, MonitorConfig{Interval: time.Hour, ParkingID: "p", AheadDays: 28,
		Gate:   func(time.Time) (bool, string) { return false, "poza oknami czasowymi: monitor nie sprawdza" },
		Events: ev.add})
	for range 3 {
		if err := m.Tick(context.Background(), now); err != nil {
			t.Fatal(err)
		}
	}
	m.Wait()
	if f.timeline != 0 || len(f.runs) != 0 {
		t.Fatalf("polled while closed: timeline=%d runs=%d", f.timeline, len(f.runs))
	}
	if got := ev.all(); got != "info: Poza oknami czasowymi: monitor nie sprawdza" {
		t.Fatalf("events:\n%s", got)
	}
}

// An open window polls and books; the panel log tells the story.
func TestEventsOfABooking(t *testing.T) {
	f := &fake{mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}, free: map[string]int{"2026-10-26": 1}}
	ev := &evLog{}
	m := NewMonitor(f, f, f, f, f, MonitorConfig{Interval: time.Hour, ParkingID: "p", AheadDays: 28,
		Gate:   func(time.Time) (bool, string) { return true, "okno 07:00–09:30: sprawdzanie co ~20 s" },
		Events: ev.add})
	if err := m.Tick(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	got := ev.all()
	for _, want := range []string{
		"info: Okno 07:00–09:30: sprawdzanie co ~20 s",
		"info: 26.10: jest wolne miejsce (wolnych: 1) — próba rezerwacji",
		"info: Sprawdzono wolne miejsca — 26.10: 1",
		"ok: 26.10: zarezerwowano i opłacono miejsce s1 — monitor wyłączony",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestEventsOfARetry(t *testing.T) {
	f := &fake{status: model.StatusFailed, mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}}, free: map[string]int{"2026-10-26": 1}}
	ev := &evLog{}
	m := NewMonitor(f, f, f, f, f, MonitorConfig{Interval: time.Hour, ParkingID: "p", AheadDays: 28, Events: ev.add})
	_ = m.Tick(context.Background(), now)
	m.Wait()
	if got := ev.all(); !strings.Contains(got, "warn: 26.10: próba 1/10 nieudana") {
		t.Fatalf("events:\n%s", got)
	}
}
