package monitor

import (
	"context"
	"strings"
	"testing"
	"time"

	"spotkeeper/internal/model"
)

func failing(maxFailures int) (*fake, *Monitor) {
	f := &fake{status: model.StatusFailed,
		mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}},
		free: map[string]int{"2026-10-26": 5}}
	m := NewMonitor(f, f, f, f, f, MonitorConfig{Interval: time.Hour, ParkingID: "p", AheadDays: 28,
		RetryAfter: time.Minute, RetryMax: 4 * time.Minute, MaxFailures: maxFailures})
	return f, m
}

func runsOf(f *fake) int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.runs) }

// Waits grow 1, 2, 4 min and stay capped at RetryMax (4 min).
func TestBackoffGrowsAndCaps(t *testing.T) {
	f, m := failing(10)
	ctx := context.Background()
	at := now
	m.Tick(ctx, at)
	m.Wait()
	for i, wait := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 4 * time.Minute} {
		want := runsOf(f)
		m.Tick(ctx, at.Add(wait-time.Second))
		m.Wait()
		if runsOf(f) != want {
			t.Fatalf("step %d: relaunched before %v", i, wait)
		}
		at = at.Add(wait + time.Second)
		m.Tick(ctx, at)
		m.Wait()
		if runsOf(f) != want+1 {
			t.Fatalf("step %d: not relaunched after %v (runs=%d)", i, wait, runsOf(f))
		}
	}
}

// After MaxFailures in a row the monitor is switched off and the user told why.
func TestGivesUpAfterMaxFailures(t *testing.T) {
	f, m := failing(3)
	ctx := context.Background()
	at := now
	for i := 0; i < 10; i++ {
		m.Tick(ctx, at)
		m.Wait()
		at = at.Add(10 * time.Minute)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.runs) != 3 {
		t.Fatalf("runs=%d, want 3", len(f.runs))
	}
	if len(f.inactive) != 1 || f.mons[0].Active {
		t.Fatalf("monitor not deactivated: %v", f.inactive)
	}
	if f.notified != 3 || !strings.Contains(f.lastNote.Err, "wyłączony po 3 nieudanych próbach") ||
		!f.lastNote.GaveUp || f.lastNote.MaxTries != 3 {
		t.Fatalf("notifications=%d last=%q", f.notified, f.lastNote.Err)
	}
	if last := f.tasks[len(f.tasks)-1]; !strings.Contains(last.Detail, "wyłączony po 3") {
		t.Fatalf("task detail %q", last.Detail)
	}
}

// Every failure notifies with the attempt number and the next retry time.
func TestFailureNotifiesWithAttemptInfo(t *testing.T) {
	f, m := failing(10)
	m.Tick(context.Background(), now)
	m.Wait()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.notified != 1 || !strings.Contains(f.lastNote.Err, "próba 1/10 nieudana, kolejna za 1 min") ||
		f.lastNote.Attempt != 1 || f.lastNote.MaxTries != 10 || f.lastNote.RetryIn != time.Minute || f.lastNote.GaveUp {
		t.Fatalf("note %q", f.lastNote.Err)
	}
	if f.lastNote.Status != model.StatusFailed {
		t.Fatalf("status %q", f.lastNote.Status)
	}
}

// A success clears the failure streak.
func TestSuccessResetsFailures(t *testing.T) {
	f, m := failing(10)
	ctx := context.Background()
	m.Tick(ctx, now)
	m.Wait()
	f.mu.Lock()
	f.status = model.StatusPaid
	f.mu.Unlock()
	m.Tick(ctx, now.Add(2*time.Minute))
	m.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.fails) != 0 || len(m.retryAt) != 0 {
		t.Fatalf("streak not cleared: %v %v", m.fails, m.retryAt)
	}
}
