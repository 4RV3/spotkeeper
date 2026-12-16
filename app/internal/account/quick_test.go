package account

import (
	"context"
	"testing"
	"time"

	"spotkeeper/internal/model"
)

// A freed spot is booked on cached data without a single call to the service;
// Warm asks only for the IP.
func TestQuickPrepareMakesNoCalls(t *testing.T) {
	pc, p, c := setup(1000 * time.Hour)
	ips := 0
	p.PublicIP = func(context.Context) (string, error) { ips++; return "1.2.3.4", nil }
	q := Quick{p}
	ctx := context.Background()
	if j, err := q.Prepare(ctx, user, "2026-12-01"); err != nil || j.CardID != "c1" {
		t.Fatal(j, err)
	}
	calls := func() [4]int { return [4]int{pc.logins, pc.vehCalls, pc.cardCalls, len(pc.prolongs)} }
	before, ips0 := calls(), ips
	c.t = c.t.Add(30 * time.Hour)
	q.Warm(ctx, user)
	if calls() != before || ips != ips0+1 {
		t.Fatalf("warm-up: %v -> %v, ips %d", before, calls(), ips-ips0)
	}
	if j, err := q.Prepare(ctx, user, "2026-12-01"); err != nil || j.CardID != "c1" || calls() != before {
		t.Fatalf("quick prepare made calls: %v -> %v %+v %v", before, calls(), j, err)
	}
}

// Stale: the configuration check sees a card added a moment ago.
func TestStaleReadsAgain(t *testing.T) {
	pc, p, _ := setup(1000 * time.Hour)
	ctx := context.Background()
	p.Stale(user.Login) // nothing cached: no-op
	_, _ = p.Prepare(ctx, user, "2026-12-01")
	pc.cs = []model.Card{{ID: "new", Status: 1, ClientHash: "h"}}
	p.Stale(user.Login)
	if j, err := p.Prepare(ctx, user, "2026-12-01"); err != nil || j.CardID != "new" {
		t.Fatal(j, err)
	}
}
