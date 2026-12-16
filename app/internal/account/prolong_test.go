package account

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"spotkeeper/internal/model"
)

// prolongPC is fakePC with Sessions/prolongation; login sessions carry iat.
type prolongPC struct {
	*fakePC
	mu        sync.Mutex
	iat       time.Time
	prolongs  []string // JWTs passed to Prolong
	prolongTo time.Time
	err       error
}

func (f *prolongPC) Login(ctx context.Context, l, p string) (model.Session, error) {
	s, err := f.fakePC.Login(ctx, l, p)
	s.Iat = f.iat
	return s, err
}

func (f *prolongPC) Prolong(_ context.Context, jwt string) (model.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prolongs = append(f.prolongs, jwt)
	if f.err != nil {
		return model.Session{}, f.err
	}
	return model.Session{JWT: "jwt-p" + string(rune('0'+len(f.prolongs))), Exp: f.prolongTo, Iat: time.Now()}, nil
}

// clock lets the test move the Preparer's now.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func setup(lifetime time.Duration) (*prolongPC, *Preparer, *clock) {
	t0 := time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)
	pc := &prolongPC{fakePC: newFake(), iat: t0}
	pc.exp = t0.Add(lifetime)
	pc.prolongTo = t0.Add(10 * lifetime)
	c := &clock{t: t0}
	p := NewPreparer(pc, &fakeSec{}, "P1")
	p.now = c.now
	return pc, p, c
}

// Session (mid-run, followups) leaves a fresh session alone.
func TestSessionLeavesFreshSessionAlone(t *testing.T) {
	pc, p, c := setup(24 * time.Hour)
	p.Prepare(context.Background(), user, "2026-12-01")
	c.t = c.t.Add(11 * time.Hour) // under half of the lifetime
	jwt, err := p.Session(context.Background(), user.Login)
	if err != nil || jwt != "jwt" || pc.logins != 1 || len(pc.prolongs) != 0 {
		t.Fatalf("%v jwt=%s logins=%d prolongs=%v", err, jwt, pc.logins, pc.prolongs)
	}
}

// Prepare (once per run) prolongs any valid session, as the app on start.
func TestPrepareProlongsValidSessionLikeAppStart(t *testing.T) {
	pc, p, c := setup(24 * time.Hour)
	p.Prepare(context.Background(), user, "2026-12-01")
	c.t = c.t.Add(time.Hour)
	j, err := p.Prepare(context.Background(), user, "2026-12-01")
	if err != nil || j.JWT != "jwt-p1" || pc.logins != 1 || len(pc.prolongs) != 1 {
		t.Fatalf("%v jwt=%s logins=%d prolongs=%v", err, j.JWT, pc.logins, pc.prolongs)
	}
}

// A prolongation adding too little (left under reuseMargin) is not taken.
func TestShortProlongIsRejected(t *testing.T) {
	pc, p, c := setup(time.Hour)
	p.Prepare(context.Background(), user, "2026-12-01")
	c.t = c.t.Add(57 * time.Minute) // 3 min left
	pc.prolongTo = pc.exp.Add(time.Minute)
	jwt, err := p.Session(context.Background(), user.Login)
	if err != nil || jwt != "jwt" || pc.logins != 2 || len(pc.prolongs) != 1 {
		t.Fatalf("%v %s logins=%d prolongs=%d", err, jwt, pc.logins, len(pc.prolongs))
	}
}

// Concurrent callers for one login share one prolongation.
func TestConcurrentProlongOnce(t *testing.T) {
	pc, p, c := setup(24 * time.Hour)
	p.Prepare(context.Background(), user, "2026-12-01")
	c.t = c.t.Add(13 * time.Hour)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if jwt, err := p.Session(context.Background(), user.Login); err != nil || jwt != "jwt-p1" {
				t.Errorf("%v %s", err, jwt)
			}
		}()
	}
	wg.Wait()
	if len(pc.prolongs) != 1 || pc.logins != 1 {
		t.Fatalf("prolongs=%d logins=%d", len(pc.prolongs), pc.logins)
	}
}

// After a prolongation a different plate is still resolved, on the new JWT.
func TestPlateChangeAfterProlongResolvesVehicle(t *testing.T) {
	pc, p, c := setup(24 * time.Hour)
	pc.vs = append(pc.vs, model.Vehicle{ID: "v2", Plate: "KR 999"})
	p.Prepare(context.Background(), user, "2026-12-01")
	c.t = c.t.Add(13 * time.Hour)
	p.Session(context.Background(), user.Login) // prolongs
	u := user
	u.Plate = "kr999"
	j, err := p.Prepare(context.Background(), u, "2026-12-01")
	if err != nil || j.VehicleID != "v2" || pc.logins != 1 || j.JWT == "jwt" {
		t.Fatalf("%v %+v logins=%d", err, j, pc.logins)
	}
}

