package account

import (
	"context"
	"errors"
	"testing"
	"time"

	"spotkeeper/internal/model"
)

// A freed spot is booked on cached data without a single call; Warm then reads
// the vehicle and card again at most once per resolveTTL.
func TestQuickPrepareAndWarm(t *testing.T) {
	pc, p, c := setup(1000 * time.Hour)
	ips := 0
	p.PublicIP = func(context.Context) (string, error) { ips++; return "1.2.3.4", nil }
	q := Quick{p}
	ctx := context.Background()
	q.Warm(ctx, user) // nothing cached yet: only the IP
	if pc.logins != 0 || pc.vehCalls != 0 || ips != 1 {
		t.Fatalf("cold warm-up: logins=%d vehicles=%d ips=%d", pc.logins, pc.vehCalls, ips)
	}
	if j, err := q.Prepare(ctx, user, "2026-12-01"); err != nil || j.CardID != "c1" {
		t.Fatal(j, err)
	}
	calls := func() [4]int { return [4]int{pc.logins, pc.vehCalls, pc.cardCalls, len(pc.prolongs)} }
	before := calls()
	c.t = c.t.Add(3 * time.Hour)
	pc.cs = []model.Card{{ID: "new", Status: 1, ClientHash: "h"}}
	if j, err := q.Prepare(ctx, user, "2026-12-01"); err != nil || j.CardID != "c1" || calls() != before {
		t.Fatalf("quick prepare made calls: %v -> %v %+v %v", before, calls(), j, err)
	}
	q.Warm(ctx, user)
	q.Warm(ctx, user)
	if n := calls(); n != [4]int{before[0], before[1] + 1, before[2] + 1, before[3]} {
		t.Fatalf("warm-up calls: %v -> %v", before, n)
	}
	if j, _ := q.Prepare(ctx, user, "2026-12-01"); j.CardID != "new" {
		t.Fatalf("refreshed card not used: %+v", j)
	}
	// a failed refresh keeps the known data and is tried again
	c.t = c.t.Add(3 * time.Hour)
	pc.vs, pc.v2Err = nil, errors.New("down")
	q.Warm(ctx, user)
	if j, err := q.Prepare(ctx, user, "2026-12-01"); err != nil || j.CardID != "new" || j.VehicleID != "v1" {
		t.Fatal(j, err)
	}
}
