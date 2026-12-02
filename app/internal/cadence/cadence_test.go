package cadence

import (
	"errors"
	"testing"
	"time"

	"spotkeeper/internal/timeutil"
)

func at(hm string) time.Time {
	t, err := timeutil.At("2026-12-02", hm)
	if err != nil {
		panic(err)
	}
	return t
}

func fixed(r float64) func() float64 { return func() float64 { return r } }

var plan = Plan{EverySec: 60, JitterPct: 20, Windows: []Window{
	{From: "07:00", To: "09:30", EverySec: 20, JitterPct: 25},
	{From: "22:00", To: "06:00", EverySec: 600, JitterPct: 0},
}}

func TestActive(t *testing.T) {
	for hm, want := range map[string]int{
		"06:59": 60, "07:00": 20, "09:29": 20, "09:30": 60, "21:59": 60, "22:00": 600, "23:59": 600, "00:00": 600, "05:59": 600, "06:00": 60,
	} {
		if every, _, _ := plan.Active(at(hm)); every != want {
			t.Errorf("%s: every %d, want %d", hm, every, want)
		}
	}
}

func TestNextJitterBounds(t *testing.T) {
	now := at("12:00")
	if d := plan.Next(now, fixed(0)); d != 48*time.Second {
		t.Errorf("low %v", d)
	}
	if d := plan.Next(now, fixed(0.5)); d != 60*time.Second {
		t.Errorf("mid %v", d)
	}
	if d := plan.Next(now, fixed(0.999999)); d != 72*time.Second {
		t.Errorf("high %v", d)
	}
}

func TestNextFloor(t *testing.T) {
	p := Plan{EverySec: 10, JitterPct: 50}
	if d := p.Next(at("12:00"), fixed(0)); d != 10*time.Second {
		t.Fatalf("below the floor: %v", d)
	}
}

// A slow night interval is cut so the faster morning window starts on time.
func TestNextCutAtBoundary(t *testing.T) {
	if d := plan.Next(at("05:58"), fixed(0.5)); d != 2*time.Minute {
		t.Fatalf("wait %v, want 2m (until 06:00)", d)
	}
	if d := plan.Next(at("06:59").Add(30*time.Second), fixed(0.5)); d != 30*time.Second {
		t.Fatalf("wait %v, want 30s (until 07:00)", d)
	}
}

func TestValidate(t *testing.T) {
	if err := plan.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []Plan{
		{EverySec: 5, JitterPct: 0},
		{EverySec: 4000, JitterPct: 0},
		{EverySec: 60, JitterPct: 60},
		{EverySec: 60, Windows: []Window{{From: "7:00", To: "09:00", EverySec: 20}}},
		{EverySec: 60, Windows: []Window{{From: "08:00", To: "08:00", EverySec: 20}}},
		{EverySec: 60, Windows: []Window{{From: "08:00", To: "09:00", EverySec: 1}}},
		{EverySec: 60, Windows: make([]Window, MaxWindows+1)},
	}
	for _, p := range bad {
		if err := p.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: err %v", p, err)
		}
	}
}

func TestParseRoundTrip(t *testing.T) {
	p, err := Parse(plan.String())
	if err != nil || p.String() != plan.String() {
		t.Fatal(p, err)
	}
	if p, err := Parse(""); err != nil || p.EverySec != DefaultEvery {
		t.Fatal(p, err)
	}
	if p, err := Parse(`{"every":1}`); err == nil || p.EverySec != DefaultEvery {
		t.Fatal("invalid stored plan accepted", p)
	}
}
