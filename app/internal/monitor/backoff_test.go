package monitor

import (
	"context"
	"testing"
	"time"

	"spotkeeper/internal/model"
)

// A failed run must not be relaunched every tick (1 s); the same login|day waits RetryAfter.
func TestFailedRunBacksOff(t *testing.T) {
	f := &fake{status: model.StatusFailed,
		mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}},
		free: map[string]int{"2026-10-26": 5}}
	m := mk(f)
	ctx := context.Background()
	runs := func() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.runs) }

	m.Tick(ctx, now)
	m.Wait()
	if runs() != 1 {
		t.Fatalf("first tick runs=%d", runs())
	}
	for _, d := range []time.Duration{time.Second, 30 * time.Second, 59 * time.Second} {
		m.Tick(ctx, now.Add(d))
		m.Wait()
		if runs() != 1 {
			t.Fatalf("relaunched after %v (runs=%d)", d, runs())
		}
	}
	m.Tick(ctx, now.Add(61*time.Second))
	m.Wait()
	if runs() != 2 {
		t.Fatalf("not retried after RetryAfter (runs=%d)", runs())
	}
}

// A backed-off monitor must not use up a free spot that another user could take.
func TestBackoffDoesNotConsumeFreeSpot(t *testing.T) {
	f := &fake{status: model.StatusFailed,
		mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}},
		free: map[string]int{"2026-10-26": 1}}
	m := mk(f)
	ctx := context.Background()
	m.Tick(ctx, now)
	m.Wait()
	f.mu.Lock()
	f.status = model.StatusPaid
	f.mons = append(f.mons, model.Monitor{Login: "b", Day: "2026-10-26", Active: true})
	f.mu.Unlock()
	m.Tick(ctx, now.Add(2*time.Second))
	m.Wait()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.runs) != 2 || f.runs[1].Login != "b" {
		t.Fatalf("second user did not get the free spot: %+v", f.runs)
	}
}
