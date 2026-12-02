package monitor

import (
	"context"
	"strings"
	"testing"
	"time"

	"spotkeeper/internal/model"
)

// ParkCash refuses a second booking for a day the user already has (code 106): the
// monitor stops at once instead of retrying, records the day as skipped and tells the user.
func TestAlreadyBookedStopsMonitor(t *testing.T) {
	f := &fake{status: model.StatusSkipped, already: true,
		mons: []model.Monitor{{Login: "a", Day: "2026-10-26", Active: true}},
		free: map[string]int{"2026-10-26": 3}}
	m := mk(f)
	ctx := context.Background()
	m.Tick(ctx, now)
	m.Wait()

	f.mu.Lock()
	if len(f.inactive) != 1 || f.inactive[0] != "a|2026-10-26" || f.mons[0].Active {
		t.Fatalf("monitor not deactivated: %v", f.inactive)
	}
	if f.notified != 1 || !f.lastNote.AlreadyBooked || f.lastNote.Note != "monitor off" {
		t.Fatalf("notification %d %+v", f.notified, f.lastNote)
	}
	last := f.tasks[len(f.tasks)-1]
	if last.Status != model.StatusSkipped || last.Kind != model.KindPast || !strings.Contains(last.Detail, "masz już rezerwację") {
		t.Fatalf("task %+v", last)
	}
	f.mu.Unlock()

	// no retries afterwards
	for _, d := range []time.Duration{61 * time.Second, 5 * time.Minute} {
		m.Tick(ctx, now.Add(d))
		m.Wait()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.runs) != 1 {
		t.Fatalf("retried after already booked: %d runs", len(f.runs))
	}
}
