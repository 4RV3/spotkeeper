package engine

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"spotkeeper/internal/model"
)

// timelineAPI is fakeAPI plus the day timeline with the service's random
// spot; draws[i] is returned on the i-th call ("" = none).
type timelineAPI struct {
	*fakeAPI
	tmu   sync.Mutex
	draws []string
	calls int
	err   error
}

func (t *timelineAPI) Timeline(ctx context.Context, jwt, p string, start time.Time) ([]model.DayFree, error) {
	t.tmu.Lock()
	defer t.tmu.Unlock()
	n := t.calls
	t.calls++
	if t.err != nil {
		return nil, t.err
	}
	id := ""
	if n < len(t.draws) {
		id = t.draws[n]
	}
	return []model.DayFree{{Day: "2026-10-25", Free: 3, RandomSpotID: "a"}, {Day: "2026-10-26", Free: 3, RandomSpotID: id}}, nil
}

func randomJob() model.Job {
	j := job("u")
	j.Level = model.LevelServiceRandom
	return j
}

func TestServiceRandomBooksTheServiceSpot(t *testing.T) {
	a := &timelineAPI{fakeAPI: &fakeAPI{spots: spots3, status: 2}, draws: []string{"c"}}
	r := noSleep(newEng(a, &fakeTok{}, cfg(), NewClaims())).Run(context.Background(), randomJob())
	if r.Status != model.StatusPaid || r.SpotID != "c" || a.calls != 1 {
		t.Fatalf("%+v calls=%d", r, a.calls)
	}
}

// The service spot is skipped when unusable, not offered, missing or the
// timeline fails: SpotKeeper draws among the usable offers itself.
func TestServiceRandomFallsBackToOwnDraw(t *testing.T) {
	spots := []model.Spot{{ID: "h", Handicapped: true}, {ID: "a", Level: "-1"}}
	for name, a := range map[string]*timelineAPI{
		"handicapped": {draws: []string{"h"}},
		"not offered": {draws: []string{"zz"}},
		"none":        {draws: []string{""}},
		"error":       {err: errors.New("boom")},
	} {
		a.fakeAPI = &fakeAPI{spots: spots, status: 2}
		r := noSleep(newEng(a, &fakeTok{}, cfg(), NewClaims())).Run(context.Background(), randomJob())
		if r.Status != model.StatusPaid || r.SpotID != "a" {
			t.Fatalf("%s: %+v", name, r)
		}
	}
}

// A failed attempt asks the timeline again and books the new draw.
func TestServiceRandomRedrawsAfterFailure(t *testing.T) {
	a := &timelineAPI{draws: []string{"a", "b"}}
	a.fakeAPI = &fakeAPI{spots: spots3, status: 2, reserveFn: func(n int, spot, _ string) (string, error) {
		if n == 0 {
			return "", &model.APIError{HTTPStatus: 400, Code: 1}
		}
		return "R1", nil
	}}
	r := noSleep(newEng(a, &fakeTok{}, cfg(), NewClaims())).Run(context.Background(), randomJob())
	if r.Status != model.StatusPaid || r.SpotID != "b" || a.calls != 2 || a.reserves[0] != "a" {
		t.Fatalf("%+v calls=%d reserves=%v", r, a.calls, a.reserves)
	}
}

// A spot claimed by a sibling run is not booked twice.
func TestServiceRandomRespectsClaims(t *testing.T) {
	cl := NewClaims()
	cl.Claim("2026-10-26", "a")
	a := &timelineAPI{fakeAPI: &fakeAPI{spots: spots3, status: 2}, draws: []string{"a"}}
	r := noSleep(newEng(a, &fakeTok{}, cfg(), cl)).Run(context.Background(), randomJob())
	if r.Status != model.StatusPaid || r.SpotID == "a" {
		t.Fatalf("%+v", r)
	}
}

// Other modes never ask the timeline during the run.
func TestLevelModeSkipsTimeline(t *testing.T) {
	a := &timelineAPI{fakeAPI: &fakeAPI{spots: spots3, status: 2}, draws: []string{"c"}}
	j := job("u")
	j.Level = "-1"
	r := noSleep(newEng(a, &fakeTok{}, cfg(), NewClaims())).Run(context.Background(), j)
	if r.Status != model.StatusPaid || a.calls != 0 {
		t.Fatalf("%+v calls=%d", r, a.calls)
	}
}