func TestPastHalfLifetimeProlongsAndKeepsVehicle(t *testing.T) {
	pc, p, c := setup(24 * time.Hour)
	p.Prepare(context.Background(), user, "2026-12-01")
	veh := pc.vehCalls
	c.t = c.t.Add(13 * time.Hour)
	j, err := p.Prepare(context.Background(), user, "2026-12-01")
	if err != nil || j.JWT != "jwt-p1" || pc.logins != 1 || len(pc.prolongs) != 1 || pc.prolongs[0] != "jwt" {
		t.Fatalf("%v jwt=%s logins=%d prolongs=%v", err, j.JWT, pc.logins, pc.prolongs)
	}
	// vehicle and card are older than resolveTTL: read once more, no new login
	if pc.vehCalls != veh+1 || j.VehicleID != "v1" || j.CardID != "c1" {
		t.Fatalf("vehicle/card: %d->%d %+v", veh, pc.vehCalls, j)
	}
	if p.Prepare(context.Background(), user, "2026-12-01"); pc.vehCalls != veh+1 {
		t.Fatalf("vehicle/card re-resolved within the hour: %d", pc.vehCalls)
	}
	// the prolonged session is fresh again: no further call
	n, last := len(pc.prolongs), fmt.Sprintf("jwt-p%d", len(pc.prolongs))
	if jwt, _ := p.Session(context.Background(), user.Login); jwt != last || len(pc.prolongs) != n || pc.logins != 1 {
		t.Fatal(jwt, pc.prolongs)
	}
}

func TestProlongFailureReusesValidSession(t *testing.T) {
	pc, p, c := setup(24 * time.Hour)
	pc.err = errors.New("http 500")
	p.Prepare(context.Background(), user, "2026-12-01")
	c.t = c.t.Add(13 * time.Hour)
	jwt, err := p.Session(context.Background(), user.Login)
	if err != nil || jwt != "jwt" || pc.logins != 1 || len(pc.prolongs) != 1 {
		t.Fatalf("%v %s logins=%d prolongs=%d", err, jwt, pc.logins, len(pc.prolongs))
	}
}

func TestProlongFailureNearExpiryLogsIn(t *testing.T) {
	pc, p, c := setup(time.Hour)
	pc.err = errors.New("http 401")
	p.Prepare(context.Background(), user, "2026-12-01")
	c.t = c.t.Add(57 * time.Minute) // 3 min left: inside reuseMargin
	if _, err := p.Session(context.Background(), user.Login); err != nil || pc.logins != 2 || len(pc.prolongs) != 1 {
		t.Fatalf("%v logins=%d prolongs=%d", err, pc.logins, len(pc.prolongs))
	}
}

func TestExpiredOrAlmostExpiredSessionLogsInWithoutProlong(t *testing.T) {
	for _, after := range []time.Duration{59*time.Minute + 45*time.Second, 2 * time.Hour} {
		pc, p, c := setup(time.Hour)
		p.Prepare(context.Background(), user, "2026-12-01")
		c.t = c.t.Add(after)
		if _, err := p.Session(context.Background(), user.Login); err != nil || pc.logins != 2 || len(pc.prolongs) != 0 {
			t.Fatalf("after %v: %v logins=%d prolongs=%d", after, err, pc.logins, len(pc.prolongs))
		}
	}
}

func TestNoIatProlongsOnlyInsideReuseMargin(t *testing.T) {
	pc, p, c := setup(time.Hour)
	pc.iat = time.Time{}
	p.Prepare(context.Background(), user, "2026-12-01")
	c.t = c.t.Add(50 * time.Minute) // 10 min left, no iat: reuse
	p.Session(context.Background(), user.Login)
	if len(pc.prolongs) != 0 {
		t.Fatal(pc.prolongs)
	}
	c.t = c.t.Add(6 * time.Minute) // 4 min left: prolong
	if jwt, _ := p.Session(context.Background(), user.Login); jwt != "jwt-p1" || pc.logins != 1 {
		t.Fatal(jwt, pc.logins)
	}
}

func TestProlongNotNewerIsIgnored(t *testing.T) {
	pc, p, c := setup(24 * time.Hour)
	pc.prolongTo = pc.exp // same expiry: no gain
	p.Prepare(context.Background(), user, "2026-12-01")
	c.t = c.t.Add(13 * time.Hour)
	if jwt, _ := p.Session(context.Background(), user.Login); jwt != "jwt" || pc.logins != 1 {
		t.Fatal(jwt, pc.logins)
	}
}
