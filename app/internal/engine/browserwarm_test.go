package engine

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"spotkeeper/internal/model"
)

// warmIDs waits briefly for the async warm-up and returns the request ids
// of tokens solved so far.
func warmIDs(tok *fakeTok, want int) []string {
	for i := 0; i < 100; i++ {
		tok.mu.Lock()
		n := len(tok.ids)
		tok.mu.Unlock()
		if n >= want {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	tok.mu.Lock()
	defer tok.mu.Unlock()
	return append([]string(nil), tok.ids...)
}

func countWarm(ids []string) int {
	n := 0
	for _, id := range ids {
		if strings.HasSuffix(id, ":warm") {
			n++
		}
	}
	return n
}

// One throwaway token is solved before the release; the reservation uses
// its own token, never the warm-up one.
func TestBrowserWarmUpBeforeRelease(t *testing.T) {
	a := &fakeAPI{spots: spots3[:1], status: 2}
	tok := &fakeTok{}
	e := newEng(a, tok, cfg(), NewClaims())
	j := job("u")
	j.NotBefore = time.Now().Add(BrowserWarmLead + 100*time.Millisecond)
	var slept []time.Duration
	e.Sleep = func(ctx context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	r := e.Run(context.Background(), j)
	ids := warmIDs(tok, 2)
	if r.Status != model.StatusPaid || countWarm(ids) != 1 || len(ids) != 2 {
		t.Fatalf("%+v ids=%v", r, ids)
	}
	if !strings.HasSuffix(ids[0], ":warm") && !strings.HasSuffix(ids[1], ":warm") {
		t.Fatal(ids)
	}
	if a.tokens[0] == "" || len(a.reserves) != 1 {
		t.Fatal(a.tokens)
	}
}

// Sibling runs of one day share the turnstile worker: one warm-up only.
func TestBrowserWarmUpOncePerDay(t *testing.T) {
	cl := NewClaims()
	tok := &fakeTok{}
	var wg sync.WaitGroup
	nb := time.Now().Add(BrowserWarmLead + 50*time.Millisecond)
	for _, u := range []string{"u1", "u2", "u3"} {
		e := newEng(&fakeAPI{spots: spots3, status: 2}, tok, cfg(), cl)
		e.Sleep = func(ctx context.Context, d time.Duration) error { return nil }
		j := job(u)
		j.NotBefore = nb
		wg.Add(1)
		go func() { defer wg.Done(); e.Run(context.Background(), j) }()
	}
	wg.Wait()
	if ids := warmIDs(tok, 4); countWarm(ids) != 1 {
		t.Fatal(ids)
	}
}

// A late start (less than browserWarmMin left) skips the warm-up.
func TestBrowserWarmUpSkippedWhenLate(t *testing.T) {
	for _, left := range []time.Duration{browserWarmMin - time.Second, -time.Minute} {
		tok := &fakeTok{}
		e := noSleep(newEng(&fakeAPI{spots: spots3, status: 2}, tok, cfg(), NewClaims()))
		j := job("u")
		j.NotBefore = time.Now().Add(left)
		e.Run(context.Background(), j)
		time.Sleep(20 * time.Millisecond)
		if ids := warmIDs(tok, 1); countWarm(ids) != 0 {
			t.Fatalf("left %v: %v", left, ids)
		}
	}
}

// No verification URL before the release: no warm-up token is asked for.
func TestBrowserWarmUpNeedsURL(t *testing.T) {
	tok := &fakeTok{}
	c := cfg()
	c.TurnstilePrefix = "https://other.example/"
	e := newEng(&fakeAPI{spots: spots3, status: 2}, tok, c, NewClaims())
	e.Sleep = func(ctx context.Context, d time.Duration) error { return nil }
	j := job("u")
	j.NotBefore = time.Now().Add(BrowserWarmLead)
	e.Run(context.Background(), j)
	time.Sleep(20 * time.Millisecond)
	if ids := warmIDs(tok, 1); len(ids) != 0 {
		t.Fatal(ids)
	}
}
